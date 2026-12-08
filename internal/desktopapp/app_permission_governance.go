//go:build windows || darwin

package desktopapp

import (
	"context"
	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"fmt"
	"time"
)

// permissionGovernanceClient 固定本次调用身份，实时管理范围由 Core 与控制面独立裁决。
func (a *App) permissionGovernanceClient() (*desktop.Client, *account.Session, error) {
	client, session, err := a.taskClient()
	if err != nil {
		return nil, nil, err
	}
	if session == nil || session.Token == "" {
		return nil, nil, fmt.Errorf("请先登录")
	}
	return client, session, nil
}

// permissionGovernanceCall 防止退出/切账号后旧请求的管理数据落入新页面。
func permissionGovernanceCall[T any](a *App, call func(context.Context, *desktop.Client) (*T, error)) (*T, error) {
	client, session, err := a.permissionGovernanceClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := call(ctx, client)
	if !a.taskSessionCurrent(session) {
		return nil, staleProfileError()
	}
	return result, err
}
func (a *App) AdminPermissionBaseline() (*account.PermissionBaseline, error) {
	return permissionGovernanceCall(a, func(ctx context.Context, c *desktop.Client) (*account.PermissionBaseline, error) {
		return c.AdminPermissionBaseline(ctx)
	})
}
func (a *App) AdminSavePermissionBaseline(policy account.PermissionBaseline) (*account.PermissionBaseline, error) {
	return permissionGovernanceCall(a, func(ctx context.Context, c *desktop.Client) (*account.PermissionBaseline, error) {
		return c.AdminSavePermissionBaseline(ctx, policy)
	})
}
func (a *App) AdminPermissionAudit(query account.PermissionAuditQuery) (*account.PermissionAuditPage, error) {
	return permissionGovernanceCall(a, func(ctx context.Context, c *desktop.Client) (*account.PermissionAuditPage, error) {
		return c.AdminPermissionAudit(ctx, query)
	})
}
func (a *App) AdminPermissionAuditExport(query account.PermissionAuditQuery) (*account.PermissionAuditExport, error) {
	return permissionGovernanceCall(a, func(ctx context.Context, c *desktop.Client) (*account.PermissionAuditExport, error) {
		return c.AdminPermissionAuditExport(ctx, query)
	})
}
func (a *App) AdminPermissionHandoverSummary(userID string) (*account.PermissionHandoverSummary, error) {
	return permissionGovernanceCall(a, func(ctx context.Context, c *desktop.Client) (*account.PermissionHandoverSummary, error) {
		return c.AdminPermissionHandoverSummary(ctx, userID)
	})
}
