//go:build windows

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/cfapi"
	"easyshare/internal/cfmount"
	"easyshare/internal/drive"
	"easyshare/internal/explorerview"
	"easyshare/internal/fsutil"
	"easyshare/internal/namespace"
	"easyshare/internal/shellroot"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

type nativeWorkspacePlan struct {
	space, name, identity, subtitle string
	readOnly                        bool
}

// nativeWorkspacePlans 先核对整份空间身份，歧义响应不能覆盖另一空间的原生根。
func nativeWorkspacePlans(base, userID string, spaces []account.Space) ([]nativeWorkspacePlan, error) {
	userNumber, err := strconv.ParseInt(userID, 10, 64)
	if err != nil || userNumber <= 0 || strconv.FormatInt(userNumber, 10) != userID || strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("原生工作区缺少稳定服务器或账号身份")
	}
	seen := map[string]bool{}
	var plans []nativeWorkspacePlan
	for _, space := range spaces {
		selector, fallback := "", ""
		switch space.SpaceType {
		case account.SpaceShared:
			selector, fallback = drive.SpaceShared, "公司资料"
		case account.SpaceDepartment, account.SpaceTeam:
			selector = space.SpaceID
			id, err := strconv.ParseInt(selector, 10, 64)
			if err != nil || id <= 0 || strconv.FormatInt(id, 10) != selector {
				return nil, fmt.Errorf("协同空间缺少稳定空间身份")
			}
			fallback = "部门文档"
			if space.SpaceType == account.SpaceTeam {
				fallback = "项目团队"
			}
		default:
			continue
		}
		if seen[selector] {
			return nil, fmt.Errorf("控制面返回了重复的协同空间身份")
		}
		seen[selector] = true
		if space.Status != "0" || space.QuotaBytes == account.QuotaUnset {
			continue
		}
		switch space.Permission {
		case "owner", "manage", account.PermWrite, account.PermRead:
		default:
			continue
		}
		name := strings.TrimSpace(space.SpaceName)
		if name == "" || space.SpaceType == account.SpaceShared && name == "共享空间" {
			name = fallback
		}
		plans = append(plans, nativeWorkspacePlan{space: selector, name: name,
			identity: nativeSpaceIdentity(base, userID, selector), subtitle: usageSubtitle(space), readOnly: space.Permission == account.PermRead})
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].space < plans[j].space })
	return plans, nil
}

// 管理锁只保护世代与索引；网络、扫描和 Mount.Close 均在锁外执行。
type nativeWorkspaceMounts struct {
	mu         sync.Mutex
	session    *account.Session
	userID     string
	base       string
	lifetime   *nativeMountLifetime
	refreshing bool
	slots      chan struct{}
	roots      map[string]*nativeWorkspaceRoot
	states     map[string]NativeWorkspaceInfo
	localPaths map[string]string
}

type nativeWorkspaceRoot struct {
	plan nativeWorkspacePlan
	// 以下展示快照仅由管理锁读写，plan 保持不可变供 I/O 回调使用。
	displayedName, displayedSubtitle string
	root                             string
	lifetime                         *nativeMountLifetime
	mounting                         bool // 由管理锁保护，允许下一次权限刷新重试失败的连接。
	mu                               sync.Mutex
	mount                            *cfapi.Mount
	entry                            namespace.Entry
	cache                            *nativeCacheController
	deletion                         *nativeDeleteCoordinator
	watcher                          *explorerview.Watcher
	undo                             io.Closer
	closeOne                         sync.Once
}

func (r *nativeWorkspaceRoot) close(logf func(string, ...any)) {
	// 先取消所有 I/O，再等待扫描互斥；注销 CFAPI 会破坏本机内容，不能用于收尾。
	r.lifetime.cancel()
	r.closeOne.Do(func() {
		r.mu.Lock()
		watcher, undo, mount := r.watcher, r.undo, r.mount
		r.mount, r.cache, r.deletion = nil, nil, nil
		r.watcher, r.undo = nil, nil
		r.mu.Unlock()
		// 菜单/内核的收尾可能等待回调，不能持扫描锁让回调等待自己。
		if watcher != nil {
			watcher.Close()
		}
		if undo != nil {
			if err := undo.Close(); err != nil {
				logf("协同原生菜单收尾 %s: %v", r.plan.space, err)
			}
		}
		if mount != nil {
			if err := mount.Close(); err != nil {
				logf("协同原生根断连 %s: %v", r.plan.space, err)
			}
		}
		if err := namespace.Unregister([]namespace.Entry{r.entry}); err != nil {
			logf("协同原生入口撤去 %s: %v", r.plan.space, err)
		}
	})
}

func (a *App) nativeWorkspacesChanged(session *account.Session) {
	a.accountMu.RLock()
	current := session != nil && a.accountSession == session
	a.accountMu.RUnlock()
	if current && a.ctx != nil {
		runtime.EventsEmit(a.ctx, "cloud:native-spaces-changed")
	}
}

// 保留提醒独立于当前选择的空间；撤权后员工仍能从提醒打开本人原目录。
func (a *App) notifyNativeWorkspaceRetained(root *nativeWorkspaceRoot, session *account.Session, message string) {
	a.accountMu.RLock()
	current := a.accountSession == session && session != nil && session.User.UserID == root.entry.UserID &&
		root.plan.identity == nativeSpaceIdentity(strings.TrimSpace(a.config.PlatformBaseURL), session.User.UserID, root.plan.space)
	a.accountMu.RUnlock()
	if !current || a.ctx == nil {
		return
	}
	info, err := os.Lstat(root.root)
	if err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		runtime.EventsEmit(a.ctx, "cloud:native-space-retained", map[string]string{"ownerId": root.entry.UserID,
			"space": root.plan.space, "spaceName": root.plan.name, "message": message})
	}
}

func (a *App) clearNativeWorkspaceEntriesOnStartup() {
	entries, err := namespace.OwnedNativeEntries(filepath.Dir(a.configPath))
	if err == nil {
		err = namespace.Unregister(entries)
	}
	if err != nil {
		a.logger.Printf("清理历史协同原生入口: %v", err)
	}
}

func (a *App) stopNativeWorkspaces(expected *nativeMountLifetime, message string) {
	m := &a.nativeWorkspaces
	m.mu.Lock()
	if expected != nil && m.lifetime != expected {
		m.mu.Unlock()
		return
	}
	if m.lifetime != nil {
		m.lifetime.cancel()
	}
	var roots []*nativeWorkspaceRoot
	for space, root := range m.roots {
		root.lifetime.cancel()
		roots = append(roots, root)
		info := m.states[space]
		info.State, info.Message, info.CanCache = "paused", message, false
		info.LocalContentRetained = m.localPaths[space] != ""
		info.CanOpen = info.LocalContentRetained
		m.states[space] = info
	}
	session := m.session
	m.roots, m.lifetime, m.refreshing = map[string]*nativeWorkspaceRoot{}, nil, false
	m.mu.Unlock()
	for _, root := range roots {
		root.close(a.logger.Printf)
	}
	a.nativeWorkspacesChanged(session)
}

// 捕获为空的旧刷新不能在稍后的登录之后撤去新账号的根。
func (a *App) stopCapturedNativeWorkspaces(session *account.Session, base, message string) {
	m := &a.nativeWorkspaces
	m.mu.Lock()
	a.accountMu.RLock()
	current := a.accountSession == session && strings.TrimSpace(a.config.PlatformBaseURL) == base
	expected := m.lifetime
	a.accountMu.RUnlock()
	m.mu.Unlock()
	if current && expected != nil {
		a.stopNativeWorkspaces(expected, message)
	}
}

func (a *App) unmountCapturedPersonalSpace(session *account.Session, base string) {
	a.cfapi.mu.Lock()
	a.accountMu.RLock()
	current := a.accountSession == session && strings.TrimSpace(a.config.PlatformBaseURL) == base
	expected := a.cfapi.lifetime
	a.accountMu.RUnlock()
	a.cfapi.mu.Unlock()
	if current && expected != nil {
		a.unmountCfapiLifetime(expected)
	}
}

func (a *App) refreshNativeWorkspaces() {
	a.accountMu.RLock()
	session, base := a.accountSession, strings.TrimSpace(a.config.PlatformBaseURL)
	userID := ""
	if session != nil {
		userID = session.User.UserID
	}
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" || base == "" {
		a.stopCapturedNativeWorkspaces(session, base, "登录已退出，本机副本与未提交修改保留")
		return
	}
	m := &a.nativeWorkspaces
	m.mu.Lock()
	var old []*nativeWorkspaceRoot
	if m.session != session || m.base != base || m.userID != userID {
		if m.lifetime != nil {
			m.lifetime.cancel()
		}
		for _, root := range m.roots {
			root.lifetime.cancel()
			old = append(old, root)
		}
		m.session, m.base, m.lifetime, m.refreshing = session, base, nil, false
		m.userID = userID
		m.roots, m.states, m.localPaths = map[string]*nativeWorkspaceRoot{}, map[string]NativeWorkspaceInfo{}, map[string]string{}
	}
	started := m.lifetime == nil
	if started {
		m.lifetime = newNativeMountLifetime()
		m.slots = make(chan struct{}, 2) // 同时只构建两个根，不阻塞后续权限刷新。
	}
	lifetime, slots := m.lifetime, m.slots
	if m.refreshing {
		m.mu.Unlock()
		return
	}
	m.refreshing = true
	m.mu.Unlock()
	for _, root := range old {
		root.close(a.logger.Printf)
	}
	if started {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-lifetime.ctx.Done():
					return
				case <-ticker.C:
					a.refreshNativeWorkspaces()
				}
			}
		}()
	}
	defer func() {
		m.mu.Lock()
		if m.lifetime == lifetime {
			m.refreshing = false
		}
		m.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(lifetime.ctx, 15*time.Second)
	defer cancel()
	token := a.boundSessionToken(session, base, userID)
	if token() == "" {
		a.stopNativeWorkspaces(lifetime, "账号已变化，本机副本与未提交修改保留")
		return
	}
	accountClient := account.New(base)
	permission, err := accountClient.MyPermission(ctx, token())
	if err != nil {
		if errors.Is(err, account.ErrUnauthorized) {
			a.stopNativeWorkspaces(lifetime, "账号授权已失效，本机副本与未提交修改保留")
		} else {
			a.logger.Printf("核对协同原生权限失败，未增加新根: %v", err)
		}
		return
	}
	if permission.UserID == "" || permission.UserID != userID {
		a.stopNativeWorkspaces(lifetime, "控制面账号身份核验失败，本机内容保留；请重新登录")
		return
	}
	spaces, err := accountClient.MySpaces(ctx, token())
	if err != nil {
		if errors.Is(err, account.ErrUnauthorized) {
			a.stopNativeWorkspaces(lifetime, "账号授权已失效，本机副本与未提交修改保留")
		} else {
			a.logger.Printf("刷新协同原生空间失败，保留当前连接: %v", err)
		}
		return
	}
	if !permission.Shared {
		spaces = nil // 协同功能关闭时撤去所有协同原生入口，不影响已下载字节。
	}
	plans, err := nativeWorkspacePlans(base, userID, spaces)
	if err != nil {
		a.logger.Printf("协同原生空间身份核验: %v", err)
		a.stopNativeWorkspaces(lifetime, "空间身份核验失败，本机内容保留；请联系管理员")
		return
	}
	keep := map[string]nativeWorkspacePlan{}
	for _, plan := range plans {
		keep[plan.space] = plan
	}
	var stale, pending []*nativeWorkspaceRoot
	m.mu.Lock()
	if m.lifetime != lifetime || lifetime.ctx.Err() != nil || token() == "" {
		m.mu.Unlock()
		return
	}
	for space, root := range m.roots {
		plan, exists := keep[space]
		if !exists || plan.readOnly != root.plan.readOnly {
			root.lifetime.cancel()
			stale = append(stale, root)
			delete(m.roots, space)
			info := m.states[space]
			info.State, info.CanCache = "paused", false
			info.Message = "空间权限或状态已变化，原生同步已断开；本机副本与修改保留"
			info.LocalContentRetained = m.localPaths[space] != ""
			info.CanOpen = info.LocalContentRetained
			m.states[space] = info
		}
	}
	for _, plan := range plans {
		root := m.roots[plan.space]
		info := m.states[plan.space]
		if root != nil && info.CanCache {
			if root.displayedName != plan.name || root.displayedSubtitle != plan.subtitle {
				entry, entryErr := namespace.NativeSpaceEntry(namespace.IconFromBuild(), plan.identity, root.root, userID, plan.name, plan.subtitle, plan.readOnly)
				a.accountMu.RLock()
				if entryErr == nil && a.accountSession == session {
					entryErr = namespace.Register([]namespace.Entry{entry})
				}
				a.accountMu.RUnlock()
				if entryErr != nil {
					a.logger.Printf("更新协同原生空间名称: %v", entryErr)
				} else {
					root.displayedName, root.displayedSubtitle = plan.name, plan.subtitle
				}
			}
			info.SpaceName = plan.name
			m.states[plan.space] = info
			continue
		}
		if root == nil {
			rootPath := filepath.Join(filepath.Dir(a.configPath), "cloud-drive", plan.identity)
			entry, entryErr := namespace.NativeSpaceEntry(namespace.IconFromBuild(), plan.identity, rootPath, userID, plan.name, plan.subtitle, plan.readOnly)
			if entryErr != nil {
				continue
			}
			rootContext, rootCancel := context.WithCancel(lifetime.ctx)
			root = &nativeWorkspaceRoot{plan: plan, displayedName: plan.name, displayedSubtitle: plan.subtitle,
				root: rootPath, entry: entry, lifetime: &nativeMountLifetime{ctx: rootContext, cancel: rootCancel}}
			m.roots[plan.space] = root
		}
		if !root.mounting {
			root.mounting = true
			m.states[plan.space] = NativeWorkspaceInfo{Space: plan.space, SpaceName: plan.name, State: "connecting", ReadOnly: plan.readOnly,
				Message: "正在连接原生工作区", LocalContentRetained: m.localPaths[plan.space] != ""}
			pending = append(pending, root)
		}
	}
	m.mu.Unlock()
	// 同一路径重连前必须完成旧句柄收尾，取消旧请求不等于旧挂载已经关闭。
	for _, root := range stale {
		root.close(a.logger.Printf)
		a.notifyNativeWorkspaceRetained(root, session, "工作区权限或状态已变化，本机副本与未提交修改保留")
	}
	a.nativeWorkspacesChanged(session)
	for _, root := range pending {
		go func(root *nativeWorkspaceRoot) {
			select {
			case <-root.lifetime.ctx.Done():
				return
			case slots <- struct{}{}:
			}
			defer func() { <-slots }()
			a.buildNativeWorkspace(root, session, base)
		}(root)
	}
}

func (a *App) buildNativeWorkspace(root *nativeWorkspaceRoot, session *account.Session, base string) {
	m := &a.nativeWorkspaces
	defer func() {
		m.mu.Lock()
		if m.roots[root.plan.space] == root {
			root.mounting = false
		}
		m.mu.Unlock()
	}()
	fail := func(err error) {
		if root.lifetime.ctx.Err() != nil {
			return
		}
		a.logger.Printf("连接协同原生工作区 %s: %v", root.plan.space, err)
		a.nativeWorkspaceResult(root, session, "error", "工作区连接未完成，请检查网络或联系管理员；本机内容保留", false)
	}
	if !cfapi.Available() {
		fail(fmt.Errorf("系统不支持 Cloud Files API"))
		return
	}
	ctx, cancel := context.WithTimeout(root.lifetime.ctx, 60*time.Second)
	defer cancel()
	bound := a.boundSessionToken(session, base, root.entry.UserID)
	token := func() string {
		if root.lifetime.ctx.Err() != nil {
			return ""
		}
		return bound()
	}
	if token() == "" {
		return
	}
	stateDir := filepath.Join(filepath.Dir(a.configPath), "cfapi-state", root.plan.identity)
	client := &nativeWorkspaceClient{Client: drive.New(base), space: root.plan.space, readOnly: root.plan.readOnly, token: token}
	client.Sessions = drive.NewSessionStore(filepath.Join(stateDir, "upload-sessions"))
	capabilities, err := client.Capabilities(ctx, token())
	if err != nil {
		fail(err)
		return
	}
	client.VerifyUploadCommit = capabilities.UploadCommitVerification
	if !root.plan.readOnly && !capabilities.UploadCommitVerification {
		fail(fmt.Errorf("控制面尚未提供可靠上传发布校验"))
		return
	}
	providerID, err := windows.GUIDFromString(root.entry.CLSID)
	if err != nil {
		fail(err)
		return
	}
	cfg := cfmount.Config{RootPath: root.root, Space: root.plan.space, Client: client, Token: token,
		ProviderName: "EasyShare 协同网盘", ProviderID: providerID, ReadOnly: root.plan.readOnly, EnforceFileRoles: true}
	controller := &nativeCacheController{}
	list, reconcile, err := prepareNativeCFAPI(withNativeCacheController(ctx, controller), cfg, stateDir, root.plan.identity, root.lifetime.ctx)
	if err != nil {
		fail(err)
		return
	}
	safeRecycle, err := client.SupportsSafeRecycle(ctx, token(), root.plan.space)
	if err != nil || !root.plan.readOnly && !safeRecycle {
		fail(fmt.Errorf("控制面安全回收能力不足: %v", err))
		return
	}
	if err := os.MkdirAll(root.root, 0700); err != nil {
		fail(err)
		return
	}
	if err := nativeDeleteSafeRoot(root.root); err != nil {
		fail(err)
		return
	}
	m.mu.Lock()
	if m.roots[root.plan.space] == root && token() != "" {
		m.localPaths[root.plan.space] = root.root
	}
	m.mu.Unlock()
	info, registered, err := cfapi.QuerySyncRootStandardInfo(root.root)
	if err != nil || registered && (info.ProviderName != cfg.ProviderName || string(info.Identity) != root.plan.identity) {
		fail(fmt.Errorf("已有同步根归属不符: %v", err))
		return
	}
	processUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		fail(err)
		return
	}
	shellID := "EasyShare 协同!" + processUser.User.Sid.String() + "!" + root.plan.identity
	if err := shellroot.Register(root.root, shellID, root.plan.name, namespace.IconFromBuild()+",0", "1.0", []byte(root.plan.identity)); err != nil {
		fail(err)
		return
	}
	if err := shellroot.SuppressGeneratedNavigation(shellID, root.root); err != nil {
		fail(err)
		return
	}
	openRemote := cfmount.Open(cfg)
	open := func(request context.Context, path string, offset, length int64) (io.ReadCloser, error) {
		request, cancel := nativeLifetimeContext(request, root.lifetime.ctx)
		reader, err := openRemote(request, path, offset, length)
		if err != nil {
			cancel()
			return nil, err
		}
		return &nativeLifetimeReader{ReadCloser: reader, cancel: cancel}, nil
	}
	var deletion *nativeDeleteCoordinator
	operations := &cfapi.OperationCallbacks{Before: func(context.Context, cfapi.OperationRequest) error { return errNativeWorkspaceReadOnly }}
	if !root.plan.readOnly {
		deletion, err = newNativeDeleteCoordinator(cfg, stateDir, root.plan.identity, controller.Engine)
		if err != nil {
			fail(err)
			return
		}
		deletion.onChanged = func() { go a.cloudMutationChanged() }
		controller.BeforeScan = deletion.BeforeReconcile
		operations = deletion.Callbacks()
	}
	mount, err := cfapi.MountSpace(cfapi.MountOptions{RootPath: root.root, Provider: cfapi.ProviderInfo{Name: cfg.ProviderName, Version: "1.0", ID: cfg.ProviderID},
		SyncRootIdentity: []byte(root.plan.identity), List: list, Open: open, Operations: operations})
	if err != nil {
		fail(err)
		return
	}
	if deletion != nil {
		deletion.Callbacks(mount)
	}
	m.mu.Lock()
	a.accountMu.RLock()
	if m.roots[root.plan.space] != root || a.accountSession != session || session.User.UserID != root.entry.UserID || strings.TrimSpace(a.config.PlatformBaseURL) != base || root.lifetime.ctx.Err() != nil {
		a.accountMu.RUnlock()
		m.mu.Unlock()
		_ = mount.Close()
		return
	}
	if err := namespace.Register([]namespace.Entry{root.entry}); err != nil {
		_ = namespace.Unregister([]namespace.Entry{root.entry})
		a.accountMu.RUnlock()
		m.mu.Unlock()
		_ = mount.Close()
		fail(err)
		return
	}
	root.mu.Lock()
	root.mount, root.cache, root.deletion = mount, controller, deletion
	root.watcher = explorerview.Start(root.lifetime.ctx, explorerview.Options{Root: root.root, StateFile: filepath.Join(stateDir, "explorer-view.json"), Logf: a.logger.Printf})
	root.mu.Unlock()
	a.accountMu.RUnlock()
	m.mu.Unlock()
	a.nativeWorkspaceResult(root, session, "ready", nativeWorkspaceReadyMessage(root.plan.readOnly), true)
	if deletion != nil {
		menu, err := a.startNativeUndoMenu(root.root, mount, deletion, root.lifetime)
		if err != nil {
			a.logger.Printf("协同可撤销删除菜单: %v", err)
		} else {
			root.mu.Lock()
			if root.lifetime.ctx.Err() == nil {
				root.undo = menu
			} else {
				_ = menu.Close()
			}
			root.mu.Unlock()
		}
	}
	go a.nativeWorkspaceSyncLoop(root, session, reconcile)
}

func nativeWorkspaceReadyMessage(readOnly bool) string {
	if readOnly {
		return "只读工作区，本地新增与修改不会上传"
	}
	return "原生工作区已连接"
}

func (a *App) nativeWorkspaceResult(root *nativeWorkspaceRoot, session *account.Session, state, message string, connected bool) {
	m := &a.nativeWorkspaces
	m.mu.Lock()
	if m.session != session || m.roots[root.plan.space] != root || root.lifetime.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	before := m.states[root.plan.space]
	after := before
	after.State, after.Message, after.CanCache = state, message, connected
	after.CanOpen = connected || m.localPaths[root.plan.space] != ""
	after.LocalContentRetained = !connected && m.localPaths[root.plan.space] != ""
	m.states[root.plan.space] = after
	m.mu.Unlock()
	if before != after {
		a.nativeWorkspacesChanged(session)
	}
}

func (a *App) nativeWorkspaceSyncLoop(root *nativeWorkspaceRoot, session *account.Session, reconcile func(*cfapi.Mount) error) {
	ticker := time.NewTicker(cfapiSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-root.lifetime.ctx.Done():
			return
		case <-ticker.C:
			root.mu.Lock()
			mount := root.mount
			if mount == nil || root.lifetime.ctx.Err() != nil {
				root.mu.Unlock()
				return
			}
			err := reconcile(mount)
			root.mu.Unlock()
			if err != nil {
				a.logger.Printf("协同原生同步 %s 失败，本机内容保留: %v", root.plan.space, err)
				message := "部分修改尚未同步，本机内容保留；请检查权限或稍后重试"
				if root.plan.readOnly {
					message = "只读工作区，本地新增与修改不会上传；本机内容保留"
				}
				a.nativeWorkspaceResult(root, session, "error", message, true)
			} else {
				a.nativeWorkspaceResult(root, session, "ready", nativeWorkspaceReadyMessage(root.plan.readOnly), true)
			}
		}
	}
}

func (a *App) nativeWorkspaceInfo(space string) (NativeWorkspaceInfo, error) {
	if space == drive.SpacePersonal {
		a.cfapi.mu.Lock()
		defer a.cfapi.mu.Unlock()
		a.accountMu.RLock()
		defer a.accountMu.RUnlock()
		connected := a.accountSession != nil && a.cfapi.session == a.accountSession && a.cfapi.personal != nil && a.cfapi.lifetime != nil && a.cfapi.lifetime.ctx.Err() == nil
		info := NativeWorkspaceInfo{Space: space, SpaceName: "我的草稿", State: "unavailable", CanOpen: connected, CanCache: connected}
		if connected {
			info.State, info.Message = "ready", "原生工作区已连接"
		} else if a.cfapi.mounting {
			info.State, info.Message = "connecting", "正在连接原生工作区"
		} else {
			info.Message = "个人原生工作区尚未连接"
		}
		return info, nil
	}
	m := &a.nativeWorkspaces
	m.mu.Lock()
	defer m.mu.Unlock()
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if a.accountSession == nil {
		return NativeWorkspaceInfo{Space: space, State: "unavailable", Message: "原生工作区尚未连接当前账号"}, nil
	}
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if m.session == a.accountSession && m.userID == a.accountSession.User.UserID && m.base == base {
		if info, exists := m.states[space]; exists {
			if !info.CanCache && a.nativeLocalWorkspacePath(a.accountSession, base, space) != "" {
				info.CanOpen, info.LocalContentRetained = true, true
			}
			return info, nil
		}
	}
	if a.nativeLocalWorkspacePath(a.accountSession, base, space) != "" {
		return NativeWorkspaceInfo{Space: space, State: "paused", ReadOnly: true, CanOpen: true, LocalContentRetained: true,
			Message: "尚未连接云端，本机副本与未提交修改保留"}, nil
	}
	return NativeWorkspaceInfo{Space: space, State: "unavailable", Message: "此空间尚未连接原生工作区"}, nil
}

// 重启或离线时仍可打开本人原空间的已有目录，目录存在不被当成远端授权。
func (a *App) nativeLocalWorkspacePath(session *account.Session, base, space string) string {
	if session == nil || base == "" || session.User.UserID == "" {
		return ""
	}
	path := filepath.Join(filepath.Dir(a.configPath), "cloud-drive", nativeSpaceIdentity(base, session.User.UserID, space))
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	return path
}

func (a *App) openNativeWorkspace(space string) error {
	if space == drive.SpacePersonal {
		return a.OpenCfapiFolder()
	}
	m := &a.nativeWorkspaces
	m.mu.Lock()
	defer m.mu.Unlock()
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if a.accountSession == nil {
		return fmt.Errorf("原生工作区所属账号已变化")
	}
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	info := m.states[space]
	if root := m.roots[space]; m.session == a.accountSession && m.userID == a.accountSession.User.UserID && m.base == base && root != nil && info.CanCache && root.lifetime.ctx.Err() == nil {
		return fsutil.OpenShellLocation("shell:::" + root.entry.CLSID)
	}
	path := a.nativeLocalWorkspacePath(a.accountSession, base, space)
	if path == "" {
		return fmt.Errorf("当前账号没有此空间的保留目录")
	}
	return fsutil.OpenShellLocation(path)
}

func (a *App) applyNativeWorkspaceCache(space, key string, keep bool) error {
	if space == drive.SpacePersonal {
		return a.applyNativeCache(key, keep)
	}
	if key == "" || strings.ContainsAny(key, "\\:\x00") || filepath.IsAbs(key) || filepath.ToSlash(filepath.Clean(key)) != key || key == "." || key == ".." || strings.HasPrefix(key, "../") {
		return fmt.Errorf("云文件路径无效")
	}
	m := &a.nativeWorkspaces
	m.mu.Lock()
	a.accountMu.RLock()
	root := m.roots[space]
	current := a.accountSession != nil && m.session == a.accountSession && m.userID == a.accountSession.User.UserID && m.base == strings.TrimSpace(a.config.PlatformBaseURL)
	a.accountMu.RUnlock()
	m.mu.Unlock()
	if !current || root == nil {
		return fmt.Errorf("原生工作区未连接当前账号")
	}
	root.mu.Lock()
	defer root.mu.Unlock()
	if root.lifetime.ctx.Err() != nil || root.mount == nil || root.cache == nil || root.cache.Apply == nil {
		return fmt.Errorf("原生工作区已断开，不能修改缓存状态")
	}
	ctx, cancel := context.WithTimeout(root.lifetime.ctx, 60*time.Second)
	defer cancel()
	return root.cache.Apply(ctx, root.mount, key, keep)
}

func (a *App) nativeDeleteMountCurrent(mount *cfapi.Mount, deletion *nativeDeleteCoordinator, lifetime *nativeMountLifetime) bool {
	a.cfapi.mu.Lock()
	personal := a.cfapi.personal == mount && a.cfapi.deleteCoordinator == deletion && a.cfapi.lifetime == lifetime
	a.cfapi.mu.Unlock()
	if personal {
		return lifetime.ctx.Err() == nil
	}
	m := &a.nativeWorkspaces
	m.mu.Lock()
	var candidate *nativeWorkspaceRoot
	for _, root := range m.roots {
		if root.lifetime == lifetime {
			candidate = root
			break
		}
	}
	m.mu.Unlock()
	if candidate == nil {
		return false
	}
	candidate.mu.Lock()
	defer candidate.mu.Unlock()
	return lifetime.ctx.Err() == nil && candidate.mount == mount && candidate.deletion == deletion
}
