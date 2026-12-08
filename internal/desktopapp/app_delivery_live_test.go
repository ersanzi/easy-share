//go:build windows

package desktopapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/delivery"
)

func memberLiveApp(t *testing.T, ctx context.Context, session delivery.Session, directory string) *App {
	t.Helper()
	if session.BaseURL != "http://127.0.0.1:36091" {
		t.Fatal("成员验收仅允许本任务独立控制面")
	}
	client := account.New(session.BaseURL)
	identity, err := client.SessionInfo(ctx, session.Token)
	if err != nil {
		t.Fatal("独立成员身份验证失败", err)
	}
	permission, err := client.MyPermission(ctx, session.Token)
	if err != nil || permission == nil || !permission.Drive {
		t.Fatal("独立成员没有文件收发权限", err)
	}
	a := NewApp()
	a.ctx = ctx
	a.configPath = filepath.Join(directory, "config.json")
	a.config = config.Config{PlatformBaseURL: session.BaseURL, ReceiveDir: filepath.Join(directory, "downloads")}
	a.accountSession = identity
	a.features = permission.FeatureFlags
	t.Cleanup(a.stopMemberDelivery)
	return a
}

func waitMemberSent(t *testing.T, ctx context.Context, a *App, name string) delivery.Record {
	t.Helper()
	for {
		page, err := a.MemberHistory("sent", "", name)
		if err == nil && len(page.Items) > 0 {
			return page.Items[0]
		}
		for _, job := range page.Outgoing {
			if job.FileName == name && job.State == "failed" {
				t.Fatal("独立文件投递失败", job.Error)
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("独立文件未在期限内投递", err)
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// 通过真实上传下载核验打开入口；只检查被交给文件管理器的路径，不操作用户 Explorer。
func TestLiveMemberLocalFileIdentity(t *testing.T) {
	accessPath := os.Getenv("EASYSHARE_MEMBER_LOCAL_FILE_ACCESS")
	if accessPath == "" {
		t.Skip("需要本任务独立控制面与对象存储")
	}
	accessPath = testRepositoryPath(t, accessPath)
	var access struct{ Sessions []delivery.Session }
	data, err := os.ReadFile(accessPath)
	if err != nil || json.Unmarshal(data, &access) != nil || len(access.Sessions) != 3 {
		t.Fatal("成员文件验收会话不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root := t.TempDir()
	sender := memberLiveApp(t, ctx, access.Sessions[0], filepath.Join(root, "sender"))
	receiver := memberLiveApp(t, ctx, access.Sessions[2], filepath.Join(root, "receiver"))
	settings, err := receiver.MemberSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Sound, settings.Notifications, settings.QuickSend = false, false, false
	if err = receiver.MemberSaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	name := "成员文件位置验收-" + time.Now().Format("150405.000") + ".txt"
	content := []byte("真实下载文件的打开入口必须按投递身份核验，不依赖普通任务路径。\n")
	path := filepath.Join(root, name)
	if err = os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = sender.MemberSend(delivery.Member{UserID: access.Sessions[2].UserID, NickName: "独立接收成员"}, []string{path}); err != nil {
		t.Fatal(err)
	}
	row := waitMemberSent(t, ctx, sender, name)
	if _, err = receiver.MemberInbox(); err != nil {
		t.Fatal(err)
	}
	saved, err := receiver.MemberDownload(row.DeliveryID)
	if err != nil {
		t.Fatal("真实成员文件未保存", err)
	}
	var opened string
	if err = receiver.openMemberLocal(row.DeliveryID, func(path string) error { opened = path; return nil }); err != nil || opened != saved.LocalPath {
		t.Fatal("已下载的成员文件仍被普通任务路径授权挡住", err)
	}
	body, err := os.ReadFile(opened)
	expected, actual := sha256.Sum256(content), sha256.Sum256(body)
	if err != nil || actual != expected {
		t.Fatal("打开入口指向错误正文", err)
	}
	opened = ""
	if err = receiver.openMemberLocal(path, func(path string) error { opened = path; return nil }); err == nil || opened != "" {
		t.Fatal("直接传路径能绕过投递身份核验")
	}
	receiver.accountMu.Lock()
	receiver.accountSession = sender.accountSession
	receiver.accountMu.Unlock()
	if err = receiver.openMemberLocal(row.DeliveryID, func(path string) error { opened = path; return nil }); err == nil || opened != "" {
		t.Fatal("换号后仍能打开旧成员下载文件")
	}
	proof, _ := json.MarshalIndent(map[string]any{"source": "真实控制面 + RustFS + 桌面成员打开入口", "deliveryId": row.DeliveryID, "sha256": hex.EncodeToString(actual[:]), "ownedPath": true, "arbitraryPathDenied": true, "accountSwitchDenied": true, "coreTaskPathRequired": false}, "", "  ")
	if err = os.WriteFile(testRepositoryPath(t, "build", "diag", "member-delivery-live", "local-file-proof.json"), proof, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("真实下载文件可按投递定位；任意路径与换号后的旧文件均被拒绝")
}
