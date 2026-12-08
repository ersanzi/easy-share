//go:build windows && production

package desktopapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/delivery"
	"easyshare/internal/desktop"
	"easyshare/internal/winui"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

// 真实 Wails 收件窗口，复用产品 Vue 与绑定；不调用 Startup、托盘或任何 Shell 挂载。
func TestNativeMemberReceiveWindow(t *testing.T) {
	accessPath := os.Getenv("EASYSHARE_MEMBER_RECEIVE_FIXTURE")
	if accessPath == "" {
		t.Skip("需要本任务私有活栈和明确恢复的隔离窗口验收")
	}
	accessPath = testRepositoryPath(t, accessPath)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := winui.InitCOMForUIThread(); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	var access struct {
		Admin    delivery.Session
		Sessions []delivery.Session
	}
	data, err := os.ReadFile(accessPath)
	if err != nil || json.Unmarshal(data, &access) != nil || len(access.Sessions) != 3 || access.Admin.BaseURL != "http://127.0.0.1:36091" {
		t.Fatal("原生收件验收会话不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	control := account.New(access.Admin.BaseURL)
	departments, err := control.ListDepts(ctx, access.Admin.Token)
	if err != nil || len(departments) == 0 {
		t.Fatal("独立部门不可用", err)
	}
	passwordBytes := make([]byte, 12)
	if _, err = rand.Read(passwordBytes); err != nil {
		t.Fatal(err)
	}
	name := "receipt_" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	password := hex.EncodeToString(passwordBytes)
	if err = control.CreateUser(ctx, access.Admin.Token, account.NewUser{UserName: name, NickName: "原生收件验收", Password: password, DeptID: departments[0].DeptID}); err != nil {
		t.Fatal("创建独立接收成员失败", err)
	}
	identity, err := control.Login(ctx, name, password)
	if err != nil {
		t.Fatal("独立接收成员登录失败", err)
	}
	if err = control.AdminSavePermissions(ctx, access.Admin.Token, account.FeatureFlags{UserID: identity.User.UserID, Drive: true, Knowledge: true}); err != nil {
		t.Fatal(err)
	}
	if err = control.SetPersonalQuota(ctx, access.Admin.Token, identity.User.UserID, 1024*1024*1024); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(filepath.Dir(accessPath), "native-receive", name)
	if err = os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	recipient := delivery.Session{BaseURL: access.Admin.BaseURL, UserID: identity.User.UserID, Token: identity.Token, Name: identity.User.NickName}
	receiver := memberLiveApp(t, ctx, recipient, filepath.Join(root, "receiver"))
	sender := memberLiveApp(t, ctx, access.Sessions[0], filepath.Join(root, "sender"))
	// 活栈保留此前运行记录；唯一名称防止轮询把旧收件人的同名投递误当成本次文件。
	suffix := strconv.FormatInt(time.Now().UnixMilli(), 10)
	firstName, secondName := "首次接收验收-"+suffix+".txt", "后续自动接收验收-"+suffix+".txt"
	firstBody, secondBody := []byte("首个文件：通过真实 Wails 首次收件选择下载。\n"), []byte("第二个文件：沿用自动下载偏好，无需再次选择。\n")
	for filename, body := range map[string][]byte{firstName: firstBody, secondName: secondBody} {
		if err = os.WriteFile(filepath.Join(root, filename), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	member := delivery.Member{UserID: recipient.UserID, NickName: recipient.Name}
	if _, err = sender.MemberSend(member, []string{filepath.Join(root, firstName)}); err != nil {
		t.Fatal(err)
	}
	first := waitMemberSent(t, ctx, sender, firstName)
	client, value := nativeReceiveCore(t, ctx, root, access.Admin.BaseURL)
	receiver.client = client
	receiver.config = value
	if err = config.Save(receiver.configPath, value); err != nil {
		t.Fatal("保存隔离桌面配置失败", err)
	}
	ready := make(chan struct{})
	proofReady := make(chan map[string]any, 1)
	go func() {
		select {
		case <-ready:
		case <-ctx.Done():
			return
		}
		waitSaved := func(id string, expected []byte) bool {
			for ctx.Err() == nil {
				row, err := receiver.deliveryManager().LocalRecord(id)
				if err == nil && row.LocalState == "downloaded" {
					body, readErr := os.ReadFile(row.LocalPath)
					return readErr == nil && sha256.Sum256(body) == sha256.Sum256(expected)
				}
				select {
				case <-ctx.Done():
					return false
				case <-time.After(200 * time.Millisecond):
				}
			}
			return false
		}
		if !waitSaved(first.DeliveryID, firstBody) {
			fmt.Println("原生收件验收：首个文件未完成本机内容核验")
			return
		}
		fmt.Println("原生收件验收：首个文件内容通过，正在核对接收偏好")
		preferences, err := receiver.MemberPreferences()
		automatic := false
		for _, preference := range preferences {
			automatic = automatic || preference.SenderID == access.Sessions[0].UserID && preference.Mode == "auto"
		}
		if err != nil || !automatic {
			fmt.Println("原生收件验收：自动接收偏好未保存", err)
			return
		}
		if _, err = sender.MemberSend(member, []string{filepath.Join(root, secondName)}); err != nil {
			return
		}
		second := waitMemberSent(t, ctx, sender, secondName)
		fmt.Println("原生收件验收：第二个文件已投递，等待自动保存")
		if !waitSaved(second.DeliveryID, secondBody) {
			return
		}
		proof := map[string]any{"source": "真实 Wails + 产品 Vue/Go 绑定 + 独立 Core/控制面/RustFS", "recipientId": recipient.UserID, "firstDelivery": first.DeliveryID, "secondDelivery": second.DeliveryID, "firstChoicePersisted": true, "laterAutomaticDownload": true, "bothContentsVerified": true, "notificationsInitialized": receiver.ensureMemberNotifications(), "shellIntegration": false}
		proofReady <- proof
		fmt.Println("原生收件验收：首次选择和后续自动下载已通过，可检查通知与历史；窗口将在期限内关闭")
	}()
	err = wails.Run(&options.App{
		Title: "EasyShare 成员收件验收", Width: 1180, Height: 780, MinWidth: 860, MinHeight: 640,
		Frameless: true, BackgroundColour: &options.RGBA{R: 233, G: 237, B: 243, A: 1},
		AssetServer: &assetserver.Options{Assets: os.DirFS(testRepositoryPath(t, "frontend", "dist"))},
		OnStartup: func(frontendCtx context.Context) {
			receiver.ctx = frontendCtx
			close(receiver.pluginReady)
			receiver.ensureMemberNotifications()
			settings, _ := receiver.MemberSettings()
			settings.QuickSend = false
			_ = receiver.MemberSaveSettings(settings)
			receiver.deliveryManager().Wake()
			go func() { <-ctx.Done(); wailsruntime.Quit(frontendCtx) }()
		},
		OnDomReady: func(context.Context) {
			close(ready)
			fmt.Println("原生收件窗口已就绪：请选择自动下载并保存选择")
		},
		OnShutdown: func(context.Context) { cancel(); receiver.stopMemberDelivery(); receiver.stopMemberNotifications() },
		Bind:       []interface{}{receiver},
	})
	if err != nil {
		t.Fatal("真实 Wails 窗口失败", err)
	}
	select {
	case proof := <-proofReady:
		encoded, _ := json.MarshalIndent(proof, "", "  ")
		if err = os.WriteFile(testRepositoryPath(t, "build", "diag", "member-delivery-live", "native-receive-proof.json"), encoded, 0o600); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("原生收件选择与后续自动下载未完成")
	}
}

func nativeReceiveCore(t *testing.T, ctx context.Context, root, base string) (*desktop.Client, config.Config) {
	t.Helper()
	binary := os.Getenv("EASYSHARE_MEMBER_RECEIVE_CORE")
	if binary == "" {
		t.Fatal("请先编译本任务隔离 Core")
	}
	binary = testRepositoryPath(t, binary)
	port := func() int {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		value := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		return value
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(secret)
	value := config.Config{DeviceID: "member-receive-proof", DeviceName: "成员收件验收", APIHost: "127.0.0.1", APIPort: port(), APIToken: token, MCPToken: token, DiscoveryPort: port(), TransferPort: port(), WebDAVPort: port(), WebDAVUsername: "proof", WebDAVPassword: token, ReceiveDir: filepath.Join(root, "receiver", "downloads"), WebDAVRoot: filepath.Join(root, "shared"), PlatformBaseURL: base}
	path := filepath.Join(root, "core", "config.json")
	if err := config.Save(path, value); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "-config", path)
	command.Dir = root
	command.Env = append(os.Environ(), "LOCALAPPDATA="+root)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	client := desktop.NewClient("http://127.0.0.1:"+strconv.Itoa(value.APIPort), token)
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = client.Action(shutdown, "/api/shutdown")
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = command.Process.Kill()
			<-done
		}
	})
	deadline := time.Now().Add(12 * time.Second)
	for {
		if _, err := client.Snapshot(ctx); err == nil {
			return client, value
		}
		if time.Now().After(deadline) {
			t.Fatal("隔离 Core 未就绪")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
