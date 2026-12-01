// EasyShare 桌面端主应用：结构体定义、生命周期、托盘、事件流、Core 恢复与文档引用锚点。
package main

import (
	"context"
	"easyshare/internal/account"
	"easyshare/internal/clipboard"
	"easyshare/internal/config"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/logging"
	"easyshare/internal/namespace"
	"easyshare/internal/plugin"
	"easyshare/internal/update"
	"encoding/json"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App bridges the Wails frontend to the background Core process.
type App struct {
	ctx        context.Context
	client     *desktop.Client
	clientLock sync.RWMutex
	config     config.Config
	configPath string
	logFile    *os.File
	logger     *log.Logger
	errorLock  sync.Mutex
	lastError  string
	lastAt     time.Time

	// Core process management
	processOptions desktop.ProcessOptions

	// Tray and window lifecycle
	quitting     bool
	quitLock     sync.Mutex
	trayStatusCh chan string
	trayOnce     sync.Once

	// 账号控制面（RuoYi）会话。token 只保管在桌面端进程，不下发前端。
	accountMu        sync.RWMutex
	accountSession   *account.Session
	taskEventsCancel context.CancelFunc
	// accountRevision 使同账号资料请求的迟到结果无法覆盖新资料或注销后的状态。
	accountRevision    uint64
	accountRefreshOnce sync.Once
	// features 是控制面下发的成员功能权限，只影响入口显隐；真正的拦截在控制面与知识服务。
	// 与 accountSession 同生命周期：登录时拉取、校验会话时刷新、登出清空。
	features account.FeatureFlags
	// adminScope 是控制面下发的管理范围档位（all/dept/dept_children/specified/none，空=未知）。
	// 子管理员只需要「管理」入口与权限矩阵，账号/空间等超管页仍不开放。
	adminScope string
	// knowledgeSyncMu 串行化「按账号同步知识会话」与「登出清理」：两者都要跨进程改
	// knowledge.json，交错执行会让已登出的账号把知识会话重新登回去。
	knowledgeSyncMu sync.Mutex
	// trayUserCh 把登录态推给托盘悬浮窗（模式同 trayStatusCh）。
	trayUserCh chan AuthUser
	// mounts 管「此电脑」里两个云端空间的 WebDAV 端点与条目，见 spacemount.go。
	mounts *spaceMounts
	// cfapi 管 CfApi 按需占位符同步根（切片 5 生产接入，见 cfmount_app_windows.go；
	// 非 Windows 平台该结构为空壳，不参与任何流程）。
	cfapi cfapiMounts
	// dropSpace 是悬浮窗切换器选中的目标空间（拖入的文件进哪个空间）。
	// 空串表示未选择，按个人空间处理。由浮窗线程写、上传路径读，故加锁。
	dropSpaceMu sync.Mutex
	dropSpace   string
	// 在线升级状态（绑定方法见 appupdate.go）
	updateMu          sync.Mutex
	updateManifest    *update.Manifest
	updateAsset       *update.Asset
	updateFilePath    string
	updateDownloading bool
	// 插件系统与剪切板服务（集成见 appplugin.go）
	assetMux         *http.ServeMux
	pluginManager    *plugin.Manager
	pluginRegistry   *plugin.Registry
	pluginSDK        fs.FS
	clipboardService *clipboard.Service
	// 插件系统就绪闸：initPluginSystem 退出（成功或失败）时关闭。
	// 前端可能在 Startup 完成前就调绑定方法，PluginList 借此等到真实列表，
	// 避免把「未就绪」当成「已装 0 个插件」返回给前端（插件入口全消失的根因）。
	pluginReady chan struct{}

	// 快捷面板（剪切板插件 ?panel=1 形态的宿主窗口，见 panel_surface.go 与平台实现）。
	// panelEmit 由平台窗口就绪后注入：向面板页推送事件（clipboard:changed、panel:shown）。
	panelServerMu sync.Mutex
	panelListener net.Listener
	panelURL      string
	// panelBase 面板静态服务的源（http://127.0.0.1:<随机端口>）。主窗口插件页 iframe 也用它：
	// sandbox iframe 在 Wails 自定义源下拿不到子资源，页面会退化成裸 HTML（见 PluginHostBase）。
	panelBase string
	// searchURL 全局搜索表面（第二面板窗口，与剪切板面板共用了同一 loopback 静态服务）
	searchURL string
	// searchEmit 搜索面板的 Eval 通道（异步回投搜索结果；窗口就绪后注入）
	searchEmitMu sync.RWMutex
	searchEmit   func(script string)
	panelEmitMu  sync.RWMutex
	panelEmit    func(event string, payload any)
}

// AuthUser 是下发给前端的登录态（不含 token）。
//
// IsAdmin 只决定「管理」入口是否显示，不承担鉴权——后台接口自己按 Sa-Token 角色拒绝。
// 同理，Features 只控制功能入口显隐，真正的拦截在控制面与知识服务。
type AuthUser struct {
	LoggedIn bool   `json:"loggedIn"`
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
	NickName string `json:"nickName"`
	Avatar   string `json:"avatar"`
	IsAdmin  bool   `json:"isAdmin"`
	// AdminScope 是控制面下发的管理范围档位：all=全部成员、dept=本部门、
	// dept_children=本部门及下级、specified=指定部门、none=普通成员、
	// 空=未知（旧版控制面或本次拉取失败，入口沿用 isAdmin 口径）。
	AdminScope string `json:"adminScope"`
	// Features 是控制面下发的成员功能权限。未登录时全关；
	// 旧版控制面没有权限接口时回落全开——不隐藏入口，服务端仍会按真实配置拦。
	Features account.FeatureFlags `json:"features"`
}

func NewApp() *App {
	app := &App{
		logger:       log.New(io.Discard, "", log.Ldate|log.Ltime|log.Lmicroseconds),
		trayStatusCh: make(chan string, 1),
		trayUserCh:   make(chan AuthUser, 1),
		mounts:       newSpaceMounts(),
		assetMux:     http.NewServeMux(),
		pluginReady:  make(chan struct{}),
	}
	// 全局搜索表面页（go:embed 自包含 HTML，面板窗口经 loopback 加载）
	app.assetMux.Handle("GET /search", http.HandlerFunc(app.serveSearchPage))
	return app
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	if file, path, err := logging.Open("desktop.log"); err == nil {
		a.logFile = file
		a.logger = log.New(file, "", log.Ldate|log.Ltime|log.Lmicroseconds)
		a.logger.Printf("desktop starting; log=%s", path)
	} else {
		runtime.LogError(ctx, "open runtime log: "+err.Error())
	}

	a.configPath = config.DefaultConfigPath()
	value, err := config.Load(a.configPath)
	if err != nil {
		a.reportError("load config", err)
		runtime.LogError(ctx, err.Error())
		return
	}
	a.config = value
	baseURL := "http://" + net.JoinHostPort(value.APIHost, strconv.Itoa(value.APIPort))
	options := desktop.ProcessOptions{
		BaseURL: baseURL, ConfigPath: a.configPath, Token: value.APIToken, DeviceID: value.DeviceID,
		LogPath: logging.Path("core-process.log"),
	}
	a.processOptions = options

	if err := desktop.EnsureCore(ctx, options); err != nil {
		a.reportError("ensure Core", err)
		runtime.LogError(ctx, err.Error())
		return
	}
	a.clientLock.Lock()
	a.client = desktop.NewClient(baseURL, value.APIToken)
	a.clientLock.Unlock()
	a.logger.Printf("connected to Core at %s", baseURL)

	// 必须先清旧入口，再恢复会话；恢复会异步发布新入口，之后清理会误删刚挂好的云盘。
	a.registerNamespace()
	// 恢复上次登录的账号会话（令牌落盘、只存用户级 AppData）。失败/过期时静默回到登录页。
	a.restoreAccountSession()
	a.startAccountProfileRefresh()

	go a.watchdog()
	go a.eventStream()
	// 静默检查更新（24h 节流，发现新版本发 update:available 事件）
	go a.autoUpdateCheck()
	// 插件系统 + 剪切板监听（失败不阻断主程序，见 appplugin.go）
	a.initPluginSystem()
}

// FilesDroppedEvent 是前端拖放文件后 Go 端返回的分类结果。
// Files 为普通文件路径，Dirs 为文件夹路径（发送时自动打包为 zip）。
type FilesDroppedEvent struct {
	Files []string `json:"files"`
	Dirs  []string `json:"dirs"`
}

// ProcessDroppedFiles 对前端拖入的路径做 os.Stat 分类：文件归 Files，文件夹归 Dirs。
// 两者均可发送（文件夹由 Core 自动打包为 zip 传输）。
func (a *App) ProcessDroppedFiles(paths []string) FilesDroppedEvent {
	files := make([]string, 0, len(paths))
	dirs := make([]string, 0)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			a.reportError("file drop stat", err)
			continue
		}
		if info.IsDir() {
			dirs = append(dirs, path)
			continue
		}
		files = append(files, path)
	}
	a.logger.Printf("file drop: %d file(s), %d dir(s)", len(files), len(dirs))
	return FilesDroppedEvent{Files: files, Dirs: dirs}
}

func (a *App) Shutdown(_ context.Context) {
	a.logger.Printf("desktop window closing")
	if a.clipboardService != nil {
		a.clipboardService.Stop()
	}
	if a.logFile != nil {
		_ = a.logFile.Close()
		a.logFile = nil
	}
}

func (a *App) reportError(operation string, err error) {
	if err == nil {
		return
	}
	message := operation + ": " + err.Error()
	now := time.Now()
	a.errorLock.Lock()
	if message == a.lastError && now.Sub(a.lastAt) < 5*time.Second {
		a.errorLock.Unlock()
		return
	}
	a.lastError, a.lastAt = message, now
	a.errorLock.Unlock()
	a.logger.Printf("ERROR %s", message)
}

func (a *App) coreClient() (*desktop.Client, error) {
	a.clientLock.RLock()
	defer a.clientLock.RUnlock()
	if a.client == nil {
		return nil, fmt.Errorf("core unavailable")
	}
	return a.client, nil
}

func (a *App) GetSnapshot() (desktop.Snapshot, error) {
	client, session, err := a.taskClient()
	if err != nil {
		a.reportError("get snapshot", err)
		return desktop.Snapshot{}, err
	}
	result, err := client.Snapshot(a.ctx)
	if !a.taskSessionCurrent(session) {
		return desktop.Snapshot{}, staleProfileError()
	}
	a.reportError("get snapshot", err)
	// 个人云盘归控制面管，Core 无从判断可用性，故由桌面端按会话状态覆盖。
	result.Status.CloudEnabled = a.cloudAvailable()
	return result, err
}

// cloudAvailable 判断个人云盘当前是否可用：配置了控制面地址且已登录。
func (a *App) cloudAvailable() bool {
	if strings.TrimSpace(a.config.PlatformBaseURL) == "" {
		return false
	}
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	return a.accountSession != nil && a.accountSession.Token != ""
}

func (a *App) ShutdownAll() error {
	client, err := a.coreClient()
	if err != nil {
		return nil
	}
	if err := client.Action(a.ctx, "/api/shutdown"); err != nil {
		a.reportError("shutdown all", err)
		return err
	}
	a.clientLock.Lock()
	if a.client == client {
		a.client = nil
	}
	a.clientLock.Unlock()
	a.quitLock.Lock()
	a.quitting = true
	a.quitLock.Unlock()
	a.logger.Printf("Core shutdown accepted; quitting desktop")
	return nil
}

// ReportFrontendError records Vue and browser errors that would otherwise only
// appear in the hidden WebView developer console.
func (a *App) ReportFrontendError(message, stack string) {
	const maxLength = 16 * 1024
	value := strings.TrimSpace(message)
	if stack = strings.TrimSpace(stack); stack != "" {
		value += "\n" + stack
	}
	if len(value) > maxLength {
		value = value[:maxLength] + "…"
	}
	a.reportError("frontend", fmt.Errorf("%s", value))
}

func (a *App) GetLogDirectory() string { return logging.Directory() }

// syncAccountProfile 拉取功能权限与头像地址，写回会话与 App.features。
// 读不到权限时关闭全部功能与管理入口；头像仍保留已知展示值。
func (a *App) syncAccountProfile(ctx context.Context, client *account.Client, session *account.Session) {
	request, valid := a.beginAccountProfileRequest(session)
	if !valid {
		return
	}
	flags, scope, avatar, _ := a.readAccountProfile(ctx, client, session)
	a.accountMu.Lock()
	if a.accountSession == session && a.accountRevision == request {
		session.User.Avatar = avatar
		a.features = flags
		a.adminScope = scope
	}
	a.accountMu.Unlock()
}

// conflictObjectKey 生成不覆盖任何现有文件的冲突副本路径。
//
// 规则来自路线图切片 3：保双方、冲突副本、不覆盖。
// 先尝试 “原名 (冲突副本).ext”；若仍被占用则递增 “(冲突副本2)”。
func conflictObjectKey(versions map[string]int64, key string) string {
	ext := filepath.Ext(key)
	base := strings.TrimSuffix(key, ext)
	if _, exists := versions[base+" (冲突副本)"+ext]; !exists {
		return base + " (冲突副本)" + ext
	}
	for i := 2; ; i++ {
		candidate := base + " (冲突副本" + strconv.Itoa(i) + ")" + ext
		if _, exists := versions[candidate]; !exists {
			return candidate
		}
	}
}

// sameContentOnRemote 判断远端该路径的现有内容是否与本地文件相同。
//
// 只在**我们即将因版本冲突去建副本**时调用：那一刻远端内容已被别人改过，
// 若改出来恰好和我们这次要写的字节一致，就没必要再留一份副本。
//
// 返回 true 表示「同一内容，忽略这次冲突」。
// 任何存疑情形（远端无哈希、本地读文件失败）都返回 false —— 走冲突副本，
// 代价只是一份多余副本，而误判为「相同」会**丢掉用户这次上传的内容**。
func sameContentOnRemote(objects []drive.Object, objectKey, localPath string) bool {
	var remoteHash string
	for _, obj := range objects {
		if obj.Path == objectKey {
			remoteHash = obj.ContentMd5
			break
		}
	}
	if remoteHash == "" {
		return false // 远端未记录哈希（存量/旧客户端上传）：无从比对，按冲突处理
	}
	localHash, err := fileContentMD5(localPath)
	if err != nil {
		return false
	}
	return strings.EqualFold(localHash, remoteHash)
}

// registerNamespace 清理「此电脑」里的 EasyShare 条目，为登录后的挂载做准备。
//
// 「此电脑」里只该有**两个**盘：网盘（个人）与共享，都由 refreshSpaceMounts 在登录后
// 按实际授权挂载（见 spacemount.go）。局域网收件箱是本机目录，从文件管理器正常访问即可，
// 不单独占一个条目——多一个条目只会让「哪个是我的网盘」变得不清楚。
func (a *App) registerNamespace() {
	namespace.Log = a.logger.Printf

	// 清掉上次会话（或上次崩溃）留下的条目，含早期版本注册过的局域网条目。
	//
	// 必须无条件清：进程刚起，本次还没挂过任何东西，unmountAllSpaces 会因为
	// 「没挂过」而跳过清理，于是残留条目会一直留在「此电脑」里点进去报错。
	a.clearSpaceEntriesOnStartup()
}

// clearSpaceEntriesOnStartup 启动时无条件移除两个云端空间条目。
//
// 它们的有效性完全取决于登录态，而进程刚起时没有登录态。登录后
// refreshSpaceMounts 会按实际授权重新挂上。
func (a *App) clearSpaceEntriesOnStartup() {
	stale := []namespace.Entry{
		{CLSID: namespace.PersonalCLSID()},
		{CLSID: namespace.SharedCLSID()},
		// 早期版本把局域网目录也注册成一个条目，导致「此电脑」里出现三个盘。
		// 这里主动清掉，否则老用户升级后会一直留着那个多余条目。
		{CLSID: namespace.LANCLSID()},
	}
	if err := namespace.Unregister(stale); err != nil {
		a.logger.Printf("namespace clear stale space entries: %v", err)
	}
}

func (a *App) trayReady() {
	a.logger.Printf("system tray ready")
	a.updateTrayStatus()
}

func (a *App) showWindow() {
	runtime.WindowShow(a.ctx)
	runtime.WindowUnminimise(a.ctx)
}

func (a *App) quitFromTray() {
	a.logger.Printf("quit requested from tray")
	a.quitAll()
}

// beginQuit 置退出标记并尽力优雅停 Core（watchdog 见标记后不再拉起），重复调用安全。
// 需要在退出前插入额外动作的调用方（如升级前启动安装包），应在 beginQuit 与
// runtime.Quit 之间执行该动作。
func (a *App) beginQuit() {
	a.quitLock.Lock()
	if a.quitting {
		a.quitLock.Unlock()
		return
	}
	a.quitting = true
	a.quitLock.Unlock()

	// 给 Core shutdown 加超时，避免 Core 无响应时阻塞退出流程（macOS 上常见）
	if client, err := a.coreClient(); err == nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		done := make(chan struct{})
		go func() {
			_ = client.Action(shutdownCtx, "/api/shutdown")
			close(done)
		}()
		select {
		case <-done:
			a.logger.Printf("Core shutdown completed")
		case <-shutdownCtx.Done():
			a.logger.Printf("Core shutdown timed out, forcing quit")
		}
		cancel()
	}

	// 正常退出仅断开 CfApi 回调，保留持久注册及占位符身份。
	// 注销会删除未水合文件、普通化目录，不能用于进程资源释放。
	a.unmountCfapiSpaces()
}

// quitAll 优雅退出：停 Core 后关闭窗口（托盘退出与升级应用共用一条链路）。
func (a *App) quitAll() {
	a.beginQuit()
	runtime.Quit(a.ctx)
}

func (a *App) isQuitting() bool {
	a.quitLock.Lock()
	defer a.quitLock.Unlock()
	return a.quitting
}

func (a *App) updateTrayStatus() {
	client, err := a.coreClient()
	status := "已停止"
	if err == nil {
		if snap, snapErr := client.Snapshot(a.ctx); snapErr == nil && snap.Status.Core {
			status = "运行中"
		}
	}
	select {
	case a.trayStatusCh <- status:
	default:
	}
}

// eventStream 订阅 Core 的 WebSocket 事件流，将每条事件转发为 Wails 前端事件。
// 断线后指数退避重连（1s → 2s → 4s → 最大 8s），退出时自动停止。
func (a *App) eventStream() {
	backoff := time.Second
	const maxBackoff = 8 * time.Second

	for {
		if a.isQuitting() {
			return
		}
		client, session, err := a.taskClient()
		if err != nil {
			time.Sleep(backoff)
			backoff = min(backoff*2, maxBackoff)
			continue
		}

		ctx, cancel := context.WithCancel(context.Background())
		a.accountMu.Lock()
		if a.accountSession != session {
			a.accountMu.Unlock()
			cancel()
			continue
		}
		a.taskEventsCancel = cancel
		a.accountMu.Unlock()
		err = client.SubscribeEvents(ctx, func(raw []byte) {
			// 会话检查与交付串行，旧订阅不能把任务和路径交给新账号。
			a.accountMu.RLock()
			defer a.accountMu.RUnlock()
			if a.accountSession != session {
				return
			}
			// 转发原始 JSON 给前端，前端按 type 字段分发
			runtime.EventsEmit(a.ctx, "core-event", string(raw))
			// 传输完成/失败时弹系统通知
			a.notifyTransfer(raw)
		})
		cancel()
		if !a.taskSessionCurrent(session) {
			backoff = time.Second
			continue
		}

		if a.isQuitting() {
			return
		}
		a.logger.Printf("event stream disconnected: %v, reconnecting in %v", err, backoff)
		time.Sleep(backoff)
		backoff = min(backoff*2, maxBackoff)
	}
}

// notifyTransfer 解析事件 JSON，传输完成或失败时弹系统通知。
func (a *App) notifyTransfer(raw []byte) {
	var event struct {
		Type string `json:"type"`
		Data struct {
			FileName string `json:"fileName"`
			Status   string `json:"status"`
			Peer     string `json:"peer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		return
	}
	if event.Type != "transfer.updated" {
		return
	}
	switch event.Data.Status {
	case "completed":
		_ = runtime.SendNotification(a.ctx, runtime.NotificationOptions{
			Title: "传输完成",
			Body:  event.Data.FileName + " — " + event.Data.Peer,
		})
	case "failed":
		_ = runtime.SendNotification(a.ctx, runtime.NotificationOptions{
			Title: "传输失败",
			Body:  event.Data.FileName + " — " + event.Data.Peer,
		})
	}
}

// watchdog monitors Core health and restarts it if unresponsive.
func (a *App) watchdog() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	failures := 0

	for range ticker.C {
		if a.isQuitting() {
			return
		}
		if desktop.CoreHealthy(a.processOptions) {
			if failures > 0 {
				a.logger.Printf("watchdog: Core recovered (was unhealthy for %d checks)", failures)
			}
			failures = 0
			continue
		}
		failures++
		if failures < 3 {
			continue
		}
		a.logger.Printf("watchdog: Core unresponsive for %d checks, restarting", failures)
		failures = 0

		if err := desktop.EnsureCore(a.ctx, a.processOptions); err != nil {
			a.reportError("watchdog restart Core", err)
			a.logger.Printf("watchdog: restart failed: %v", err)
			continue
		}
		baseURL := "http://" + net.JoinHostPort(a.config.APIHost, strconv.Itoa(a.config.APIPort))
		a.clientLock.Lock()
		a.client = desktop.NewClient(baseURL, a.config.APIToken)
		a.clientLock.Unlock()
		a.logger.Printf("watchdog: Core restarted successfully")
		a.updateTrayStatus()
	}
}
