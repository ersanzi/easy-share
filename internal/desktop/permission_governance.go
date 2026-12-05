package desktop

import (
	"context"
	"easyshare/internal/account"
	"fmt"
	"net/http"
)

// 治理请求必须通过 WithAccountToken 固定当前会话，Core 独立实时验权。
func (client *Client) AdminPermissionBaseline(ctx context.Context) (*account.PermissionBaseline, error) {
	var result account.PermissionBaseline
	if err := client.request(ctx, http.MethodGet, "/api/permission/admin/baseline", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (client *Client) AdminSavePermissionBaseline(ctx context.Context, policy account.PermissionBaseline) (*account.PermissionBaseline, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	var result account.PermissionBaseline
	if err := client.request(ctx, http.MethodPut, "/api/permission/admin/baseline", policy, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (client *Client) AdminPermissionAudit(ctx context.Context, query account.PermissionAuditQuery) (*account.PermissionAuditPage, error) {
	values, err := query.Values()
	if err != nil {
		return nil, err
	}
	var result account.PermissionAuditPage
	if err := client.request(ctx, http.MethodGet, "/api/permission/admin/audit?"+values.Encode(), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (client *Client) AdminPermissionAuditExport(ctx context.Context, query account.PermissionAuditQuery) (*account.PermissionAuditExport, error) {
	values, err := query.Values()
	if err != nil {
		return nil, err
	}
	var result account.PermissionAuditExport
	if err := client.request(ctx, http.MethodGet, "/api/permission/admin/audit/export?"+values.Encode(), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (client *Client) AdminPermissionHandoverSummary(ctx context.Context, userID string) (*account.PermissionHandoverSummary, error) {
	if !account.ValidPermissionID(userID) {
		return nil, fmt.Errorf("账号标识非法")
	}
	var result account.PermissionHandoverSummary
	if err := client.request(ctx, http.MethodGet, "/api/permission/admin/handover/"+userID+"/summary", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
