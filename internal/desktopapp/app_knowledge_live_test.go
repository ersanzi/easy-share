//go:build windows

package desktopapp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/delivery"
	"easyshare/internal/desktop"
	"easyshare/internal/knowledge"
)

// 真知识服务、控制面与真实 Core 进程共用一张账号票据；不启动桌面 Shell 集成。
func TestLiveKnowledgeSSOSurvivesCoreRestart(t *testing.T) {
	base := os.Getenv("EASYSHARE_KNOWLEDGE_LIVE_BASE")
	if base == "" {
		t.Skip("需要本任务独立知识服务和控制面")
	}
	if base != "http://127.0.0.1:36102" {
		t.Fatal("只允许本任务独立知识服务")
	}
	accessPath := testRepositoryPath(t, os.Getenv("EASYSHARE_KNOWLEDGE_LIVE_ACCESS"))
	var access struct {
		Sessions []delivery.Session `json:"sessions"`
		Admin    delivery.Session   `json:"admin"`
	}
	data, err := os.ReadFile(accessPath)
	if err != nil || json.Unmarshal(data, &access) != nil || len(access.Sessions) != 3 || access.Admin.BaseURL != "http://127.0.0.1:36091" {
		t.Fatal("独立知识验收会话不可用")
	}
	coreBinary, err := filepath.Abs(testRepositoryPath(t, os.Getenv("EASYSHARE_KNOWLEDGE_LIVE_CORE")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(coreBinary); err != nil {
		t.Fatal("请先编译本任务 Core 验收产物")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	accounts := account.New(access.Admin.BaseURL)
	previous, err := accounts.ServiceConfig(ctx, access.Admin.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err = accounts.SetServiceConfig(ctx, access.Admin.Token, base); err != nil {
		t.Fatal(err)
	}
	defer accounts.SetServiceConfig(context.Background(), access.Admin.Token, previous.KnowledgeURL)
	owner, err := accounts.SessionInfo(ctx, access.Sessions[0].Token)
	if err != nil {
		t.Fatal("客户端票据无法验证", err)
	}
	root := filepath.Join(filepath.Dir(accessPath), "core-sso")
	if err = os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	freePort := func() int {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		return port
	}
	secretBytes := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, secretBytes); err != nil {
		t.Fatal(err)
	}
	secret := hex.EncodeToString(secretBytes)
	value := config.Config{DeviceID: "member-knowledge-proof", DeviceName: "知识登录验收", APIHost: "127.0.0.1", APIPort: freePort(), APIToken: secret, MCPToken: secret, DiscoveryPort: freePort(), TransferPort: freePort(), WebDAVPort: freePort(), WebDAVUsername: "proof", WebDAVPassword: secret, ReceiveDir: filepath.Join(root, "received"), WebDAVRoot: filepath.Join(root, "shared"), PlatformBaseURL: access.Admin.BaseURL}
	configPath := filepath.Join(root, "config.json")
	if err = config.Save(configPath, value); err != nil {
		t.Fatal(err)
	}
	// 模拟服务迁移后遗留的有效 SSO 本地会话；当前账号和令牌仍然相同。
	if err = knowledge.NewStore(filepath.Join(root, "knowledge.json")).Save(knowledge.Session{
		ServerURL: "http://127.0.0.1:36092", Token: owner.Token, Username: owner.User.UserName, Mode: knowledge.ModeSSO,
	}); err != nil {
		t.Fatal("写入旧知识服务验收会话失败", err)
	}
	client := desktop.NewClient("http://127.0.0.1:"+strconv.Itoa(value.APIPort), secret)
	var process *exec.Cmd
	var done chan error
	start := func() {
		command := exec.Command(coreBinary, "-config", configPath)
		command.Dir = root
		command.Env = append(os.Environ(), "LOCALAPPDATA="+root)
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := command.Start(); err != nil {
			t.Fatal("独立 Core 启动失败", err)
		}
		process = command
		done = make(chan error, 1)
		go func() { done <- command.Wait() }()
		deadline := time.Now().Add(12 * time.Second)
		for {
			if _, err := client.KnowledgeStatus(ctx); err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("独立 Core 未就绪")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	stop := func() {
		if process == nil {
			return
		}
		shutdown, finish := context.WithTimeout(context.Background(), 4*time.Second)
		_ = client.Action(shutdown, "/api/shutdown")
		finish()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = process.Process.Kill()
			<-done
		}
		process = nil
	}
	defer stop()
	start()
	a := NewApp()
	a.ctx = ctx
	a.config = value
	a.configPath = configPath
	a.client = client
	a.accountSession = owner
	a.features = account.AllFeatures()
	status, err := a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || status.Mode != knowledge.ModeSSO || status.Username != owner.User.UserName || status.ServerURL != base {
		t.Fatalf("客户端登录后未自动连接知识：%+v / %v", status, err)
	}
	if _, err = a.KnowledgeDocuments(20); err != nil {
		t.Fatal("真实知识鉴权拒绝客户端票据", err)
	}
	stop()
	start()
	status, err = a.KnowledgeStatus()
	if err != nil || !status.LoggedIn {
		t.Fatal("Core 重启后需要二次登录", err)
	}
	if _, err = a.KnowledgeDocuments(20); err != nil {
		t.Fatal("Core 重启后知识请求失败", err)
	}
	if err = client.KnowledgeLogout(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || status.Username != owner.User.UserName {
		t.Fatal("知识票据缺失后未复用桌面账号恢复", err)
	}
	if _, err = a.KnowledgeDocuments(20); err != nil {
		t.Fatal("恢复后的知识票据无效", err)
	}
	proof := map[string]any{"source": "真实控制面 + FastAPI AUTH_ENABLED + 独立 Core 双进程", "controlPlane": access.Admin.BaseURL, "knowledge": base, "subjectId": owner.User.UserID, "mode": status.Mode, "initialSSO": true, "registeredAddressRecovery": true, "coreRestart": true, "missingSessionRecovery": true, "protectedDocumentRead": true, "secondPassword": false}
	proofData, _ := json.MarshalIndent(proof, "", "  ")
	if err = os.WriteFile(testRepositoryPath(t, "build", "diag", "member-delivery-live", "knowledge-proof.json"), proofData, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("真实客户端票据自动衔接知识，Core 重启和知识票据丢失后恢复，未输入第二次口令")
}
