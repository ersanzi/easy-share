package api

import (
	"context"
	"easyshare/internal/account"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// registerPermissionGovernanceRoutes 只需在 server.routes 建立 mux 后调用一次。
func (server *Server) registerPermissionGovernanceRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/permission/admin/baseline", server.auth(http.HandlerFunc(server.permissionBaseline)))
	mux.Handle("PUT /api/permission/admin/baseline", server.auth(http.HandlerFunc(server.permissionBaselineSave)))
	mux.Handle("GET /api/permission/admin/audit", server.auth(http.HandlerFunc(server.permissionAudit)))
	mux.Handle("GET /api/permission/admin/audit/export", server.auth(http.HandlerFunc(server.permissionAuditExport)))
	mux.Handle("GET /api/permission/admin/handover/{userId}/summary", server.auth(http.HandlerFunc(server.permissionHandoverSummary)))
}

// permissionGovernanceSession 使用本次 IPC 固定的 token，实时读取 scope；功能关闭不剥夺管理入口。
func (server *Server) permissionGovernanceSession(w http.ResponseWriter, r *http.Request) (*account.Client, string, bool) {
	token := r.Header.Get(taskAccountHeader)
	if strings.TrimSpace(token) == "" {
		writeJSON(w, 401, ErrorResponse{Code: "permission_unauthorized", Message: "请先登录"})
		return nil, "", false
	}
	base := strings.TrimSpace(server.config.PlatformBaseURL)
	if base == "" {
		writeJSON(w, 503, ErrorResponse{Code: "permission_unavailable", Message: "账号服务尚未配置"})
		return nil, "", false
	}
	client := account.New(base)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	permission, err := client.PermissionGovernanceScope(ctx, token)
	if err != nil || permission == nil || !account.ValidPermissionID(permission.UserID) || !account.HasAdminEntry(permission.AdminScope) {
		writeJSON(w, 403, ErrorResponse{Code: "permission_forbidden", Message: "无法确认当前账号的实时管理权限，请刷新或重新登录"})
		return nil, "", false
	}
	w.Header().Set("Cache-Control", "no-store")
	return client, token, true
}
func permissionGovernanceFailure(w http.ResponseWriter, err error) {
	var typed *account.PermissionGovernanceError
	if errors.As(err, &typed) {
		writeJSON(w, typed.Status, ErrorResponse{Code: typed.Code, Message: typed.Message})
		return
	}
	writeJSON(w, 502, ErrorResponse{Code: "permission_upstream_error", Message: "权限服务请求失败，请刷新后重试"})
}
func permissionGovernanceQuery(r *http.Request) (account.PermissionAuditQuery, error) {
	var q account.PermissionAuditQuery
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return q, &account.PermissionGovernanceError{Status: 400, Code: "permission_invalid_input", Message: "权限治理筛选条件编码非法"}
	}
	allowed := map[string]bool{"limit": true, "beforeId": true, "targetUserId": true, "actorId": true, "action": true, "fromTime": true, "toTime": true}
	for key, items := range values {
		if !allowed[key] || len(items) != 1 {
			return q, &account.PermissionGovernanceError{Status: 400, Code: "permission_invalid_input", Message: "权限治理筛选条件非法"}
		}
	}
	if value := values.Get("limit"); value != "" {
		q.Limit, err = strconv.Atoi(value)
		if err != nil {
			return q, &account.PermissionGovernanceError{Status: 400, Code: "permission_invalid_input", Message: "分页数量非法"}
		}
	}
	q.BeforeID = values.Get("beforeId")
	q.TargetUserID = values.Get("targetUserId")
	q.ActorID = values.Get("actorId")
	q.Action = values.Get("action")
	q.FromTime = values.Get("fromTime")
	q.ToTime = values.Get("toTime")
	_, err = q.Values()
	return q, err
}
func (server *Server) permissionBaseline(w http.ResponseWriter, r *http.Request) {
	client, token, ok := server.permissionGovernanceSession(w, r)
	if !ok {
		return
	}
	result, err := client.AdminPermissionBaseline(r.Context(), token)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) permissionBaselineSave(w http.ResponseWriter, r *http.Request) {
	client, token, ok := server.permissionGovernanceSession(w, r)
	if !ok {
		return
	}
	var policy account.PermissionBaseline
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if decoder.Decode(&policy) != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(w, 400, ErrorResponse{Code: "permission_invalid_input", Message: "初始权限策略不完整或格式非法"})
		return
	}
	result, err := client.AdminSavePermissionBaseline(r.Context(), token, policy)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) permissionAudit(w http.ResponseWriter, r *http.Request) {
	client, token, ok := server.permissionGovernanceSession(w, r)
	if !ok {
		return
	}
	query, err := permissionGovernanceQuery(r)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	result, err := client.AdminPermissionAudit(r.Context(), token, query)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) permissionAuditExport(w http.ResponseWriter, r *http.Request) {
	client, token, ok := server.permissionGovernanceSession(w, r)
	if !ok {
		return
	}
	query, err := permissionGovernanceQuery(r)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	result, err := client.AdminPermissionAuditExport(r.Context(), token, query)
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) permissionHandoverSummary(w http.ResponseWriter, r *http.Request) {
	client, token, ok := server.permissionGovernanceSession(w, r)
	if !ok {
		return
	}
	result, err := client.AdminPermissionHandoverSummary(r.Context(), token, r.PathValue("userId"))
	if err != nil {
		permissionGovernanceFailure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
