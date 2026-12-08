package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/drive"
)

// RefreshAccountPermissions 主动重读控制面权限；失败仍关闭入口，旧请求不覆盖后来登录的账号。
func (a *App) RefreshAccountPermissions() (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return a.CurrentUser(), err
	}
	request, valid := a.beginAccountProfileRequest(session)
	if !valid {
		return a.CurrentUser(), fmt.Errorf("登录账号已变化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	flags, scope, avatar, readErr := a.readAccountProfile(ctx, client, session)
	a.accountMu.Lock()
	if a.accountSession != session || a.accountRevision != request {
		a.accountMu.Unlock()
		return a.CurrentUser(), fmt.Errorf("登录账号已变化")
	}
	a.features = flags
	a.adminScope = scope
	session.User.Avatar = avatar
	user := a.currentUserLocked()
	a.accountMu.Unlock()
	a.notifyAccountChanged()
	return user, readErr
}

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

// CloudUploadPathsInSpace 绑定当前文件工作区与目录，避免拖放误投个人或浮窗空间。
func (a *App) CloudUploadPathsInSpace(space string, paths []string, targetDir string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	if err := a.assertSpaceWritable(space); err != nil {
		return err
	}
	core, client, token, err := a.uploadClients()
	if err != nil {
		return err
	}
	paths = append([]string(nil), paths...)
	for _, source := range paths {
		if _, err := os.Stat(source); err != nil {
			return fmt.Errorf("读取上传文件: %w", err)
		}
	}
	go func() {
		for _, source := range paths {
			a.accountMu.RLock()
			valid := a.accountSession != nil && a.accountSession.Token == token
			a.accountMu.RUnlock()
			if !valid {
				return
			}
			info, err := os.Stat(source)
			if err != nil {
				a.reportError("read upload path", err)
				continue
			}
			if info.IsDir() {
				a.reportError("upload folder", a.uploadDir(core, client, token, space, source, targetDir))
			} else {
				a.reportError("upload file", a.uploadSingleFile(core, client, token, space, source, joinObjectKey(targetDir, filepath.Base(source))))
			}
		}
	}()
	return nil
}

// spaceDriveClient 为所有新增文件动作验证明确空间，服务端仍逐请求鉴权。
func (a *App) spaceDriveClient(space string) (*drive.Client, string, error) {
	if err := validateDriveSpace(space); err != nil {
		return nil, "", err
	}
	return a.driveClient()
}

// CloudMoveInSpace 移动仅在当前空间内进行，保持稳定文件身份。
func (a *App) CloudMoveInSpace(space, key, targetDir string) error {
	if space == drive.SpacePersonal {
		return a.CloudMove(key, targetDir)
	}
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return err
	}
	err = client.Move(a.ctx, token, space, key, joinObjectKey(targetDir, filepath.Base(key)))
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}

// CloudStarInSpace 星标按账号与独立空间隔离，相同路径不会相互标记。
func (a *App) CloudStarInSpace(space, key string, starred bool) error {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return err
	}
	return client.Star(a.ctx, token, space, key, starred)
}
func (a *App) CloudStarsInSpace(space string) ([]string, error) {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return nil, err
	}
	return client.Stars(a.ctx, token, space)
}
func (a *App) CloudTouchInSpace(space, key string) {
	client, token, err := a.spaceDriveClient(space)
	if err == nil {
		_ = client.Touch(a.ctx, token, space, key)
	}
}
func (a *App) CloudRecentsInSpace(space string, limit int) ([]string, error) {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return nil, err
	}
	return client.Recents(a.ctx, token, space, limit)
}

// CloudRecycleListInSpace 回收站随空间身份变化，文件 ID 始终按字符串透传。
func (a *App) CloudRecycleListInSpace(space string) ([]drive.RecycleEntryView, error) {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return nil, err
	}
	entries, err := client.RecycleList(a.ctx, token, space)
	if err != nil {
		return nil, err
	}
	views := make([]drive.RecycleEntryView, 0, len(entries))
	for _, entry := range entries {
		views = append(views, entry.View())
	}
	return views, nil
}

// CloudRecycleRestoreInSpace 协同恢复只改对应云空间，不触碰个人 CFAPI 本地根。
func (a *App) CloudRecycleRestoreInSpace(space, fileID string) error {
	if space == drive.SpacePersonal {
		return a.CloudRecycleRestore(fileID)
	}
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return err
	}
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return err
	}
	_, err = client.RestoreOperation(a.ctx, token, space, id)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}
func (a *App) CloudRecyclePurgeInSpace(space, fileID string) error {
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return err
	}
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return err
	}
	err = client.RecyclePurge(a.ctx, token, space, id)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}

// CloudVersionsInSpace 历史记录由同一空间内的稳定文件身份定位。
func (a *App) CloudVersionsInSpace(space, key string) ([]drive.VersionEntry, error) {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return nil, err
	}
	return client.Versions(a.ctx, token, space, key)
}
func (a *App) CloudRestoreVersionInSpace(space, key string, versionID int64) error {
	client, token, err := a.spaceDriveClient(space)
	if err != nil {
		return err
	}
	err = client.RestoreVersion(a.ctx, token, space, key, versionID)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}
