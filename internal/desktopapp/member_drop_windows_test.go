//go:build windows

package desktopapp

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"easyshare/internal/account"
	"easyshare/internal/delivery"
	"easyshare/internal/winui"
	"golang.org/x/sys/windows"
)

func TestMemberOleReferencesKeepNativeHeaderAlive(t *testing.T) {
	address, _, _ := memberOle.NewProc("CoTaskMemAlloc").Call(unsafe.Sizeof(uintptr(0)))
	if address == 0 {
		t.Fatal("无法分配原生 COM 头")
	}
	target := &memberOleTarget{raw: address}
	target.refs.Store(2) // 窗口与系统各保有一份。
	memberOleTargets.Store(address, target)
	if count := releaseMemberOleTarget(address); count != 1 || lookupMemberOleTarget(address) != target {
		t.Fatal("系统仍保有引用时原生对象被提前释放")
	}
	if count := releaseMemberOleTarget(address); count != 0 || lookupMemberOleTarget(address) != nil {
		t.Fatal("最后一次 Release 没有清理地址登记")
	}
	if count := releaseMemberOleTarget(address); count != 0 {
		t.Fatal("已关闭对象发生重复释放")
	}
}

func TestMemberNativeTargetRejectsStaleIdentity(t *testing.T) {
	a := NewApp()
	a.config.PlatformBaseURL = "https://account.test"
	a.accountSession = &account.Session{Token: "ticket", User: account.User{UserID: "sender"}}
	a.features = account.AllFeatures()
	h := &memberQuickHost{a: a, visible: true, nonce: 7, renderedNonce: 7, activeSession: a.memberSession()}
	target := &memberOleTarget{host: h, nonce: 7, member: delivery.Member{UserID: "receiver"}}
	if !target.current() {
		t.Fatal("当前有效的成员目标被拒绝")
	}
	for _, invalidate := range []func(){
		func() { h.visible = false },
		func() { h.nonce++ },
		func() { h.renderedNonce-- },
		func() { h.renderedPage = 1 },
		func() { a.accountSession.User.UserID = "other" },
		func() { a.accountSession.Token = "renewed" },
		func() { a.accountSession.ExpiresAt = time.Now().Add(-time.Second) },
		func() { a.features.Drive = false },
		func() { a.config.PlatformBaseURL = "https://another-account.test" },
	} {
		invalidate()
		if target.current() {
			t.Fatal("取消、换号、续期、过期或撤权后仍接受旧拖动")
		}
		h.visible, h.nonce = true, 7
		h.renderedNonce, h.renderedPage = 7, 0
		a.accountSession = &account.Session{Token: "ticket", User: account.User{UserID: "sender"}}
		a.config.PlatformBaseURL = "https://account.test"
		a.features = account.AllFeatures()
	}
}

func TestMemberOleUsesRealShellFileIdentity(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := winui.InitCOMForUIThread(); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	path := filepath.Join(t.TempDir(), "原生投递.txt")
	if err := os.WriteFile(path, []byte("native member identity"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sourcePath := range nativeShellSourcePaths(t, path) {
		func() {
			object, err := nativeShellDataObject(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			defer releaseNativeShellData(object)
			paths, err := memberOleFilePaths(object)
			if err != nil || len(paths) != 1 {
				t.Fatalf("原生接收入口没有读取真实 Shell 文件身份：来源=%q，实际=%q，错误=%v", sourcePath, paths, err)
			}
			wantFile, wantErr := os.Stat(sourcePath)
			gotFile, gotErr := os.Stat(paths[0])
			if wantErr != nil || gotErr != nil || !os.SameFile(wantFile, gotFile) {
				t.Fatalf("原生接收入口引用了不同文件：来源=%q，实际=%q，错误=%v/%v", sourcePath, paths[0], wantErr, gotErr)
			}
		}()
	}
	if paths, err := memberOleFilePaths(0); err == nil || len(paths) != 0 {
		t.Fatal("非文件对象被当作本机文件")
	}
}

func TestMemberNativeTargetLayoutKeepsPagedIdentityAndScale(t *testing.T) {
	members := make([]delivery.Member, 7)
	for i := range members {
		members[i].UserID = string(rune('a' + i))
	}
	bounds := winui.Rect{Left: 180, Top: 0, Right: 560, Bottom: 380}
	first := memberTargetLayouts(members, 0, bounds)
	last := memberTargetLayouts(members, 1, bounds)
	if len(first) != 6 || len(last) != 1 || last[0].member.UserID != "g" || last[0].left != 328 || last[0].top != 37 {
		t.Fatal("命中区没有跟随实际页面成员或 WebView 边界", first, last)
	}
	wrapped := memberTargetLayouts(members, 2, bounds)
	if len(wrapped) != 6 || wrapped[0].member.UserID != "a" {
		t.Fatal("分页回绕改变了成员身份")
	}
	scaled := memberTargetLayouts(members[6:], 0, winui.Rect{Right: 760, Bottom: 760})
	if scaled[0].left != 296 || scaled[0].top != 74 || scaled[0].width != 168 || scaled[0].height != 160 {
		t.Fatal("高 DPI 命中区偏离头像", scaled)
	}
	if len(memberTargetLayouts(nil, 0, bounds)) != 0 {
		t.Fatal("无成员时仍生成文件接收目标")
	}
}
