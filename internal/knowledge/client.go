// Package knowledge 提供知识服务（FastAPI）的 HTTP 客户端、会话存储与网关运行态。
// Core 是桌面端/后续扩展访问知识库的唯一通道；令牌只在 Core 进程与 knowledge.json 中流转，不透给前端。
package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 会话来源：password=知识服务本地账号；sso=控制面令牌（桌面端登录后下发）。
// SSO 会话不要求用户再输一次知识账号口令，功能权限由知识服务按控制面矩阵强制。
const (
	ModePassword = "password"
	ModeSSO      = "sso"
)

// Session 一次登录会话。ServerURL 为空表示未配置，Token 为空表示未登录。
type Session struct {
	// generation 仅标记本进程会话世代，不落盘或暴露给前端。
	generation uint64
	ServerURL  string `json:"serverUrl"`
	Token      string `json:"token"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	ExpiresAt  string `json:"expiresAt"`
	Mode       string `json:"mode,omitempty"`
}

// StatusView 面向前端的登录态视图，永不包含令牌。
type StatusView struct {
	Configured bool   `json:"configured"`
	LoggedIn   bool   `json:"loggedIn"`
	ServerURL  string `json:"serverUrl"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	Mode       string `json:"mode"`
}

// User 远端身份（登录响应中的用户部分）。
type User struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

// QueryRequest 问答请求；top_k 沿用服务端默认值。
type QueryRequest struct {
	Question string `json:"question"`
}

// SourceRef 生成答案的文档级引用。
type SourceRef struct {
	DocID      *string  `json:"doc_id"`
	Score      *float64 `json:"score"`
	IngestedAt *string  `json:"ingested_at"`
}

// Context 检索片段，引用溯源所需的字段子集。
type Context struct {
	DocID      *string  `json:"doc_id"`
	FileID     *string  `json:"file_id"`
	VersionID  *string  `json:"version_id"`
	Filename   *string  `json:"filename"`
	Score      *float64 `json:"score"`
	IngestedAt *string  `json:"ingested_at"`
	Text       string   `json:"text"`
	BlockIDs   []string `json:"block_ids"`
}

// Answer /query 响应：答案 + 引用 + 检索片段。
type Answer struct {
	Answer   string      `json:"answer"`
	Sources  []SourceRef `json:"sources"`
	Contexts []Context   `json:"contexts"`
}

// DocumentSourceLocation 块在原件中的位置，用于阅读页定位与引用高亮。
type DocumentSourceLocation struct {
	Page      *int    `json:"page,omitempty"`
	Sheet     *string `json:"sheet,omitempty"`
	Slide     *int    `json:"slide,omitempty"`
	Paragraph *int    `json:"paragraph,omitempty"`
	Table     *int    `json:"table,omitempty"`
	Row       *int    `json:"row,omitempty"`
}

// DocumentBlock 结构化正文块；Rows 仅表格块有值。
type DocumentBlock struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Text     string                 `json:"text,omitempty"`
	Level    *int                   `json:"level,omitempty"`
	Rows     [][]string             `json:"rows,omitempty"`
	Source   DocumentSourceLocation `json:"source"`
	Metadata map[string]any         `json:"metadata,omitempty"`
}

// Document 知识服务保存的 document.json（阅读页正文）。
type Document struct {
	SchemaVersion   int             `json:"schema_version"`
	FileID          string          `json:"file_id"`
	VersionID       string          `json:"version_id"`
	ObjectKey       string          `json:"object_key"`
	Filename        string          `json:"filename"`
	MediaType       string          `json:"media_type"`
	Metadata        map[string]any  `json:"metadata"`
	Warnings        []string        `json:"warnings"`
	Blocks          []DocumentBlock `json:"blocks"`
	SourceSHA256    string          `json:"source_sha256"`
	PipelineVersion string          `json:"pipeline_version"`
}

// DocumentManifest 阅读页需要的文档级元数据子集。
type DocumentManifest struct {
	CanDownload bool    `json:"can_download"`
	FileID      string  `json:"file_id"`
	VersionID   string  `json:"version_id"`
	Filename    string  `json:"filename"`
	ObjectKey   string  `json:"object_key"`
	MediaType   string  `json:"media_type"`
	Owner       *string `json:"owner"`
	// 知识服务 manifest 存的是 CSV（与 es_file 同表示），不是 JSON 数组
	VisibleDepts string   `json:"visible_depts"`
	SourceBytes  int64    `json:"source_bytes"`
	Blocks       int      `json:"blocks"`
	Characters   int      `json:"characters"`
	Chunks       int      `json:"chunks"`
	Warnings     []string `json:"warnings"`
	ProcessedAt  string   `json:"processed_at"`
}

// DocumentView 阅读页一次取齐：元数据 + 结构化正文。
type DocumentView struct {
	Manifest DocumentManifest `json:"manifest"`
	Document Document         `json:"document"`
}

// DocumentSummary 知识库清单一行：最新任务状态 + 最近一次成功版本。
type DocumentSummary struct {
	CanDownload   bool    `json:"can_download"`
	JobID         string  `json:"job_id"`
	FileID        string  `json:"file_id"`
	VersionID     string  `json:"version_id"`
	Filename      string  `json:"filename"`
	Status        string  `json:"status"`
	Stage         string  `json:"stage"`
	Progress      int     `json:"progress"`
	ErrorCode     *string `json:"error_code"`
	ErrorMessage  *string `json:"error_message"`
	Owner         *string `json:"owner"`
	UpdatedAt     string  `json:"updated_at"`
	Ready         bool    `json:"ready"`
	ReadVersionID *string `json:"read_version_id"`
	Chunks        int     `json:"chunks"`
	Characters    int     `json:"characters"`
	ProcessedAt   *string `json:"processed_at"`
	SourceBytes   int64   `json:"source_bytes"`
}

// DocumentList 清单响应。
type DocumentList struct {
	Documents []DocumentSummary `json:"documents"`
}

// GenerationQuality 生成质量聚合（命名类型：Wails 绑定生成器不支持匿名嵌套结构）。
type GenerationQuality struct {
	Total               int      `json:"total"`
	AvgFaithfulness     *float64 `json:"avg_faithfulness"`
	AvgUnsupportedRatio *float64 `json:"avg_unsupported_ratio"`
}

// CitedDoc 高频引用文档（fileId + 被引次数）。
type CitedDoc struct {
	FileID string `json:"file_id"`
	Count  int    `json:"count"`
}

// KnowledgeStats 管理员汇总页的聚合统计快照。
type KnowledgeStats struct {
	Days           int               `json:"days"`
	TotalQueries   int               `json:"total_queries"`
	RecentQueries  int               `json:"recent_queries"`
	BlindSpotCount int               `json:"blind_spot_count"`
	Generation     GenerationQuality `json:"generation"`
	MostCitedDocs  []CitedDoc        `json:"most_cited_docs"`
	Documents      int               `json:"documents"`
	LLM            string            `json:"llm"`
}

// Stats 拉聚合统计（days 为观察窗口天数，1-90）。
func (client *Client) Stats(ctx context.Context, token string, days int) (KnowledgeStats, error) {
	var stats KnowledgeStats
	err := client.call(ctx, http.MethodGet, fmt.Sprintf("/stats?days=%d", days), token, nil, &stats)
	return stats, err
}

// Health 远端 /health 中面板关心的子集。
type Health struct {
	Records   int    `json:"records"`
	Documents int    `json:"documents"`
	LLM       string `json:"llm"`
	WatchDirs int    `json:"watch_dirs"`
}

// RemoteError 携带远端 HTTP 状态码，供网关区分"凭据无效"与"服务故障"。
type RemoteError struct {
	Status int
	Detail string
}

func (e *RemoteError) Error() string { return e.Detail }

// Client 知识服务 HTTP 客户端。问答可能经多跳 LLM 链路，不设客户端级超时，由调用方上下文控制。
type Client struct {
	baseURL string
	http    *http.Client
}

// NormalizeServerURL 规范化服务器地址：去空白、缺省补 http://、去尾部斜杠。
func NormalizeServerURL(serverURL string) string {
	value := strings.TrimSpace(serverURL)
	if value == "" {
		return ""
	}
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	return strings.TrimRight(value, "/")
}

// ValidServerURL 校验地址是否为可用的 http/https URL。
func ValidServerURL(serverURL string) bool {
	parsed, err := url.Parse(NormalizeServerURL(serverURL))
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

// NewClient 按规范化后的服务器地址创建客户端。
func NewClient(serverURL string) *Client {
	return &Client{baseURL: NormalizeServerURL(serverURL), http: &http.Client{}}
}

// doAuthRequest 构造带 Bearer 令牌与可选 Content-Type 的请求并执行；
// 状态码 ≥300 时统一解码为 *RemoteError 并关闭响应体，2xx 返回由调用方关闭 Body 的响应。
func (client *Client) doAuthRequest(ctx context.Context, method, path, token, contentType string, body io.Reader) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, client.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := client.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("connect knowledge server: %w", err)
	}
	if response.StatusCode >= 300 {
		defer response.Body.Close()
		return nil, &RemoteError{Status: response.StatusCode, Detail: remoteDetail(response.Body)}
	}
	return response, nil
}

// doAuthJSON 执行带鉴权请求并在 output 非 nil 时解码 JSON 响应。
func (client *Client) doAuthJSON(ctx context.Context, method, path, token, contentType string, body io.Reader, output any) error {
	response, err := client.doAuthRequest(ctx, method, path, token, contentType, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if output != nil {
		if err := json.NewDecoder(response.Body).Decode(output); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (client *Client) call(ctx context.Context, method, path, token string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		if body, err = json.Marshal(input); err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
	}
	return client.doAuthJSON(ctx, method, path, token, "application/json", bytes.NewReader(body), output)
}

// postForm 发 x-www-form-urlencoded（FastAPI 的 Form 字段口径），返回解码后的 JSON。
func (client *Client) postForm(ctx context.Context, path, token string, form url.Values, out any) error {
	return client.doAuthJSON(ctx, http.MethodPost, path, token, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), out)
}

// postRaw 发原始字节体（实时推流的 PCM 分片），返回解码后的 JSON。
func (client *Client) postRaw(ctx context.Context, path, token string, body []byte, out any) error {
	return client.doAuthJSON(ctx, http.MethodPost, path, token, "application/octet-stream", bytes.NewReader(body), out)
}

// remoteDetail 提取 FastAPI 错误响应的 detail 字段，失败时回退到状态文本。
func remoteDetail(body io.Reader) string {
	var payload struct {
		Detail any `json:"detail"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err == nil {
		switch detail := payload.Detail.(type) {
		case string:
			if detail != "" {
				return detail
			}
		default:
			// 422 校验错误时 detail 是数组，序列化为可读文本
			if encoded, err := json.Marshal(payload.Detail); err == nil && string(encoded) != "null" {
				return string(encoded)
			}
		}
	}
	return "knowledge server error"
}

// Login 用账号密码换取会话令牌。
func (client *Client) Login(ctx context.Context, username, password string) (Session, error) {
	var response struct {
		Token     string `json:"token"`
		Username  string `json:"username"`
		Role      string `json:"role"`
		ExpiresAt string `json:"expires_at"`
	}
	err := client.call(ctx, http.MethodPost, "/auth/login", "", struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{Username: username, Password: password}, &response)
	if err != nil {
		return Session{}, err
	}
	return Session{
		ServerURL: client.baseURL,
		Token:     response.Token,
		Username:  response.Username,
		Role:      response.Role,
		ExpiresAt: response.ExpiresAt,
		Mode:      ModePassword,
	}, nil
}

// Me 用给定令牌读取远端身份。SSO 场景下令牌是控制面令牌：
// 返回 200 说明知识服务已经接入统一登录，可以免二次输入知识账号口令。
func (client *Client) Me(ctx context.Context, token string) (User, error) {
	var user User
	err := client.call(ctx, http.MethodGet, "/auth/me", token, nil, &user)
	return user, err
}

// Query 携带令牌发起检索问答。
func (client *Client) Query(ctx context.Context, token, question string) (Answer, error) {
	var answer Answer
	err := client.call(ctx, http.MethodPost, "/query", token, QueryRequest{Question: question}, &answer)
	return answer, err
}

// Documents 拉知识库文档清单（按最近更新排序，最多 limit 份）。
func (client *Client) Documents(ctx context.Context, token string, limit int) (DocumentList, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	var result DocumentList
	err := client.call(ctx, http.MethodGet, fmt.Sprintf("/documents?limit=%d", limit), token, nil, &result)
	return result, err
}

// ProcessingJob 网盘文件入库任务；只返回任务展示字段，不向前端透出令牌或签名源地址。
type ProcessingJob struct {
	ID        string `json:"id"`
	FileID    string `json:"file_id"`
	VersionID string `json:"version_id"`
	Filename  string `json:"filename"`
	Status    string `json:"status"`
	Stage     string `json:"stage"`
	Progress  int    `json:"progress"`
}

// ProcessDriveFile 按稳定文件身份与预期版本请求入库，来源和权限均由服务端核验。
func (client *Client) ProcessDriveFile(ctx context.Context, token, fileID, versionID string) (ProcessingJob, error) {
	var result ProcessingJob
	err := client.call(ctx, http.MethodPost, "/documents/process-drive", token, map[string]string{
		"file_id": fileID, "version_id": versionID,
	}, &result)
	return result, err
}

// DocumentView 读取已入库文档的阅读页数据（元数据 + 结构化正文）。
func (client *Client) DocumentView(ctx context.Context, token, fileID, versionID string) (DocumentView, error) {
	var result DocumentView
	path := fmt.Sprintf("/documents/%s/versions/%s/view", url.PathEscape(fileID), url.PathEscape(versionID))
	err := client.call(ctx, http.MethodGet, path, token, nil, &result)
	return result, err
}

// OpenDocumentSource 打开原件下载流；调用方负责关闭 Body。
func (client *Client) OpenDocumentSource(ctx context.Context, token, fileID, versionID string) (*http.Response, error) {
	path := fmt.Sprintf("/documents/%s/versions/%s/source", url.PathEscape(fileID), url.PathEscape(versionID))
	return client.doAuthRequest(ctx, http.MethodGet, path, token, "", nil)
}

// Search 仅检索不生成（全局快搜面板用）：mode=search 时远端跳过 LLM，响应即时。
func (client *Client) Search(ctx context.Context, token, question string) (Answer, error) {
	var answer Answer
	err := client.call(ctx, http.MethodPost, "/query", token, map[string]string{
		"question": question, "mode": "search",
	}, &answer)
	return answer, err
}

// HealthWithTimeout 探测远端健康状态；超时由调用方给定（短探测，不等 LLM）。
func (client *Client) HealthWithTimeout(parent context.Context, timeout time.Duration) (Health, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	var health Health
	err := client.call(ctx, http.MethodGet, "/health", "", nil, &health)
	return health, err
}
