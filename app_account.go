// 桌面端账号会话（登录/登出/持久化/恢复/校验）、个人资料与服务配置桥接。
package main

import (
	"context"
	"easyshare/internal/account"
	"easyshare/internal/knowledge"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Login 用用户名密码向账号控制面登录，成功后把会话（含 JWT）保存在桌面端，
// 返回可展示的用户信息（不含 token）。见 docs/adr/0007。
func (a *App) Login(username, password string) (AuthUser, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return AuthUser{}, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.Lock()
	a.accountRevision++
	loginRevision := a.accountRevision
	a.accountMu.Unlock()
	client := account.New(base)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := client.Login(ctx, username, password)
	if err != nil {
		a.logger.Printf("login failed for %q: %v", username, err)
		return AuthUser{}, err
	}
	// 与知识会话同步/注销串行提交，避免旧注销在新账号登录后清掉其会话。
	a.knowledgeSyncMu.Lock()
	a.accountMu.Lock()
	if a.accountRevision != loginRevision {
		a.accountMu.Unlock()
		a.knowledgeSyncMu.Unlock()
		return AuthUser{}, staleProfileError()
	}
	a.cancelTaskEventsLocked()
	a.accountSession = session
	a.accountRevision++
	a.features = account.FeatureFlags{}
	a.adminScope = account.AdminScopeNone
	a.accountMu.Unlock()
	// 新账号接管前清理旧企业知识会话；后续探测失败也不能继续借用旧身份。
	a.clearKnowledgeSSOLocked()
	a.knowledgeSyncMu.Unlock()
	// 权限与头像要登录后才知道；未确认权限时功能保持关闭。
	a.syncAccountProfile(ctx, client, session)
	a.SetDropSpace("")
	a.saveAccountSession(session)
	a.logger.Printf("user logged in: %s", session.User.UserName)
	a.publishTrayUser()
	// 按该账号实际拥有的空间挂「此电脑」条目。异步：挂载要回控制面读空间，
	// 不该把登录这一步拖慢，登录成功与否也不取决于它。
	go a.refreshSpaceMounts()
	// 登录后才知道租户服务拓扑：先按控制面校正本机知识会话地址，再用控制面令牌
	// 自动登录知识服务（SSO）——员工不再二次输入知识账号口令。
	go a.syncKnowledgeAccess()
	return a.CurrentUser(), nil
}

// Logout 清除本地会话，并尽力通知控制面登出。
func (a *App) Logout() {
	a.knowledgeSyncMu.Lock()
	a.accountMu.Lock()
	session := a.accountSession
	a.accountMu.Unlock()
	if !a.clearAccountSessionIf(session) {
		a.knowledgeSyncMu.Unlock()
		return
	}
	// 统一登录得来的知识会话随账号一起失效；用户手动登录的知识会话保留，不动用户自己的配置。
	a.clearKnowledgeSSOLocked()
	// 先卸盘再通知控制面：会话已清空，挂着的盘此刻已经不可用，留着只会让用户点进去报错
	a.unmountAllSpaces()
	a.knowledgeSyncMu.Unlock()
	if session == nil {
		return
	}
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := account.New(base).Logout(ctx, session.Token); err != nil {
			a.logger.Printf("logout notify failed: %v", err)
		}
	}
	a.publishTrayUser()
}

// accountSessionPath 返回账号会话落盘位置：与 config.json 同目录，按用户隔离。
func (a *App) accountSessionPath() string {
	if strings.TrimSpace(a.configPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.configPath), "account-session.json")
}

func (a *App) saveAccountSession(session *account.Session) {
	// 与清空会话串行，避免旧资料请求在注销后把令牌重新写回磁盘。
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if session == nil || a.accountSession != session {
		return
	}
	path := a.accountSessionPath()
	if path == "" {
		return
	}
	if err := account.SaveSession(path, session); err != nil {
		a.logger.Printf("persist account session: %v", err)
	}
}

func (a *App) clearAccountSession() {
	a.clearAccountSessionMatching(nil, false)
}

func (a *App) clearAccountSessionIf(expected *account.Session) bool {
	return a.clearAccountSessionMatching(expected, true)
}

func (a *App) clearAccountSessionMatching(expected *account.Session, compare bool) bool {
	a.accountMu.Lock()
	if compare && a.accountSession != expected {
		a.accountMu.Unlock()
		return false
	}
	a.cancelTaskEventsLocked()
	a.accountSession = nil
	a.accountRevision++
	a.features = account.FeatureFlags{}
	a.adminScope = ""
	path := a.accountSessionPath()
	if path != "" {
		if err := account.RemoveSession(path); err != nil {
			a.logger.Printf("remove account session: %v", err)
		}
	}
	a.accountMu.Unlock()
	a.SetDropSpace("")
	return true
}

// restoreAccountSession 启动时恢复落盘会话，再异步向控制面校验：
// 网络不通时保留本地登录态供离线使用，只有明确 401 才清空并通知前端回登录页。
func (a *App) restoreAccountSession() {
	path := a.accountSessionPath()
	if path == "" {
		return
	}
	session, err := account.LoadSession(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			a.logger.Printf("load account session: %v", err)
			_ = account.RemoveSession(path)
		}
		return
	}
	if session.Expired(time.Now()) {
		a.logger.Printf("stored account session expired at %s", session.ExpiresAt.Format(time.RFC3339))
		_ = account.RemoveSession(path)
		return
	}
	a.accountMu.Lock()
	a.cancelTaskEventsLocked()
	a.accountSession = session
	a.accountRevision++
	// 落盘身份不能作为授权证据；等待控制面实时确认。
	a.features = account.FeatureFlags{}
	a.adminScope = account.AdminScopeNone
	a.accountMu.Unlock()
	a.logger.Printf("restored account session for %s", session.User.UserName)
	// 前端可能早于 Core 启动完成读取过未登录态；恢复后发布不含令牌的用户快照。
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "auth:restored", a.CurrentUser())
	}
	a.publishTrayUser()
	go a.refreshSpaceMounts()
	go a.validateAccountSession()
	go a.syncKnowledgeAccess()
}

func (a *App) validateAccountSession() {
	client, session, err := a.accountClient()
	if err != nil {
		return
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := a.refreshAccountSession(ctx, client, session); err == nil {
		return
	} else if errors.Is(err, account.ErrUnauthorized) {
		a.knowledgeSyncMu.Lock()
		defer a.knowledgeSyncMu.Unlock()
		// 旧账号的迟到401必须与清空原子比较，不能越过新的登录世代。
		if !a.clearAccountSessionIf(session) {
			return
		}
		a.logger.Printf("account session rejected: %v", err)
		a.clearKnowledgeSSOLocked()
		a.unmountAllSpaces()
		a.publishTrayUser()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "auth:expired")
		}
	} else {
		a.logger.Printf("validate account session (keep offline): %v", err)
	}
}

// ServiceEndpoints 是登录后下发的服务拓扑：客户端只预知控制面一个地址，
// 其余服务地址从这里拿（租户服务发现）。registry=管理员在控制面登记；
// derived=未登记时按同主机默认端口推导（控制面 :8090 → 知识服务 :8000）。
type ServiceEndpoints struct {
	KnowledgeURL       string `json:"knowledgeUrl"`
	KnowledgeURLSource string `json:"knowledgeUrlSource"`
	// KnowledgeURLAuthoritative 为 true 表示地址来自控制面登记，是员工机器的唯一权威源，
	// 本机知识会话与它不一致时必须失效重登（见 reconcileKnowledgeSession）。
	KnowledgeURLAuthoritative bool   `json:"knowledgeUrlAuthoritative"`
	PlatformBaseURL           string `json:"platformBaseUrl"`
}

// ServiceEndpoints 给「知识」页等提供登录后的服务地址。控制面拉取失败不阻塞：
// 回退推导值，员工照样能用（登记只是让同机推导之外的同义部署也能工作）。
func (a *App) ServiceEndpoints() ServiceEndpoints {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	endpoints := ServiceEndpoints{
		KnowledgeURL:       account.DeriveKnowledgeURL(base),
		KnowledgeURLSource: "derived",
		PlatformBaseURL:    base,
	}
	a.accountMu.Lock()
	session := a.accountSession
	a.accountMu.Unlock()
	if session == nil {
		return endpoints
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if cfg, err := account.New(base).ServiceConfig(ctx, session.Token); err == nil && cfg != nil && cfg.KnowledgeURL != "" {
		endpoints.KnowledgeURL = cfg.KnowledgeURL
		endpoints.KnowledgeURLSource = "registry"
		endpoints.KnowledgeURLAuthoritative = true
	}
	return endpoints
}

// reconcileKnowledgeSession 用控制面下发的地址校正本机知识会话，免得员工机器长期停在
// 自己填过的地址（典型是开发留下的 127.0.0.1:8000）上而不自知。规则：
//   - 控制面登记了地址：一律以登记值为准；
//   - 未登记：仅当「控制面不是回环、而本机会话指向回环」时用同主机推导值纠正；
//   - 其余情况不打扰（控制面本身就是回环 = 本地联调）。
//
// 地址一变就失效会话：令牌属于旧服务，静默改写地址后复用旧令牌只会换来一串 401。
// 只在账号控制面已登录时调用——未登录既读不到登记值，也不该动用户本机的联调配置。
//
// 返回对账后应当使用的知识服务地址（空串=控制面没给出可用地址）；调用方接着在该
// 地址上登记 SSO 会话。会话本身仍有效时返回会话当前地址，不去无谓地换服务器。
func (a *App) reconcileKnowledgeSession() string {
	a.accountMu.RLock()
	hasAccount := a.accountSession != nil
	a.accountMu.RUnlock()
	if !hasAccount {
		return ""
	}
	endpoints := a.ServiceEndpoints()
	target := endpoints.KnowledgeURL
	if target == "" {
		return ""
	}
	status, err := a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || status.ServerURL == "" {
		return target
	}
	if account.SameServerURL(status.ServerURL, target) {
		return status.ServerURL
	}
	if !endpoints.KnowledgeURLAuthoritative {
		if account.IsLoopbackURL(endpoints.PlatformBaseURL) || !account.IsLoopbackURL(status.ServerURL) {
			return status.ServerURL
		}
	}
	if err := a.KnowledgeLogout(); err != nil {
		// 旧会话清不掉不阻断后续注册：注册成功会整体覆盖它。
		a.logger.Printf("reconcile knowledge session: %v", err)
		return target
	}
	a.logger.Printf("knowledge session target changed: %s -> %s (旧令牌已失效)", status.ServerURL, target)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "knowledge:target-changed", map[string]string{
			"previous": status.ServerURL,
			"target":   target,
		})
	}
	return target
}

// syncKnowledgeAccess 账号登录/恢复后把知识会话切到统一登录（SSO）：先按控制面拓扑
// 对账地址，再用控制面令牌向知识服务换会话。成功后同一地址上的手动会话被 SSO 接管，
// 员工不再二次输入知识账号口令，功能权限矩阵也才在知识服务端真正生效
// （令牌解析不出控制面身份时按本地账号处理，不受矩阵管辖）。
func (a *App) syncKnowledgeAccess() {
	a.knowledgeSyncMu.Lock()
	defer a.knowledgeSyncMu.Unlock()
	a.registerKnowledgeSSO(a.reconcileKnowledgeSession())
}

// registerKnowledgeSSO 用当前账号令牌登记知识会话。知识服务没接统一登录（旧部署、
// 未配置控制面）时探测失败，保持未登录；不能继续借用上一账号的知识会话。
func (a *App) registerKnowledgeSSO(serverURL string) {
	serverURL = strings.TrimSpace(serverURL)
	if serverURL == "" {
		return
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return
	}
	client, err := a.coreClient()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	status, err := client.KnowledgeRegisterSSO(ctx, serverURL, session.Token)
	if err != nil {
		a.logger.Printf("knowledge sso register (%s): %v", serverURL, err)
		return
	}
	// 探测期间账号可能已登出或换人：这张令牌已不代表当前账号，撤销刚登记的会话。
	a.accountMu.RLock()
	current := a.accountSession
	a.accountMu.RUnlock()
	if current != session {
		if err := a.KnowledgeLogout(); err != nil {
			a.logger.Printf("revoke stale knowledge sso: %v", err)
		}
		return
	}
	a.logger.Printf("knowledge sso ready: user=%s server=%s", status.Username, status.ServerURL)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "knowledge:session-changed")
	}
}

// clearKnowledgeSSO 只清统一登录得来的知识会话；用户手动登录的知识账号保持不动。
func (a *App) clearKnowledgeSSO() {
	a.knowledgeSyncMu.Lock()
	defer a.knowledgeSyncMu.Unlock()
	a.clearKnowledgeSSOLocked()
}

// 调用方持有 knowledgeSyncMu，使身份提交与跨进程注销处于同一顺序。
func (a *App) clearKnowledgeSSOLocked() {
	status, err := a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || status.Mode != knowledge.ModeSSO {
		return
	}
	if err := a.KnowledgeLogout(); err != nil {
		a.logger.Printf("clear knowledge sso: %v", err)
		return
	}
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "knowledge:session-changed")
	}
}

// SaveServiceConfig 管理员登记知识服务地址（空串=清除）。权限裁决在控制面。
func (a *App) SaveServiceConfig(knowledgeURL string) error {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return fmt.Errorf("未配置账号服务地址")
	}
	knowledgeURL = strings.TrimSpace(knowledgeURL)
	// 前置校验给管理员友好文案；控制面仍会校验（两侧双保险），此处拦住最常见的笔误
	if knowledgeURL != "" && !strings.HasPrefix(knowledgeURL, "http://") && !strings.HasPrefix(knowledgeURL, "https://") {
		return fmt.Errorf("地址必须以 http:// 或 https:// 开头，例如 http://192.168.1.10:8000")
	}
	a.accountMu.Lock()
	session := a.accountSession
	a.accountMu.Unlock()
	if session == nil {
		return fmt.Errorf("请先登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := account.New(base).SetServiceConfig(ctx, session.Token, knowledgeURL); err != nil {
		a.reportError("save service config", err)
		return err
	}
	// 管理员改完拓扑后本机立即跟随，不然还要等下次启动才对账。
	go a.syncKnowledgeAccess()
	return nil
}

// publishTrayUser 把当前登录态推给托盘悬浮窗（非阻塞，模式同 updateTrayStatus）。
func (a *App) publishTrayUser() {
	user := a.CurrentUser()
	select {
	case a.trayUserCh <- user:
	default:
		// 通道满则丢弃旧值再放新值，保证悬浮窗拿到最新态。
		select {
		case <-a.trayUserCh:
		default:
		}
		select {
		case a.trayUserCh <- user:
		default:
		}
	}
}

// CurrentUser 返回当前登录态（未登录时 LoggedIn=false）。
func (a *App) CurrentUser() AuthUser {
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	return a.currentUserLocked()
}

// currentUserLocked 在持有 accountMu 时组装 AuthUser。
func (a *App) currentUserLocked() AuthUser {
	if a.accountSession == nil {
		return AuthUser{LoggedIn: false}
	}
	u := a.accountSession.User
	return AuthUser{
		LoggedIn:   true,
		UserID:     u.UserID,
		UserName:   u.UserName,
		NickName:   u.NickName,
		Avatar:     u.Avatar,
		IsAdmin:    a.adminScope == account.AdminScopeAll && a.accountSession.IsAdmin(),
		AdminScope: a.adminScope,
		Features:   a.features,
	}
}

// notifyAccountChanged 让托盘与前端一起拿最新的账号态（昵称/头像/权限）。
func (a *App) notifyAccountChanged() {
	a.publishTrayUser()
	go a.refreshNativeSpaceLabel()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "auth:user-updated")
	}
}

func (a *App) readAccountProfile(ctx context.Context, client *account.Client, session *account.Session) (account.FeatureFlags, string, string, error) {
	flags := account.FeatureFlags{}
	scope := account.AdminScopeNone
	got, permissionErr := client.MyPermission(ctx, session.Token)
	if permissionErr == nil && got != nil && got.UserID != "" && got.UserID != session.User.UserID {
		permissionErr = fmt.Errorf("权限应答与当前账号不一致")
	}
	if permissionErr == nil && got != nil {
		flags = got.FeatureFlags
		if account.HasAdminEntry(got.AdminScope) {
			scope = got.AdminScope
		}
	} else if permissionErr != nil {
		a.logger.Printf("read feature permissions (deny until confirmed): %v", permissionErr)
	}
	avatar := session.User.AvatarURL
	if avatar == "" {
		avatar = session.User.Avatar
	}
	if path, err := client.ProfileAvatarURL(ctx, session.Token); err == nil {
		if path != "" {
			avatar = absoluteAccountURL(a.config.PlatformBaseURL, path)
		}
	} else {
		a.logger.Printf("read account avatar (keep existing): %v", err)
	}
	return flags, scope, avatar, permissionErr
}

// absoluteAccountURL 把控制面返回的相对地址补成可直接渲染的绝对地址。
func absoluteAccountURL(base, path string) string {
	if path == "" || strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

// accountClient 取当前登录会话的控制面客户端（不要求管理员）。
func (a *App) accountClient() (*account.Client, *account.Session, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return nil, nil, fmt.Errorf("请先登录")
	}
	return account.New(base), session, nil
}

// updateSessionAvatar 仅在仍是同一会话时写回头像地址并落盘。
func (a *App) updateSessionAvatar(session *account.Session, avatar string) {
	a.accountMu.Lock()
	if a.accountSession != session {
		a.accountMu.Unlock()
		return
	}
	a.accountRevision++
	session.User.Avatar = avatar
	a.accountMu.Unlock()
	a.saveAccountSession(session)
}

// UpdateNickName 修改自己的昵称，返回更新后的登录态。
func (a *App) UpdateNickName(nickName string) (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.UpdateNickName(ctx, session.Token, nickName); err != nil {
		a.reportError("update nickname", err)
		return AuthUser{}, err
	}
	a.accountMu.Lock()
	if a.accountSession != session {
		a.accountMu.Unlock()
		return AuthUser{}, staleProfileError()
	}
	a.accountRevision++
	session.User.NickName = strings.TrimSpace(nickName)
	a.accountMu.Unlock()
	a.saveAccountSession(session)
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// ChangePassword 修改自己的登录口令。
func (a *App) ChangePassword(oldPassword, newPassword string) error {
	client, session, err := a.accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.ChangePassword(ctx, session.Token, oldPassword, newPassword)
	if err == nil {
		a.logger.Printf("password changed for %s", session.User.UserName)
	}
	a.reportError("change password", err)
	return err
}

// UploadAvatar 弹系统文件选择框，把选中的图片上传为头像。
// 取消选择时原样返回当前登录态，不当作错误。
func (a *App) UploadAvatar() (AuthUser, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择头像图片",
		Filters: []runtime.FileFilter{{
			DisplayName: "图片 (*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp)",
			Pattern:     "*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp",
		}},
	})
	if err != nil {
		return AuthUser{}, err
	}
	if strings.TrimSpace(path) == "" {
		return a.CurrentUser(), nil
	}
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	avatar, err := client.UploadAvatar(ctx, session.Token, path)
	if err != nil {
		a.reportError("upload avatar", err)
		return AuthUser{}, err
	}
	a.updateSessionAvatar(session, absoluteAccountURL(a.config.PlatformBaseURL, avatar))
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// RemoveAvatar 清除自己的头像，前端回落到昵称首字。
func (a *App) RemoveAvatar() (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.RemoveAvatar(ctx, session.Token); err != nil {
		a.reportError("remove avatar", err)
		return AuthUser{}, err
	}
	a.updateSessionAvatar(session, "")
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// RefreshProfile 重新向控制面读取账号资料与功能权限（管理端改了配置后前端可主动刷新）。
func (a *App) RefreshProfile() (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.refreshAccountSession(ctx, client, session); err != nil {
		a.reportError("refresh profile", err)
		return AuthUser{}, err
	}
	return a.CurrentUser(), nil
}

// refreshOwnPermission 在角色变更后刷新自己的生效权限（管理员可能把角色挂到自己头上）。
func (a *App) refreshOwnPermission() {
	if _, err := a.RefreshProfile(); err != nil {
		a.logger.Printf("refresh own permissions after role change: %v", err)
	}
}

// MySpaces 取当前登录账号可见的空间：个人空间 +（被授权时的）共享空间。
//
// 与 Admin* 系列不同，这个不要求管理员——每个账号都要能看自己的容量。
func (a *App) MySpaces() ([]account.Space, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return nil, fmt.Errorf("请先登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	spaces, err := account.New(base).MySpaces(ctx, session.Token)
	a.reportError("read my spaces", err)
	return spaces, err
}
