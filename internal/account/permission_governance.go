package account

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const permissionGovernanceBase = "/easyshare/permission/admin"
const permissionGovernanceMaxBytes = 1 << 20

// PermissionGovernanceError 不回显上游原始 msg、URL 或令牌。
type PermissionGovernanceError struct {
	Status  int
	Code    string
	Message string
}

func (e *PermissionGovernanceError) Error() string { return e.Message }
func (e *PermissionGovernanceError) Unwrap() error {
	if e.Status == 401 {
		return ErrUnauthorized
	}
	return nil
}
func governanceError(status int) error {
	switch status {
	case 400:
		return &PermissionGovernanceError{400, "permission_invalid_input", "权限治理请求参数无效"}
	case 401:
		return &PermissionGovernanceError{401, "permission_unauthorized", "登录状态已失效，请重新登录"}
	case 403:
		return &PermissionGovernanceError{403, "permission_forbidden", "当前账号无权访问该权限管理范围"}
	case 409:
		return &PermissionGovernanceError{409, "permission_conflict", "权限策略已更新，请刷新后重试"}
	default:
		return &PermissionGovernanceError{502, "permission_upstream_error", "权限服务请求失败，请刷新权限与策略后重试"}
	}
}

// governanceJSON 有界读取并禁止重定向，避免令牌被带往其他服务。
func (c *Client) governanceJSON(ctx context.Context, method, path, token string, input, output any) error {
	if token == "" {
		return governanceError(401)
	}
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return governanceError(400)
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return governanceError(502)
	}
	c.setAuth(request, token)
	request.Header.Set("Content-Type", "application/json")
	client := *c.http
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return governanceError(502)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, permissionGovernanceMaxBytes+1))
	if err != nil || len(raw) > permissionGovernanceMaxBytes {
		return governanceError(502)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return governanceError(response.StatusCode)
	}
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return governanceError(502)
	}
	if envelope.Code != 200 {
		return governanceError(envelope.Code)
	}
	if len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return governanceError(502)
	}
	// RuoYi 的 Long 序列化可为字符串；只规范化计数/版本，绝不将 ID 转成数字。
	normalized, err := normalizePermissionNumbers(envelope.Data)
	if err != nil {
		return governanceError(502)
	}
	if json.Unmarshal(normalized, output) != nil {
		return governanceError(502)
	}
	return nil
}
func normalizePermissionNumbers(raw []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	keys := map[string]bool{"revision": true, "baselineRevision": true, "assignedRoleCount": true, "personalActiveFiles": true, "personalRecycledFiles": true, "personalRegisteredBytes": true, "sharedUploadedFiles": true, "explicitSpaceGrants": true, "explicitFileGrants": true}
	var walk func(any) error
	walk = func(node any) error {
		switch v := node.(type) {
		case map[string]any:
			for key, item := range v {
				if key == "createTime" {
					text, ok := item.(string)
					if !ok {
						return governanceError(502)
					}
					// RuoYi 全局 LocalDateTime 序列化为带空格的本地时间，统一成 ISO 字面量但不转时区。
					text = strings.Replace(text, " ", "T", 1)
					if _, err := permissionLocalTime(text); err != nil {
						return governanceError(502)
					}
					v[key] = text
					continue
				}
				if keys[key] && item != nil {
					text := ""
					switch n := item.(type) {
					case string:
						text = n
					case json.Number:
						text = n.String()
					default:
						return governanceError(502)
					}
					number, err := strconv.ParseInt(text, 10, 64)
					if err != nil || number < 0 || number > 9007199254740991 {
						return governanceError(502)
					}
					v[key] = json.Number(text)
				} else if err := walk(item); err != nil {
					return err
				}
			}
		case []any:
			for _, item := range v {
				if err := walk(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
func (c *Client) AdminPermissionBaseline(ctx context.Context, token string) (*PermissionBaseline, error) {
	var result PermissionBaseline
	if err := c.governanceJSON(ctx, http.MethodGet, permissionGovernanceBase+"/baseline", token, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// PermissionGovernanceScope 与其他治理读取共用禁止重定向和错误脱敏的传输。
func (c *Client) PermissionGovernanceScope(ctx context.Context, token string) (*MyPermission, error) {
	var result MyPermission
	if err := c.governanceJSON(ctx, http.MethodGet, "/easyshare/permission/mine", token, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (c *Client) AdminSavePermissionBaseline(ctx context.Context, token string, policy PermissionBaseline) (*PermissionBaseline, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	var result PermissionBaseline
	if err := c.governanceJSON(ctx, http.MethodPut, permissionGovernanceBase+"/baseline", token, policy, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (c *Client) AdminPermissionAudit(ctx context.Context, token string, query PermissionAuditQuery) (*PermissionAuditPage, error) {
	values, err := query.Values()
	if err != nil {
		return nil, err
	}
	var result PermissionAuditPage
	if err = c.governanceJSON(ctx, http.MethodGet, permissionGovernanceBase+"/audit?"+values.Encode(), token, nil, &result); err != nil {
		return nil, err
	}
	limit, _ := strconv.Atoi(values.Get("limit"))
	if err = result.validate(limit, query.BeforeID); err != nil {
		return nil, err
	}
	return &result, nil
}

// AdminPermissionAuditExport 从同一已授权 JSON 页白名单重建 CSV，不转发不透明原始审计。
func (c *Client) AdminPermissionAuditExport(ctx context.Context, token string, query PermissionAuditQuery) (*PermissionAuditExport, error) {
	page, err := c.AdminPermissionAudit(ctx, token, query)
	if err != nil {
		return nil, err
	}
	var content bytes.Buffer
	content.WriteString("\uFEFF")
	writer := csv.NewWriter(&content)
	writer.UseCRLF = true
	_ = writer.Write([]string{"auditId", "actorId", "action", "targetId", "targetUserId", "createTime", "beforePermissions", "afterPermissions"})
	for _, row := range page.Items {
		text := func(value *string) string {
			if value == nil {
				return ""
			}
			return *value
		}
		flags := func(value *PermissionAuditFlags) string {
			if value == nil {
				return ""
			}
			data, _ := json.Marshal(value)
			return string(data)
		}
		_ = writer.Write([]string{row.AuditID, text(row.ActorID), row.Action, text(row.TargetID), text(row.TargetUserID), row.CreateTime, flags(row.BeforePermissions), flags(row.AfterPermissions)})
	}
	writer.Flush()
	if writer.Error() != nil {
		return nil, governanceError(502)
	}
	return &PermissionAuditExport{CSV: content.String(), NextBeforeID: page.NextBeforeID, HasMore: page.HasMore}, nil
}
func (c *Client) AdminPermissionHandoverSummary(ctx context.Context, token, userID string) (*PermissionHandoverSummary, error) {
	if !ValidPermissionID(userID) {
		return nil, governanceError(400)
	}
	var result PermissionHandoverSummary
	if err := c.governanceJSON(ctx, http.MethodGet, permissionGovernanceBase+"/handover/"+userID+"/summary", token, nil, &result); err != nil {
		return nil, err
	}
	if result.UserID != userID || result.Permission.Permissions.UserID != userID || result.AssetCoverage != "registered_metadata_only" || result.TransferSupported {
		return nil, governanceError(502)
	}
	return &result, nil
}
