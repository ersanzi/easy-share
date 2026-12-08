//go:build windows || darwin

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/knowledge"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// knowledgeContext 同时支持桌面生命周期和不创建窗口的集成验收。
func (a *App) knowledgeContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// knowledgeStatusRaw 只读取 Core 状态，供持有会话锁的对账与注销使用。
func (a *App) knowledgeStatusRaw() (knowledge.StatusView, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.StatusView{}, err
	}
	return client.KnowledgeStatus(a.knowledgeContext())
}

func (a *App) emitKnowledgeEvent(name string, data ...any) {
	if a.ctx != nil && a.ctx.Value("events") != nil {
		runtime.EventsEmit(a.ctx, name, data...)
	}
}

// KnowledgeConnect 重新验证当前账号并衔接公司知识服务，不收取另一套账号口令。
func (a *App) KnowledgeConnect() (knowledge.StatusView, error) {
	a.knowledgeSyncMu.Lock()
	defer a.knowledgeSyncMu.Unlock()
	a.accountMu.RLock()
	session := a.accountSession
	allowed := a.features.Knowledge || a.features.Meeting
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" || session.Expired(time.Now()) {
		return knowledge.StatusView{}, account.ErrUnauthorized
	}
	if !allowed {
		return knowledge.StatusView{}, fmt.Errorf("当前账号没有知识或会议使用权限")
	}
	result, err := a.registerKnowledgeSSO(a.reconcileKnowledgeSession())
	if err != nil {
		return knowledge.StatusView{}, fmt.Errorf("连接公司知识库失败：%w", err)
	}
	return result, nil
}

func (a *App) knowledgeAccountCurrent(session *account.Session) bool {
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	return a.accountSession == session
}

// knowledgeTargetChanged 让状态读取和会话对账采用同一服务归属规则。
// 已登记地址始终权威；未登记时保留本地联调和显式远端服务选择。
func knowledgeTargetChanged(status knowledge.StatusView, endpoints ServiceEndpoints) bool {
	if status.ServerURL == "" || endpoints.KnowledgeURL == "" || account.SameServerURL(status.ServerURL, endpoints.KnowledgeURL) {
		return false
	}
	if endpoints.KnowledgeURLAuthoritative {
		return true
	}
	return !account.IsLoopbackURL(endpoints.PlatformBaseURL) && account.IsLoopbackURL(status.ServerURL)
}

// knowledgeRequest 只在知识认证明确失效时恢复一次；权限拒绝、业务错误和未知提交结果不重试。
func knowledgeRequest[T any](a *App, request func(*desktop.Client) (T, error)) (T, error) {
	var empty T
	client, err := a.coreClient()
	if err != nil {
		return empty, err
	}
	a.accountMu.RLock()
	session := a.accountSession
	unified := session != nil && (a.features.Knowledge || a.features.Meeting)
	a.accountMu.RUnlock()
	if unified {
		if _, err := a.KnowledgeStatus(); err != nil {
			return empty, err
		}
	}
	if !a.knowledgeAccountCurrent(session) {
		return empty, staleProfileError()
	}
	result, err := request(client)
	if !a.knowledgeAccountCurrent(session) {
		return empty, staleProfileError()
	}
	if err == nil {
		return result, nil
	}
	var remote *desktop.HTTPError
	if !unified || !errors.As(err, &remote) || remote.Status != http.StatusUnauthorized ||
		(remote.Code != "knowledge_auth_expired" && remote.Code != "knowledge_not_logged_in") {
		return empty, err
	}
	if _, err := a.KnowledgeConnect(); err != nil {
		return empty, err
	}
	if !a.knowledgeAccountCurrent(session) {
		return empty, staleProfileError()
	}
	result, err = request(client)
	if !a.knowledgeAccountCurrent(session) {
		return empty, staleProfileError()
	}
	if err != nil {
		return empty, err
	}
	return result, nil
}
