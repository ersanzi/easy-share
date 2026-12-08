//go:build windows || darwin

package desktopapp

import (
	"context"
	"time"

	"easyshare/internal/account"
)

// AdminQueryUsers 从管理目录按姓名或账号查询，成员标识始终保留为字符串。
func (a *App) AdminQueryUsers(query account.UserQuery) (*account.UserPage, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	page, err := client.QueryUsers(ctx, token, query)
	a.reportError("admin query users", err)
	return page, err
}

// AdminSetUserDepartment 调整成员部门，服务端写入审计并在后续请求重算协同空间权限。
func (a *App) AdminSetUserDepartment(userID, deptID string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.SetUserDepartment(ctx, token, userID, deptID)
	a.reportError("admin set user department", err)
	return err
}
