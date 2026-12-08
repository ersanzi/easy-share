//go:build windows || darwin

package desktopapp

import (
	"context"
	"time"

	"easyshare/internal/account"
)

// AdminCreateCollaborationSpace 开通公司部门或项目团队空间，不在前端签发凭据。
func (a *App) AdminCreateCollaborationSpace(body account.CollaborationCreate) (*account.Space, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := client.CreateCollaboration(ctx, token, body)
	a.reportError("create collaboration space", err)
	return result, err
}

// CollaborationMembers 项目负责人可直接在文件工作区管理自己的成员。
func (a *App) CollaborationMembers(spaceID string) ([]account.CollaborationMember, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.CollaborationMembers(ctx, session.Token, spaceID)
}

// CollaborationCandidates 使用当前账号在指定空间的管理资格搜索邀请对象。
func (a *App) CollaborationCandidates(spaceID, keyword string) ([]account.SharedMember, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.CollaborationCandidates(ctx, session.Token, spaceID, keyword)
}

// CollaborationGrantMember 显式邀请与撤销均走服务端实时授权事务。
func (a *App) CollaborationGrantMember(spaceID, memberType, memberID, permission string) error {
	client, session, err := a.accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.GrantCollaboration(ctx, session.Token, spaceID, memberType, memberID, permission)
}

// CollaborationUpdateSpace 更新名称/用途；只有超管能提交容量与状态。
func (a *App) CollaborationUpdateSpace(spaceID string, body account.CollaborationUpdate) error {
	client, session, err := a.accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.UpdateCollaboration(ctx, session.Token, spaceID, body)
}
