//go:build windows || darwin

package desktopapp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/knowledge"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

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
	status, err := a.knowledgeStatusRaw()
	if err != nil || !status.LoggedIn || status.ServerURL == "" {
		return target
	}
	if !knowledgeTargetChanged(status, endpoints) {
		return status.ServerURL
	}
	if err := a.KnowledgeLogout(); err != nil {
		// 旧会话清不掉不阻断后续注册：注册成功会整体覆盖它。
		a.logger.Printf("reconcile knowledge session: %v", err)
		return target
	}
	a.logger.Printf("knowledge session target changed: %s -> %s (旧令牌已失效)", status.ServerURL, target)
	a.emitKnowledgeEvent("knowledge:target-changed", map[string]string{"previous": status.ServerURL, "target": target})
	return target
}

// syncKnowledgeAccess 账号登录/恢复后把知识会话切到统一登录（SSO）：先按控制面拓扑
// 对账地址，再用控制面令牌向知识服务换会话。成功后同一地址上的手动会话被 SSO 接管，
// 员工不再二次输入知识账号口令，功能权限矩阵也才在知识服务端真正生效
// （令牌解析不出控制面身份时按本地账号处理，不受矩阵管辖）。
func (a *App) syncKnowledgeAccess() {
	if _, err := a.KnowledgeConnect(); err != nil && a.logger != nil {
		a.logger.Printf("knowledge automatic connection: %v", err)
	}
}

// registerKnowledgeSSO 用当前账号令牌登记知识会话。知识服务没接统一登录（旧部署、
// 未配置控制面）时探测失败，保持未登录；不能继续借用上一账号的知识会话。
func (a *App) registerKnowledgeSSO(serverURL string) (knowledge.StatusView, error) {
	serverURL = strings.TrimSpace(serverURL)
	if serverURL == "" {
		return knowledge.StatusView{}, fmt.Errorf("公司尚未配置知识服务，请联系管理员")
	}
	a.accountMu.RLock()
	session := a.accountSession
	token := ""
	if session != nil {
		token = session.Token
	}
	a.accountMu.RUnlock()
	if session == nil || token == "" {
		return knowledge.StatusView{}, account.ErrUnauthorized
	}
	client, err := a.coreClient()
	if err != nil {
		return knowledge.StatusView{}, err
	}
	ctx, cancel := context.WithTimeout(a.knowledgeContext(), 20*time.Second)
	defer cancel()
	status, err := client.KnowledgeRegisterSSO(ctx, serverURL, token)
	if err != nil {
		return knowledge.StatusView{}, err
	}
	if !a.knowledgeAccountCurrent(session) {
		if err := client.KnowledgeLogout(ctx); err != nil && a.logger != nil {
			a.logger.Printf("revoke stale knowledge sso: %v", err)
		}
		return knowledge.StatusView{}, staleProfileError()
	}
	if a.logger != nil {
		a.logger.Printf("knowledge sso ready: user=%s server=%s", status.Username, status.ServerURL)
	}
	a.emitKnowledgeEvent("knowledge:session-changed")
	return status, nil
}

// clearKnowledgeSSO 只清统一登录得来的知识会话；用户手动登录的知识账号保持不动。
func (a *App) clearKnowledgeSSO() {
	a.knowledgeSyncMu.Lock()
	defer a.knowledgeSyncMu.Unlock()
	a.clearKnowledgeSSOLocked()
}

// 调用方持有 knowledgeSyncMu，使身份提交与跨进程注销处于同一顺序。
func (a *App) clearKnowledgeSSOLocked() {
	status, err := a.knowledgeStatusRaw()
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

// AdminAiConfigGet 管理页读取 AI 能力配置（超管；密钥掩码回显）。权限裁决在控制面。
func (a *App) AdminAiConfigGet() (*account.AiConfig, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.Lock()
	session := a.accountSession
	a.accountMu.Unlock()
	if session == nil {
		return nil, fmt.Errorf("请先登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	vo, err := account.New(base).AiConfig(ctx, session.Token)
	if err != nil {
		a.reportError("get ai config", err)
		return nil, err
	}
	return vo, nil
}

// AdminAiConfigSave 保存 AI 能力配置；控制面负责校验并推送知识服务热生效，
// 推送结果在返回的 Pushed/PushError 里（配置已入控制面，不受推送失败影响）。
// llmApiKey 传空串表示保持已有密钥不变。
func (a *App) AdminAiConfigSave(body account.AiConfigSave) (*account.AiConfig, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.Lock()
	session := a.accountSession
	a.accountMu.Unlock()
	if session == nil {
		return nil, fmt.Errorf("请先登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	vo, err := account.New(base).SetAiConfig(ctx, session.Token, body)
	if err != nil {
		a.reportError("save ai config", err)
		return nil, err
	}
	return vo, nil
}

// AdminKnowledgeStats 管理员汇总页：知识服务聚合统计（查询/盲区/生成质量/文档规模）。
func (a *App) AdminKnowledgeStats(days int) (knowledge.KnowledgeStats, error) {
	core, err := a.coreClient()
	if err != nil {
		return knowledge.KnowledgeStats{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stats, err := core.KnowledgeStats(ctx, days)
	a.reportError("admin knowledge stats", err)
	return stats, err
}

// KnowledgeProcessDriveFile 显式提交当前网盘版本入库，不向前端暴露原件地址。
func (a *App) KnowledgeProcessDriveFile(fileID, versionID string) (knowledge.ProcessingJob, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.ProcessingJob{}, err
	}
	return client.KnowledgeProcessDriveFile(a.ctx, fileID, versionID)
}

// KnowledgeStatus 获取知识登录态（是否配置/登录、服务器地址、用户名）。
func (a *App) KnowledgeStatus() (knowledge.StatusView, error) {
	status, err := a.knowledgeStatusRaw()
	if err != nil {
		return status, err
	}
	a.accountMu.RLock()
	session := a.accountSession
	unified := session != nil && (a.features.Knowledge || a.features.Meeting)
	userName := ""
	if session != nil {
		userName = session.User.UserName
	}
	a.accountMu.RUnlock()
	if unified && (!status.LoggedIn || status.Mode != knowledge.ModeSSO || status.Username != userName) {
		return a.KnowledgeConnect()
	}
	// 已登录不代表仍属于当前公司知识服务；控制面迁移地址后同样自动重新登记。
	if unified && knowledgeTargetChanged(status, a.ServiceEndpoints()) {
		return a.KnowledgeConnect()
	}
	return status, nil
}

// KnowledgeLogin 登录知识服务；服务器地址形如 http://192.168.1.10:8000。
func (a *App) KnowledgeLogin(serverURL, username, password string) (knowledge.StatusView, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.StatusView{}, err
	}
	result, err := client.KnowledgeLogin(a.ctx, strings.TrimSpace(serverURL), username, password)
	a.reportError("knowledge login", err)
	return result, err
}

// KnowledgeLogout 退出知识服务登录。
func (a *App) KnowledgeLogout() error {
	client, err := a.coreClient()
	if err == nil {
		err = client.KnowledgeLogout(a.ctx)
	}
	a.reportError("knowledge logout", err)
	return err
}

// KnowledgeHealth 探测知识服务健康度（文档规模/LLM 状态）。
func (a *App) KnowledgeHealth() (knowledge.Health, error) {
	return knowledgeRequest(a, func(client *desktop.Client) (knowledge.Health, error) {
		return client.KnowledgeHealth(a.knowledgeContext())
	})
}

// KnowledgeAsk 向知识服务提问；多跳检索链路可能较慢，属预期行为。
func (a *App) KnowledgeAsk(question string) (knowledge.Answer, error) {
	return knowledgeRequest(a, func(client *desktop.Client) (knowledge.Answer, error) {
		return client.KnowledgeAsk(a.knowledgeContext(), question)
	})
}

// KnowledgeDocuments 拉知识库文档清单（最近更新排序）。
func (a *App) KnowledgeDocuments(limit int) (knowledge.DocumentList, error) {
	return knowledgeRequest(a, func(client *desktop.Client) (knowledge.DocumentList, error) {
		return client.KnowledgeDocuments(a.knowledgeContext(), limit)
	})
}

// KnowledgeDocument 读取知识文档阅读页数据（结构化正文 + 元数据）。
func (a *App) KnowledgeDocument(fileID, versionID string) (knowledge.DocumentView, error) {
	return knowledgeRequest(a, func(client *desktop.Client) (knowledge.DocumentView, error) {
		return client.KnowledgeDocument(a.knowledgeContext(), fileID, versionID)
	})
}

// KnowledgeDownload 下载知识文档原件到用户选择的位置；返回保存路径（取消时为空）。
func (a *App) KnowledgeDownload(fileID, versionID, filename string) (string, error) {
	client, err := a.coreClient()
	if err != nil {
		return "", err
	}

	// 先让用户选保存位置，取消时不发起下载；避免保存框停留期间占着远端流
	defaultName := filepath.Base(strings.TrimSpace(filename))
	if defaultName == "." || defaultName == "" {
		defaultName = "文档"
	}
	target, dialogErr := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "保存文档原件",
		DefaultFilename: defaultName,
	})
	if dialogErr != nil {
		a.reportError("knowledge download dialog", dialogErr)
		return "", dialogErr
	}
	if target == "" {
		return "", nil
	}

	response, err := client.KnowledgeDocumentSource(a.ctx, fileID, versionID)
	if err != nil {
		a.reportError("knowledge download", err)
		return "", err
	}
	defer response.Body.Close()

	file, err := os.Create(target)
	if err != nil {
		a.reportError("knowledge download create", err)
		return "", err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		_ = file.Close()
		_ = os.Remove(target)
		a.reportError("knowledge download write", err)
		return "", err
	}
	if err := file.Close(); err != nil {
		a.reportError("knowledge download close", err)
		return "", err
	}
	return target, nil
}
