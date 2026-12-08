//go:build windows || darwin

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easyshare/internal/account"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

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
