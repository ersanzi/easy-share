// 桌面端管理面桥接：用户、权限角色、空间配额、AI 配置、知识统计与文档成员授权。
package main

import (
	"context"
	"easyshare/internal/account"
	"easyshare/internal/drive"
	"easyshare/internal/knowledge"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"net/url"
	"strings"
	"time"
)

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
func (a *App) AdminAiConfigSave(llmBaseUrl, llmModel, llmApiKey string, asrEnabled, asrSpeakerEnabled *bool) (*account.AiConfig, error) {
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
	body := map[string]any{
		"llmBaseUrl":        strings.TrimSpace(llmBaseUrl),
		"llmModel":          strings.TrimSpace(llmModel),
		"llmApiKey":         strings.TrimSpace(llmApiKey),
		"asrEnabled":        asrEnabled,
		"asrSpeakerEnabled": asrSpeakerEnabled,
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

// FileMemberCandidates 搜索可授权成员，范围与manage门槛由控制面强制。
func (a *App) FileMemberCandidates(fileID, keyword string, limit int) ([]drive.FileMemberCandidate, error) {
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return nil, err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	return client.FileMemberCandidates(a.ctx, token, id, keyword, limit)
}
