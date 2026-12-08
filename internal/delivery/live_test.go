package delivery

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/drive"
)

// 实栈仅允许本任务回环端口；自动创建成员并明确开通权限，不使用企业账号。
func TestLiveMemberDelivery(t *testing.T) {
	base := os.Getenv("EASYSHARE_DELIVERY_LIVE_BASE")
	if base == "" {
		t.Skip("需要本任务独立控制面、PostgreSQL、Redis 和 RustFS")
	}
	if base != "http://127.0.0.1:36091" {
		t.Fatal("活栈验证只允许本任务独立回环端口")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	accounts := account.New(base)
	admin, err := accounts.Login(ctx, os.Getenv("EASYSHARE_DELIVERY_LIVE_USER"), os.Getenv("EASYSHARE_DELIVERY_LIVE_PASSWORD"))
	if err != nil {
		t.Fatal("独立管理员登录失败", err)
	}
	password, err := randomID()
	if err != nil {
		t.Fatal(err)
	}
	password = password[:24] // 控制面的登录口令长度上限是 30。
	suffix := strconv.FormatInt(time.Now().UnixMilli(), 10)
	var sessions []Session
	depts, err := accounts.ListDepts(ctx, admin.Token)
	if err != nil || len(depts) == 0 {
		t.Fatal("独立控制面没有可用部门", err)
	}
	for index, name := range []string{"投递验证发送者", "投递验证接收者", "投递验证旁观者"} {
		username := fmt.Sprintf("member_%s_%d", suffix, index)
		if err = accounts.CreateUser(ctx, admin.Token, account.NewUser{UserName: username, NickName: name, Password: password, DeptID: depts[0].DeptID}); err != nil {
			t.Fatal("创建独立测试成员失败", err)
		}
		login, err := accounts.Login(ctx, username, password)
		if err != nil || login.User.UserID == "" {
			t.Fatal("独立成员登录失败", err)
		}
		if err = accounts.AdminSavePermissions(ctx, admin.Token, account.FeatureFlags{UserID: login.User.UserID, Drive: true, Knowledge: true}); err != nil {
			t.Fatal("开通成员功能失败", err)
		}
		if err = accounts.SetPersonalQuota(ctx, admin.Token, login.User.UserID, 1024*1024*1024); err != nil {
			t.Fatal("分配成员文件空间失败", err)
		}
		sessions = append(sessions, Session{BaseURL: base, Token: login.Token, UserID: login.User.UserID, Name: name})
	}
	if access := os.Getenv("EASYSHARE_DELIVERY_LIVE_ACCESS"); access != "" {
		data, _ := json.Marshal(map[string]any{"sessions": sessions, "admin": Session{BaseURL: base, Token: admin.Token, UserID: admin.User.UserID, Name: admin.User.NickName}})
		if err = os.WriteFile(access, data, 0o600); err != nil {
			t.Fatal("保存本任务私有测试会话失败", err)
		}
	}
	root := t.TempDir()
	sender := sessions[0]
	recipient := sessions[1]
	driveClient := drive.New(base)
	driveClient.VerifyUploadCommit = true
	driveClient.Sessions = drive.NewScopedSessionStore(filepath.Join(root, "uploads"), base, sender.UserID)
	content := []byte("成员定向投递真实正文，首次接收确认与断线恢复。\n")
	for len(content) < 256*1024 {
		content = append(content, content...)
	}
	md5hash := md5.Sum(content)
	hash := hex.EncodeToString(md5hash[:])
	path := filepath.Join(root, "交付清单.txt")
	if err = os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	senderManager := NewManager(ctx, Options{Directory: filepath.Join(root, "sender"), Defaults: Settings{SaveDir: root, ReceiveMode: "ask", Shortcut: "Ctrl"}, Current: func() Session { return sender }, Upload: func(ctx context.Context, s Session, job Outgoing, progress func(int64, int64)) (Source, error) {
		zero := int64(0)
		if err := driveClient.UploadFileIfVersion(ctx, s.Token, drive.SpacePersonal, job.ObjectPath, job.LocalPath, &zero, drive.ProgressFunc(progress)); err != nil {
			return Source{}, err
		}
		proof, err := driveClient.CommitUpload(ctx, s.Token, drive.SpacePersonal, job.ObjectPath, job.Size, hash)
		if err != nil {
			return Source{}, err
		}
		return Source{FileID: strconv.FormatInt(proof.FileID.Int64(), 10), Version: proof.Version.Int64(), ContentMD5: hash}, nil
	}})
	defer senderManager.Close()
	member := Member{UserID: recipient.UserID, NickName: recipient.Name}
	if _, err = senderManager.Enqueue(member, []string{path}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(35 * time.Second)
	var job Outgoing
	for {
		_, store, _ := senderManager.current()
		for _, value := range store.snapshot().Outgoing {
			job = value
		}
		if job.State == "sent" {
			break
		}
		if job.State == "failed" {
			t.Fatal("真实文件投递失败", job.Error)
		}
		if time.Now().After(deadline) {
			t.Fatal("真实投递超时", job.State, job.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}
	page, err := NewClient(base, sender.Token).History(ctx, "sent", "", "交付清单")
	if err != nil || len(page.Items) != 1 {
		t.Fatal("真实发出历史不可查询", err)
	}
	row := page.Items[0]
	if row.SenderID != sender.UserID || row.RecipientID != recipient.UserID {
		t.Fatal("真实投递双方身份不正确")
	}
	if _, err = NewClient(base, sender.Token).Download(ctx, row.DeliveryID); err == nil {
		t.Fatal("发送人获得了仅接收人的下载能力")
	}
	if _, err = NewClient(base, sessions[2].Token).Download(ctx, row.DeliveryID); err == nil {
		t.Fatal("旁观成员越权下载")
	}
	recipientDirectory := filepath.Join(root, "recipient-files")
	os.MkdirAll(recipientDirectory, 0o700)
	if err = os.WriteFile(filepath.Join(recipientDirectory, row.FileName), []byte("已存在的用户文件"), 0o600); err != nil {
		t.Fatal(err)
	}
	receiver := NewManager(ctx, Options{Directory: filepath.Join(root, "recipient"), Defaults: Settings{SaveDir: recipientDirectory, ReceiveMode: "ask", Shortcut: "Ctrl"}, Current: func() Session { return recipient }})
	defer receiver.Close()
	inbox, err := receiver.Inbox()
	if err != nil || len(inbox) != 1 || inbox[0].ReceiveMode != "" {
		t.Fatal("首次接收没有等待成员选择", err)
	}
	if inbox[0].LocalPath != "" {
		t.Fatal("未确认的首次接收已经保存")
	}
	if err = receiver.SetPreference(sender.UserID, "manual"); err != nil {
		t.Fatal(err)
	}
	saved, err := receiver.Download(row.DeliveryID)
	if err != nil {
		t.Fatal("真实下载失败", err)
	}
	body, err := os.ReadFile(saved.LocalPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	expected := sha256.Sum256(content)
	if sum != expected || filepath.Base(saved.LocalPath) == row.FileName {
		t.Fatal("正文核验或同名文件保护失败")
	}
	old, _ := os.ReadFile(filepath.Join(recipientDirectory, row.FileName))
	if string(old) != "已存在的用户文件" {
		t.Fatal("下载覆盖了已有文件")
	}
	received, err := NewClient(base, recipient.Token).History(ctx, "received", "", "交付清单")
	if err != nil || len(received.Items) != 1 || received.Items[0].State != "downloaded" {
		t.Fatal("真实收到历史未记录完成", err)
	}
	if _, err = NewClient(base, sender.Token).Action(ctx, row.DeliveryID, "revoke"); err != nil {
		t.Fatal("撤回失败", err)
	}
	if _, err = NewClient(base, recipient.Token).Download(ctx, row.DeliveryID); err == nil {
		t.Fatal("撤回后仍签发下载地址")
	}
	if err = receiver.SetPreference(sender.UserID, "blocked"); err != nil {
		t.Fatal(err)
	}
	request, _ := randomID()
	batch, _ := randomID()
	retry := job
	retry.RequestID = request
	retry.BatchID = batch
	if _, err = NewClient(base, sender.Token).Send(ctx, retry); err == nil {
		t.Fatal("暂停接收的成员仍收到新投递")
	}
	proof := map[string]any{"source": "本任务独立控制面 + PostgreSQL + Redis + RustFS", "senderId": sender.UserID, "recipientId": recipient.UserID, "deliveryId": row.DeliveryID, "bytes": len(content), "sha256": hex.EncodeToString(sum[:]), "firstConfirmation": true, "sameNamePreserved": true, "history": true, "foreignDownloadDenied": true, "revoke": true, "blockedSender": true}
	if output := os.Getenv("EASYSHARE_DELIVERY_LIVE_OUTPUT"); output != "" {
		data, _ := json.MarshalIndent(proof, "", "  ")
		if err = os.WriteFile(output, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("真实投递、首次确认、正文 SHA256、同名保护、收发历史、越权拒绝、撤回和暂停接收均通过")
}
