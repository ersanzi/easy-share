//go:build windows

package desktopapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/delivery"
	"easyshare/internal/winui"
	"golang.org/x/sys/windows"
)

// 此验收需要真实 OS 文件拖放。只使用独立活栈会话，不调用 Startup 或改用户 Shell 入口。
func TestNativeMemberRingFileDrop(t *testing.T) {
	access := os.Getenv("EASYSHARE_MEMBER_NATIVE_FIXTURE")
	if access == "" {
		t.Skip("需要本任务私有会话与真实桌面文件拖放")
	}
	access = testRepositoryPath(t, access)
	var fixture struct {
		Sessions []delivery.Session `json:"sessions"`
	}
	data, err := os.ReadFile(access)
	if err != nil || json.Unmarshal(data, &fixture) != nil || len(fixture.Sessions) != 3 {
		t.Fatal("原生验收会话不可用")
	}
	sender, recipient := fixture.Sessions[0], fixture.Sessions[2]
	if sender.BaseURL != "http://127.0.0.1:36091" {
		t.Fatal("原生验收仅允许本任务独立活栈")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	session, err := account.New(sender.BaseURL).SessionInfo(ctx, sender.Token)
	if err != nil {
		t.Fatal("原生验收身份无法验证", err)
	}
	root := filepath.Join(filepath.Dir(access), "native")
	sourceDir := filepath.Join(root, "source")
	if err = os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fileName := "原生拖拽验收-" + time.Now().Format("150405") + ".txt"
	body := []byte("EasyShare 本任务生成的原生拖拽文件，校验 OS 文件路径与定向接收。\n")
	if err = os.WriteFile(filepath.Join(sourceDir, fileName), body, 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.ctx = ctx
	a.configPath = filepath.Join(root, "config.json")
	a.config = config.Config{PlatformBaseURL: sender.BaseURL, ReceiveDir: filepath.Join(root, "received")}
	a.accountSession = session
	a.features = account.AllFeatures()
	m := a.deliveryManager()
	settings, _ := m.Settings()
	settings.Notifications = false
	settings.Sound = false
	settings.QuickSend = true
	settings.Shortcut = "Ctrl"
	if err = m.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	startPanelServer(a)
	defer a.panelListener.Close()
	hostCtx, hostCancel := context.WithCancel(ctx)
	member := delivery.Member{UserID: recipient.UserID, UserName: "native-receiver", NickName: "原生验收接收者"}
	h := &memberQuickHost{a: a, ctx: hostCtx, cancel: hostCancel, done: make(chan struct{}), settings: settings, cacheSession: a.memberSession(), members: []delivery.Member{member}}
	memberQuickMu.Lock()
	memberQuickHosts[a] = h
	memberQuickMu.Unlock()
	defer a.stopMemberDelivery()
	ready := make(chan struct{}, 1)
	go h.runWithReady(func() {
		h.activeSession = a.memberSession()
		h.activeMembers = []delivery.Member{member}
		if os.Getenv("EASYSHARE_MEMBER_NATIVE_EMBEDDED_SOURCE") == "1" {
			if _, err := nativeDropFixture(h, filepath.Join(sourceDir, fileName)); err != nil {
				a.reportError("创建原生验收窗口", err)
			}
			select {
			case ready <- struct{}{}:
			default:
			}
			return
		}
		point := winui.Point{X: 980, Y: 380}
		if raw := os.Getenv("EASYSHARE_MEMBER_NATIVE_SOURCE_WINDOW"); raw != "" {
			owner, parseErr := strconv.ParseUint(raw, 10, 64)
			valid, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("IsWindow").Call(uintptr(owner))
			if parseErr == nil && valid != 0 {
				rect := winui.GetWindowRect(uintptr(owner))
				point = winui.Point{X: rect.Left + rect.Width()/2, Y: rect.Top + rect.Height()/2}
				// 验收时归属到来源窗口，使桌面工具能够观察相关的非激活工具表面。
				windows.NewLazySystemDLL("user32.dll").NewProc("SetWindowLongPtrW").Call(h.hwnd.Load(), ^uintptr(7), uintptr(owner))
			}
		}
		h.show(point, []delivery.Member{member})
		select {
		case ready <- struct{}{}:
		default:
		}
	})
	select {
	case <-ready:
	case <-h.done:
		a.errorLock.Lock()
		failure := a.lastError
		a.errorLock.Unlock()
		t.Fatal("原生接收窗口启动失败", failure)
	case <-hostCtx.Done():
		t.Fatal("原生 WebView2 未就绪")
	}
	t.Log("原生圆环已就绪；将本任务 source 目录中的验收文件拖到「原生验收接收者」头像")
	var sent delivery.Record
	for sent.DeliveryID == "" {
		page, queryErr := m.History("sent", "", fileName)
		if queryErr == nil && len(page.Items) > 0 {
			sent = page.Items[0]
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("真实文件拖放未完成")
		case <-time.After(time.Second):
		}
	}
	if sent.RecipientID != recipient.UserID || sent.FileName != fileName {
		t.Fatal("原生投递的收件人或文件错误")
	}
	receiver := delivery.NewManager(ctx, delivery.Options{Directory: filepath.Join(root, "receiver"), Defaults: delivery.Settings{ReceiveMode: "ask", SaveDir: filepath.Join(root, "receiver", "downloads"), Shortcut: "Ctrl"}, Current: func() delivery.Session { return recipient }})
	defer receiver.Close()
	if _, err = receiver.Inbox(); err != nil {
		t.Fatal(err)
	}
	saved, err := receiver.Download(sent.DeliveryID)
	if err != nil {
		t.Fatal("原生投递接收失败", err)
	}
	received, err := os.ReadFile(saved.LocalPath)
	expected := sha256.Sum256(body)
	actual := sha256.Sum256(received)
	if err != nil || actual != expected {
		t.Fatal("OS 拖放的真实正文不一致")
	}
	proof := map[string]any{"source": "真实 Windows OLE IDropTarget/CF_HDROP + 产品 WebView2 头像 + 任务独立控制面", "fileName": fileName, "deliveryId": sent.DeliveryID, "recipientId": recipient.UserID, "sha256": hex.EncodeToString(actual[:]), "downloaded": true, "gesture": "窗口程序化展开，OS 文件拖放由桌面工具执行；修饰键另由手势用例验证"}
	proofData, _ := json.MarshalIndent(proof, "", "  ")
	if err = os.WriteFile(testRepositoryPath(t, "build", "diag", "member-delivery-live", "native-proof.json"), proofData, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("原生 OS 文件路径、指定成员投递、真实下载与 SHA256 均通过")
}
