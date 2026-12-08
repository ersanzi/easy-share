//go:build windows || darwin

package desktopapp

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/drive"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// publishTrayUser 把当前登录态推给托盘悬浮窗（非阻塞，模式同 updateTrayStatus）。
func (a *App) publishTrayUser() {
	user := a.CurrentUser()
	select {
	case a.trayUserCh <- user:
	default:
		// 通道满则丢弃旧值再放新值，保证悬浮窗拿到最新态。
		select {
		case <-a.trayUserCh:
		default:
		}
		select {
		case a.trayUserCh <- user:
		default:
		}
	}
}

// CurrentUser 返回当前登录态（未登录时 LoggedIn=false）。
func (a *App) CurrentUser() AuthUser {
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	return a.currentUserLocked()
}

// currentUserLocked 在持有 accountMu 时组装 AuthUser。
func (a *App) currentUserLocked() AuthUser {
	if a.accountSession == nil {
		return AuthUser{LoggedIn: false}
	}
	u := a.accountSession.User
	return AuthUser{
		LoggedIn:   true,
		UserID:     u.UserID,
		UserName:   u.UserName,
		NickName:   u.NickName,
		Avatar:     u.Avatar,
		IsAdmin:    a.adminScope == account.AdminScopeAll && a.accountSession.IsAdmin(),
		AdminScope: a.adminScope,
		Features:   a.features,
	}
}

// notifyAccountChanged 让托盘与前端一起拿最新的账号态（昵称/头像/权限）。
func (a *App) notifyAccountChanged() {
	a.publishTrayUser()
	go a.refreshNativeSpaceLabel()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "auth:user-updated", a.CurrentUser())
	}
}

// syncAccountProfile 拉取功能权限与头像地址，写回会话与 App.features。
// 读不到权限时关闭全部功能与管理入口；头像仍保留已知展示值。
func (a *App) syncAccountProfile(ctx context.Context, client *account.Client, session *account.Session) {
	request, valid := a.beginAccountProfileRequest(session)
	if !valid {
		return
	}
	flags, scope, avatar, _ := a.readAccountProfile(ctx, client, session)
	a.accountMu.Lock()
	if a.accountSession == session && a.accountRevision == request {
		session.User.Avatar = avatar
		a.features = flags
		a.adminScope = scope
	}
	a.accountMu.Unlock()
}

func (a *App) readAccountProfile(ctx context.Context, client *account.Client, session *account.Session) (account.FeatureFlags, string, string, error) {
	flags := account.FeatureFlags{}
	scope := account.AdminScopeNone
	got, permissionErr := client.MyPermission(ctx, session.Token)
	if permissionErr == nil && got != nil && got.UserID != "" && got.UserID != session.User.UserID {
		permissionErr = fmt.Errorf("权限应答与当前账号不一致")
	}
	if permissionErr == nil && got != nil {
		flags = got.FeatureFlags
		if account.HasAdminEntry(got.AdminScope) {
			scope = got.AdminScope
		}
	} else if permissionErr != nil {
		a.logger.Printf("read feature permissions (deny until confirmed): %v", permissionErr)
	}
	avatar := session.User.AvatarURL
	if avatar == "" {
		avatar = session.User.Avatar
	}
	if path, err := client.ProfileAvatarURL(ctx, session.Token); err == nil {
		if path != "" {
			avatar = absoluteAccountURL(a.config.PlatformBaseURL, path)
		}
	} else {
		a.logger.Printf("read account avatar (keep existing): %v", err)
	}
	return flags, scope, avatar, permissionErr
}

// absoluteAccountURL 把控制面返回的相对地址补成可直接渲染的绝对地址。
func absoluteAccountURL(base, path string) string {
	if path == "" || strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

// updateSessionAvatar 仅在仍是同一会话时写回头像地址并落盘。
func (a *App) updateSessionAvatar(session *account.Session, avatar string) {
	a.accountMu.Lock()
	if a.accountSession != session {
		a.accountMu.Unlock()
		return
	}
	a.accountRevision++
	session.User.Avatar = avatar
	a.accountMu.Unlock()
	a.saveAccountSession(session)
}

// UpdateNickName 修改自己的昵称，返回更新后的登录态。
func (a *App) UpdateNickName(nickName string) (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.UpdateNickName(ctx, session.Token, nickName); err != nil {
		a.reportError("update nickname", err)
		return AuthUser{}, err
	}
	a.accountMu.Lock()
	if a.accountSession != session {
		a.accountMu.Unlock()
		return AuthUser{}, staleProfileError()
	}
	a.accountRevision++
	session.User.NickName = strings.TrimSpace(nickName)
	a.accountMu.Unlock()
	a.saveAccountSession(session)
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// ChangePassword 修改自己的登录口令。
func (a *App) ChangePassword(oldPassword, newPassword string) error {
	client, session, err := a.accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.ChangePassword(ctx, session.Token, oldPassword, newPassword)
	if err == nil {
		a.logger.Printf("password changed for %s", session.User.UserName)
	}
	a.reportError("change password", err)
	return err
}

// UploadAvatar 弹系统文件选择框，把选中的图片上传为头像。
// 取消选择时原样返回当前登录态，不当作错误。
func (a *App) UploadAvatar() (AuthUser, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择头像图片",
		Filters: []runtime.FileFilter{{
			DisplayName: "图片 (*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp)",
			Pattern:     "*.png;*.jpg;*.jpeg;*.gif;*.webp;*.bmp",
		}},
	})
	if err != nil {
		return AuthUser{}, err
	}
	if strings.TrimSpace(path) == "" {
		return a.CurrentUser(), nil
	}
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	avatar, err := client.UploadAvatar(ctx, session.Token, path)
	if err != nil {
		a.reportError("upload avatar", err)
		return AuthUser{}, err
	}
	a.updateSessionAvatar(session, absoluteAccountURL(a.config.PlatformBaseURL, avatar))
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// RemoveAvatar 清除自己的头像，前端回落到昵称首字。
func (a *App) RemoveAvatar() (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.RemoveAvatar(ctx, session.Token); err != nil {
		a.reportError("remove avatar", err)
		return AuthUser{}, err
	}
	a.updateSessionAvatar(session, "")
	a.notifyAccountChanged()
	return a.CurrentUser(), nil
}

// RefreshProfile 重新向控制面读取账号资料与功能权限（管理端改了配置后前端可主动刷新）。
func (a *App) RefreshProfile() (AuthUser, error) {
	client, session, err := a.accountClient()
	if err != nil {
		return AuthUser{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.refreshAccountSession(ctx, client, session); err != nil {
		a.reportError("refresh profile", err)
		return AuthUser{}, err
	}
	return a.CurrentUser(), nil
}

// AdminPermissionMembers 管理页成员矩阵：生效权限 + 所属角色。
// 子管理员只拿到本部门成员（范围由控制面裁剪）。
func (a *App) AdminPermissionMembers() ([]account.AdminMember, error) {
	client, token, err := a.permissionAdminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	members, err := client.AdminPermissionMembers(ctx, token)
	a.reportError("admin list permission members", err)
	return members, err
}

// AdminPermissionRoles 全部权限角色（仅超管）。
func (a *App) AdminPermissionRoles() ([]account.AdminRole, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	roles, err := client.AdminPermissionRoles(ctx, token)
	a.reportError("admin list permission roles", err)
	return roles, err
}

// AdminSavePermissionRole 新建或更新权限角色（仅超管）。
func (a *App) AdminSavePermissionRole(role account.AdminRole) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.AdminSavePermissionRole(ctx, token, role); err != nil {
		a.reportError("admin save permission role", err)
		return err
	}
	a.refreshOwnPermission()
	return nil
}

// AdminDeletePermissionRole 删除权限角色（仅超管）。
func (a *App) AdminDeletePermissionRole(roleID string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.AdminDeletePermissionRole(ctx, token, roleID); err != nil {
		a.reportError("admin delete permission role", err)
		return err
	}
	a.refreshOwnPermission()
	return nil
}

// AdminAssignRoles 整组替换某成员的角色（仅超管）；空列表 = 回到逐账号配置。
func (a *App) AdminAssignRoles(userID string, roleIDs []string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.AdminAssignRoles(ctx, token, userID, roleIDs); err != nil {
		a.reportError("admin assign roles", err)
		return err
	}
	a.refreshOwnPermission()
	return nil
}

// refreshOwnPermission 在角色变更后刷新自己的生效权限（管理员可能把角色挂到自己头上）。
func (a *App) refreshOwnPermission() {
	if _, err := a.RefreshProfile(); err != nil {
		a.logger.Printf("refresh own permissions after role change: %v", err)
	}
}

// AdminSavePermissions 保存某账号的权限矩阵。改到自己头上时同步刷新入口显隐。
func (a *App) AdminSavePermissions(flags account.FeatureFlags) error {
	client, token, err := a.permissionAdminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.AdminSavePermissions(ctx, token, flags); err != nil {
		a.reportError("admin save permissions", err)
		return err
	}
	a.accountMu.RLock()
	self := a.accountSession != nil && a.accountSession.User.UserID == flags.UserID
	a.accountMu.RUnlock()
	if self {
		a.refreshOwnPermission()
	}
	return nil
}

// adminSession 取当前会话，要求已登录且为管理员。返回控制面客户端与 token。
func (a *App) adminSession() (*account.Client, string, error) {
	client, token, session, err := a.accountAdminSession()
	if err != nil {
		return nil, "", err
	}
	a.accountMu.RLock()
	allowed := a.accountSession == session && a.adminScope == account.AdminScopeAll && session.IsAdmin()
	a.accountMu.RUnlock()
	if !allowed {
		return nil, "", fmt.Errorf("当前账号没有管理权限")
	}
	return client, token, nil
}

// permissionAdminSession 供权限矩阵使用：超管与子管理员（任一管理范围档位）都放行。
//
// 这里只是入口提示，真正的范围裁剪在控制面：子管理员调 /admin/members 只拿范围内部门，
// 写范围外成员的权限会被服务端拒。账号/空间等超管页仍走 adminSession。
func (a *App) permissionAdminSession() (*account.Client, string, error) {
	client, token, session, err := a.accountAdminSession()
	if err != nil {
		return nil, "", err
	}
	a.accountMu.RLock()
	allowed := a.accountSession == session && account.HasAdminEntry(a.adminScope)
	a.accountMu.RUnlock()
	if !allowed {
		return nil, "", fmt.Errorf("当前账号没有管理权限")
	}
	return client, token, nil
}

// accountAdminSession 是两种管理会话共同的取会话逻辑。
func (a *App) accountAdminSession() (*account.Client, string, *account.Session, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, "", nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return nil, "", nil, fmt.Errorf("请先登录")
	}
	return account.New(base), session.Token, session, nil
}

// AdminListUsers 分页取账号列表。
func (a *App) AdminListUsers(pageNum, pageSize int) (*account.UserPage, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	page, err := client.ListUsers(ctx, token, pageNum, pageSize)
	a.reportError("admin list users", err)
	return page, err
}

// AdminCreateUser 新建账号。
func (a *App) AdminCreateUser(user account.NewUser) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.CreateUser(ctx, token, user)
	if err == nil {
		a.logger.Printf("admin created user %q", user.UserName)
	}
	a.reportError("admin create user", err)
	return err
}

// AdminSetUserStatus 启用/停用账号。
func (a *App) AdminSetUserStatus(userID string, enabled bool) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.SetUserStatus(ctx, token, userID, enabled)
	a.reportError("admin set user status", err)
	return err
}

// AdminResetPassword 重置指定账号的密码。
func (a *App) AdminResetPassword(userID, password string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.ResetUserPassword(ctx, token, userID, password)
	if err == nil {
		a.logger.Printf("admin reset password for user %s", userID)
	}
	a.reportError("admin reset password", err)
	return err
}

// AdminDeleteUser 删除账号。
func (a *App) AdminDeleteUser(userID string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.DeleteUser(ctx, token, userID)
	if err == nil {
		a.logger.Printf("admin deleted user %s", userID)
	}
	a.reportError("admin delete user", err)
	return err
}

// AdminRegisterEnabled 读「允许自助注册」开关。
func (a *App) AdminRegisterEnabled() (bool, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	enabled, err := client.RegisterEnabled(ctx, token)
	a.reportError("admin read register switch", err)
	return enabled, err
}

// AdminSetRegisterEnabled 写「允许自助注册」开关。
func (a *App) AdminSetRegisterEnabled(enabled bool) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.SetRegisterEnabled(ctx, token, enabled)
	if err == nil {
		a.logger.Printf("admin set register switch to %v", enabled)
	}
	a.reportError("admin set register switch", err)
	return err
}

// MySpaces 取当前登录账号可见的空间：个人空间 +（被授权时的）共享空间。
//
// 与 Admin* 系列不同，这个不要求管理员——每个账号都要能看自己的容量。
func (a *App) MySpaces() ([]account.Space, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return nil, fmt.Errorf("请先登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	spaces, err := account.New(base).MySpaces(ctx, session.Token)
	a.reportError("read my spaces", err)
	return spaces, err
}

// AdminListSpaces 取全部空间与实时用量（共享在前）。
func (a *App) AdminListSpaces() ([]account.Space, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	spaces, err := client.ListSpaces(ctx, token)
	a.reportError("admin list spaces", err)
	return spaces, err
}

// AdminCapacity 取容量总览：物理可用、已承诺、实际已用。
//
// 管理页据此判断是否超配。逐空间配额看不出这件事——那是本方法存在的理由。
func (a *App) AdminCapacity() (*account.Capacity, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	capacity, err := client.GetCapacity(ctx, token)
	a.reportError("admin read capacity", err)
	return capacity, err
}

// AdminSharedMember 共享空间授权主体（管理页显示用）。
type AdminSharedMember struct {
	MemberType string `json:"memberType"`
	MemberID   string `json:"memberId"`
	Permission string `json:"permission"`
	Name       string `json:"name"`
}

// AdminDept 管理页部门下拉条目。
type AdminDept struct {
	DeptID   string `json:"deptId"`
	DeptName string `json:"deptName"`
}

// AdminSharedMembers 取共享空间授权主体（账号/部门）。
func (a *App) AdminSharedMembers() ([]AdminSharedMember, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	members, err := client.SharedMembers(ctx, token)
	a.reportError("admin list shared members", err)
	result := make([]AdminSharedMember, 0, len(members))
	for _, member := range members {
		result = append(result, AdminSharedMember{
			MemberType: member.MemberType, MemberID: member.MemberID,
			Permission: member.Permission, Name: member.Name,
		})
	}
	return result, err
}

// AdminListDepts 部门下拉数据源（启用中未删除）。
func (a *App) AdminListDepts() ([]AdminDept, error) {
	client, token, err := a.adminSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	depts, err := client.ListDepts(ctx, token)
	a.reportError("admin list depts", err)
	result := make([]AdminDept, 0, len(depts))
	for _, dept := range depts {
		result = append(result, AdminDept{DeptID: dept.DeptID, DeptName: dept.DeptName})
	}
	return result, err
}

// AdminSetPersonalQuota 设定某账号的个人空间容量。0 收回、-1 不限。
func (a *App) AdminSetPersonalQuota(userID string, quotaBytes int64) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.SetPersonalQuota(ctx, token, userID, quotaBytes)
	if err == nil {
		a.logger.Printf("admin set personal quota for %s to %d bytes", userID, quotaBytes)
		// 改的可能就是自己的配额：重挂一次，让副标题的数字与盘的有无立刻跟上
		a.publishTrayUser()
		go a.refreshSpaceMounts()
	}
	a.reportError("admin set personal quota", err)
	return err
}

// AdminSetSharedQuota 设定共享空间容量。
func (a *App) AdminSetSharedQuota(quotaBytes int64) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.SetSharedQuota(ctx, token, quotaBytes)
	if err == nil {
		a.logger.Printf("admin set shared quota to %d bytes", quotaBytes)
		go a.refreshSpaceMounts()
	}
	a.reportError("admin set shared quota", err)
	return err
}

// SetFileVisibility 设置共享空间文档的可见部门（空列表=恢复全体可见；仅上传者本人可调）。
// deptIDs 是**十进制字符串**：部门 ID 与文件 ID 一样是雪花 ID，
// 超出 JS 安全整数（实测 4/4 个真实部门 ID 经 number 往返后撞成同一个值）。
// 前端已有的 Dept 契约本来就用 string（见 frontend/src/types/core.ts 的 deptId），
// 这个入口此前用 []int64 是同一件事的第二套表示法，现已统一。
func (a *App) SetFileVisibility(space, path string, deptIDs []string) error {
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.SetFileVisibilityByRef(ctx, token, space, path, deptIDs); err != nil {
		a.reportError("set file visibility", err)
		return err
	}
	a.logger.Printf("file visibility updated: %s (%s) -> %v", path, space, deptIDs)
	return nil
}

// FileMemberList 取共享空间文件的成员角色行（企业权限第三片）。
// 只回执控制面按 manage 档裁决后的结果；未授权者直接收到服务端错误。
// fileID 按十进制字符串透传（雪花 ID，KI-22）。
func (a *App) FileMemberList(fileID string) ([]drive.FileMemberRole, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return nil, fmt.Errorf("文件 ID 无效：%w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	members, err := client.FileMembers(ctx, token, id)
	a.reportError("file member list", err)
	return members, err
}

// FileMemberReplace 整组替换共享空间文件的成员角色行；memberId 字符串透传雪花 ID。
func (a *App) FileMemberReplace(fileID string, members []drive.FileMemberRole) error {
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return fmt.Errorf("文件 ID 无效：%w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.ReplaceFileMembers(ctx, token, id, members); err != nil {
		a.reportError("file member replace", err)
		return err
	}
	a.logger.Printf("file members replaced: file=%s count=%d", fileID, len(members))
	return nil
}

// FileMemberRemove 删除单条成员角色行（不能删自己的行，控制面强制）。
func (a *App) FileMemberRemove(fileID, memberType, memberID string) error {
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return fmt.Errorf("文件 ID 无效：%w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.RemoveFileMember(ctx, token, id, memberType, memberID); err != nil {
		a.reportError("file member remove", err)
		return err
	}
	a.logger.Printf("file member removed: file=%s %s %s", fileID, memberType, memberID)
	return nil
}

// AdminGrantShared 授予或撤销某主体（账号/部门）对共享空间的权限。permission 传空即撤销。
func (a *App) AdminGrantShared(memberType, memberID, permission string) error {
	client, token, err := a.adminSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = client.GrantShared(ctx, token, memberType, memberID, permission)
	if err == nil {
		a.logger.Printf("admin set shared permission for %s(%s) to %q", memberType, memberID, permission)
		// 撤销自己的授权时，共享盘要从「此电脑」里消失
		go a.refreshSpaceMounts()
	}
	a.reportError("admin grant shared", err)
	return err
}

// OpenAdminConsole 在系统默认浏览器里打开 RuoYi 自带后台（plus-ui）。
//
// 这是**次要出口**，不是管理页本身：客户端的管理页自绘、直接调 REST。此处只覆盖本产品
// 不复刻的后台专属运维动作（菜单/字典/定时任务等）。
func (a *App) OpenAdminConsole() error {
	target := strings.TrimSpace(a.config.AdminConsoleURL)
	if target == "" {
		err := fmt.Errorf("未配置管理后台地址")
		a.reportError("open admin console", err)
		return err
	}
	// 只放行 http/https：地址来自 config.json，损坏或被改成别的 scheme 时不该拿去唤起程序。
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		wrapped := fmt.Errorf("管理后台地址无效（需 http/https）：%s", target)
		a.reportError("open admin console", wrapped)
		return wrapped
	}
	runtime.BrowserOpenURL(a.ctx, target)
	return nil
}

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
