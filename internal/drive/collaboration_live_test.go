package drive_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/drive"
)

// TestLiveCompanyCollaboration 只在本迭代专用回环活栈上验证真实成员、正文和生命周期隔离。
func TestLiveCompanyCollaboration(t *testing.T) {
	access := os.Getenv("EASYSHARE_COLLABORATION_LIVE_ACCESS")
	if access == "" {
		t.Skip("需要公司协同专用活栈的私有凭据文件")
	}
	var fixture struct {
		Base          string `json:"base"`
		AdminUser     string `json:"admin_user"`
		AdminPassword string `json:"admin_password"`
	}
	raw, err := os.ReadFile(access)
	if err != nil || json.Unmarshal(raw, &fixture) != nil || fixture.Base != "http://127.0.0.1:36091" {
		t.Fatal("仅允许本迭代独立活栈")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	accounts, files := account.New(fixture.Base), drive.New(fixture.Base)
	secrets := []string{fixture.AdminPassword}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(directoryLiveSafeError(err, secrets...))
		}
	}
	admin, err := accounts.Login(ctx, fixture.AdminUser, fixture.AdminPassword)
	check(err)
	secrets = append(secrets, admin.Token)
	depts, err := accounts.ListDepts(ctx, admin.Token)
	check(err)
	if len(depts) < 2 {
		t.Fatal("专用数据库至少需要两个有效部门")
	}
	deptA, deptB := depts[len(depts)-2].DeptID, depts[len(depts)-1].DeptID
	nonce := fmt.Sprint(time.Now().UnixNano())
	newMember := func(suffix, department string) *account.Session {
		t.Helper()
		name, password := "cc"+nonce[6:]+suffix, "Cc!"+nonce
		secrets = append(secrets, password)
		check(accounts.CreateUser(ctx, admin.Token, account.NewUser{UserName: name, NickName: "协同验收" + suffix, Password: password, DeptID: department}))
		page, err := accounts.QueryUsers(ctx, admin.Token, account.UserQuery{PageNum: 1, PageSize: 30, Keyword: name})
		check(err)
		if page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].DeptID != department {
			t.Fatal("真实成员部门投影错误")
		}
		flags := account.AllFeatures()
		flags.UserID = page.Rows[0].UserID
		check(accounts.AdminSavePermissions(ctx, admin.Token, flags))
		session, err := accounts.Login(ctx, name, password)
		check(err)
		secrets = append(secrets, session.Token)
		return session
	}
	a, b, outside := newMember("a", deptA), newMember("b", deptB), newMember("c", deptB)
	createDepartment := func(deptID, title string) *account.Space {
		t.Helper()
		spaces, err := accounts.ListSpaces(ctx, admin.Token)
		check(err)
		for i := range spaces {
			if spaces[i].SpaceType == "department" && spaces[i].DeptID == deptID {
				return &spaces[i]
			}
		}
		space, err := accounts.CreateCollaboration(ctx, admin.Token, account.CollaborationCreate{SpaceType: "department", SpaceName: title, DeptID: deptID, QuotaBytes: 10485760})
		check(err)
		return space
	}
	sa, sb := createDepartment(deptA, "验收研发部"), createDepartment(deptB, "验收交付部")
	team, err := accounts.CreateCollaboration(ctx, admin.Token, account.CollaborationCreate{SpaceType: "team", SpaceName: "交付项目" + nonce, OwnerID: b.User.UserID, QuotaBytes: 10485760})
	check(err)
	path := "工作记录-" + nonce + ".md"
	upload := func(token, space, path, content string) {
		t.Helper()
		local := filepath.Join(t.TempDir(), "payload.md")
		check(os.WriteFile(local, []byte(content), 0600))
		check(files.UploadFile(ctx, token, space, path, local, nil))
	}
	read := func(token, space, path string) []byte {
		t.Helper()
		body, _, err := files.Open(ctx, token, space, path)
		check(err)
		defer body.Close()
		data, err := io.ReadAll(body)
		check(err)
		return data
	}
	object := func(token, space, path string) drive.Object {
		t.Helper()
		rows, err := files.Objects(ctx, token, space)
		check(err)
		for _, row := range rows {
			if row.Path == path {
				return row
			}
		}
		t.Fatal("真实目录缺少预期文件：" + path)
		return drive.Object{}
	}
	accessible := func(session *account.Session, id string, expected bool) {
		t.Helper()
		spaces, err := accounts.MySpaces(ctx, session.Token)
		check(err)
		found := false
		for _, space := range spaces {
			if space.SpaceID == id {
				found = true
			}
		}
		if found != expected {
			t.Fatal("空间成员可见性与实际部门不一致")
		}
	}
	accessible(a, sa.SpaceID, true)
	accessible(a, sb.SpaceID, false)
	accessible(outside, team.SpaceID, false)
	upload(a.Token, sa.SpaceID, path, "研发部正文")
	upload(b.Token, sb.SpaceID, path, "交付部正文")
	upload(b.Token, team.SpaceID, path, "项目初稿")
	if string(read(a.Token, sa.SpaceID, path)) != "研发部正文" || string(read(b.Token, sb.SpaceID, path)) != "交付部正文" {
		t.Fatal("同名部门文件正文未隔离")
	}
	if _, err := files.Objects(ctx, a.Token, sb.SpaceID); err == nil {
		t.Fatal("跨部门读取未拒绝")
	}
	if _, err := files.Objects(ctx, outside.Token, team.SpaceID); err == nil {
		t.Fatal("未受邀成员可读项目")
	}
	check(accounts.GrantCollaboration(ctx, b.Token, team.SpaceID, "user", a.User.UserID, "read"))
	if string(read(a.Token, team.SpaceID, path)) != "项目初稿" {
		t.Fatal("受邀只读成员无法下载")
	}
	if err := files.Upload(ctx, a.Token, team.SpaceID, "只读越权.txt", strings.NewReader("x"), 1); err == nil {
		t.Fatal("只读成员可以上传")
	}
	check(accounts.GrantCollaboration(ctx, b.Token, team.SpaceID, "user", a.User.UserID, "write"))
	if err := accounts.GrantCollaboration(ctx, a.Token, team.SpaceID, "user", outside.User.UserID, "write"); err == nil {
		t.Fatal("普通维护成员可以邀请他人")
	}
	quota := int64(20000000)
	if err := accounts.UpdateCollaboration(ctx, b.Token, team.SpaceID, account.CollaborationUpdate{SpaceName: team.SpaceName, QuotaBytes: &quota}); err == nil {
		t.Fatal("项目负责人越权修改容量")
	}
	first := object(b.Token, team.SpaceID, path)
	upload(a.Token, team.SpaceID, path, "项目修订稿")
	if string(read(b.Token, team.SpaceID, path)) != "项目修订稿" {
		t.Fatal("协同覆盖上传未生效")
	}
	versions, err := files.Versions(ctx, b.Token, team.SpaceID, path)
	check(err)
	if len(versions) == 0 {
		t.Fatal("协同文件缺少历史版本")
	}
	check(files.RestoreVersion(ctx, b.Token, team.SpaceID, path, versions[len(versions)-1].VersionId))
	if string(read(a.Token, team.SpaceID, path)) != "项目初稿" {
		t.Fatal("版本恢复正文错误")
	}
	dir := "交付归档-" + nonce
	_, err = files.CreateDirectory(ctx, b.Token, team.SpaceID, dir)
	check(err)
	check(files.Move(ctx, b.Token, team.SpaceID, path, dir+"/工作记录.md"))
	moved := object(b.Token, team.SpaceID, dir+"/工作记录.md")
	if moved.FileId != first.FileId {
		t.Fatal("移动导致稳定文件身份变化")
	}
	if string(read(a.Token, sa.SpaceID, path)) != "研发部正文" {
		t.Fatal("项目移动污染部门文件")
	}
	check(files.Delete(ctx, b.Token, team.SpaceID, moved.Path))
	recycle, err := files.RecycleList(ctx, b.Token, team.SpaceID)
	check(err)
	found := false
	for _, item := range recycle {
		if item.FileId == moved.FileId {
			found = true
		}
	}
	if !found {
		t.Fatal("项目回收站未收到删除的文件")
	}
	otherRecycle, err := files.RecycleList(ctx, a.Token, sa.SpaceID)
	check(err)
	for _, item := range otherRecycle {
		if item.FileId == moved.FileId {
			t.Fatal("回收站跨空间泄漏")
		}
	}
	_, err = files.RestoreOperation(ctx, b.Token, team.SpaceID, moved.FileId.Int64())
	check(err)
	if string(read(a.Token, team.SpaceID, moved.Path)) != "项目初稿" {
		t.Fatal("回收恢复正文错误")
	}
	// 知识源授权和内部发送使用同一个稳定身份，撤权后不能借它继续拿正文。
	call := func(token, method, endpoint string, body any, out any) bool {
		t.Helper()
		data, err := json.Marshal(body)
		check(err)
		req, err := http.NewRequestWithContext(ctx, method, fixture.Base+endpoint, bytes.NewReader(data))
		check(err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Clientid", "e5cd7e4891bf95d1d19206ce24a7b32e")
		response, err := http.DefaultClient.Do(req)
		check(err)
		defer response.Body.Close()
		var envelope struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		check(json.NewDecoder(response.Body).Decode(&envelope))
		if envelope.Code != 200 {
			return false
		}
		if out != nil {
			check(json.Unmarshal(envelope.Data, out))
		}
		return true
	}
	moved = object(b.Token, team.SpaceID, moved.Path)
	var binding struct {
		ObjectKey    string `json:"objectKey"`
		SourceSha256 string `json:"sourceSha256"`
	}
	if !call(a.Token, "POST", "/easyshare/knowledge/acl/bind", map[string]string{"fileId": fmt.Sprint(moved.FileId.Int64()), "expectedVersionId": fmt.Sprint(moved.VersionId.Int64()), "action": "download"}, &binding) {
		t.Fatal("协同知识来源绑定失败")
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("项目初稿")))
	if binding.SourceSha256 != hash || !strings.HasPrefix(binding.ObjectKey, "spaces/"+team.SpaceID+"/") {
		t.Fatal("知识正文摘要或空间归属错误")
	}
	var delivery struct {
		ID string `json:"deliveryId"`
	}
	sendBody := map[string]any{"recipientId": b.User.UserID, "fileId": fmt.Sprint(moved.FileId.Int64()), "sourceVersion": moved.VersionId.Int64(), "requestId": nonce + "-send", "batchId": nonce + "-batch"}
	if !call(a.Token, "POST", "/easyshare/delivery", sendBody, &delivery) {
		t.Fatal("项目成员之间发送失败")
	}
	sendBody["recipientId"] = outside.User.UserID
	sendBody["requestId"] = nonce + "-outside"
	if call(a.Token, "POST", "/easyshare/delivery", sendBody, nil) {
		t.Fatal("项目文件被投递给未授权成员")
	}
	check(accounts.SetUserDepartment(ctx, admin.Token, a.User.UserID, deptB))
	accessible(a, sa.SpaceID, false)
	accessible(a, sb.SpaceID, true)
	if _, err := files.Objects(ctx, a.Token, sa.SpaceID); err == nil {
		t.Fatal("调部门后旧会话仍有原部门访问权")
	}
	// 已签名的字节可以到达隐藏暂存区；撤权后的提交仍必须拒绝，不得出现在项目目录。
	var staged struct {
		URL       string          `json:"url"`
		SessionID drive.FlexInt64 `json:"sessionId"`
		Protocol  int             `json:"commitProtocol"`
	}
	revokedPath, revokedContent := "撤权上传-"+nonce+".md", "撤权前签名的隐藏正文"
	revokedMD5 := fmt.Sprintf("%x", md5.Sum([]byte(revokedContent)))
	if !call(a.Token, "POST", "/easyshare/drive/presign-put", map[string]any{"path": revokedPath, "space": team.SpaceID, "size": len([]byte(revokedContent)), "contentMd5": revokedMD5, "commitProtocol": 2}, &staged) || staged.SessionID <= 0 || staged.Protocol != 2 || !strings.HasPrefix(staged.URL, "http://127.0.0.1:19000/") {
		t.Fatal("独立暂存上传签发失败")
	}
	put, err := http.NewRequestWithContext(ctx, http.MethodPut, staged.URL, strings.NewReader(revokedContent))
	check(err)
	putResult, err := (&http.Client{Timeout: 20 * time.Second}).Do(put)
	check(err)
	_, err = io.Copy(io.Discard, putResult.Body)
	putResult.Body.Close()
	check(err)
	if putResult.StatusCode/100 != 2 {
		t.Fatal("独立存储暂存写入失败")
	}
	check(accounts.GrantCollaboration(ctx, b.Token, team.SpaceID, "user", a.User.UserID, ""))
	if call(a.Token, "POST", "/easyshare/drive/upload-session/complete", map[string]any{"sessionId": staged.SessionID.Int64(), "parts": []any{}, "contentMd5": revokedMD5}, nil) {
		t.Fatal("撤权后隐藏上传仍发布到项目空间")
	}
	published, err := files.Objects(ctx, b.Token, team.SpaceID)
	check(err)
	for _, row := range published {
		if row.Path == revokedPath {
			t.Fatal("撤权上传被登记为可见文件")
		}
	}
	if _, err := files.Objects(ctx, a.Token, team.SpaceID); err == nil {
		t.Fatal("项目撤权后仍可读取")
	}
	if call(a.Token, "POST", "/easyshare/knowledge/acl/bind", map[string]string{"fileId": fmt.Sprint(moved.FileId.Int64()), "expectedVersionId": fmt.Sprint(moved.VersionId.Int64())}, nil) {
		t.Fatal("撤权后知识源仍可绑定")
	}
	// 使用同一个旧账号会话证明功能停用立即生效，不依赖重新登录。
	flags := account.AllFeatures()
	flags.UserID = a.User.UserID
	flags.Shared = false
	check(accounts.AdminSavePermissions(ctx, admin.Token, flags))
	accessible(a, sb.SpaceID, false)
	if _, err := files.Objects(ctx, a.Token, sb.SpaceID); err == nil {
		t.Fatal("协同功能停用后旧会话仍可读取")
	}
	check(accounts.SetUserDepartment(ctx, admin.Token, outside.User.UserID, ""))
	accessible(outside, sb.SpaceID, false)
	proof := map[string]any{"source": "真实 Go 客户端 + 独立 RuoYi/PostgreSQL/RustFS", "sameNameIsolation": true, "departmentTransfer": true, "unassignedDepartment": true, "teamReadWriteManage": true, "quotaPrivilegeDenied": true, "versionRestore": true, "stableMove": true, "recycleRestore": true, "knowledgeSHA256": hash, "deliveryRecipientAcl": true, "revocationWithOldSession": true, "uploadCommitRevocation": true, "featureRevocation": true, "spaces": []string{sa.SpaceID, sb.SpaceID, team.SpaceID}}
	data, err := json.MarshalIndent(proof, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join("..", "..", "build", "diag", "company-collaboration-live", "proof.json"), data, 0600))
	t.Log("部门自动加入/调离、项目授权、同名正文隔离、版本/移动/回收、知识摘要与内部发送均通过")
}
