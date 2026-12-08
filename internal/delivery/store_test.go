package delivery

import (
	"bytes"
	"os"
	"testing"
)

func TestStoreIsolatesAccountsAndNeverStoresTokens(t *testing.T) {
	directory := t.TempDir()
	first := Session{BaseURL: "https://company.test", UserID: "71", Token: "secret-account-token"}
	store, err := OpenStore(directory, first, Settings{ReceiveMode: "ask", SaveDir: directory, Shortcut: "Ctrl"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.update(func(state *localState) {
		state.Records["one"] = Record{DeliveryID: "one", FileName: "私有文件.pdf"}
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(store.path)
	if bytes.Contains(data, []byte(first.Token)) {
		t.Fatal("令牌进入本机收发历史")
	}
	for _, other := range []Session{{BaseURL: first.BaseURL, UserID: "72"}, {BaseURL: "https://other.test", UserID: "71"}} {
		next, err := OpenStore(directory, other, Settings{})
		if err != nil {
			t.Fatal(err)
		}
		if len(next.snapshot().Records) != 0 || next.path == store.path {
			t.Fatal("换号或换公司读到了旧历史")
		}
	}
}
func TestRestartPreservesSavedFilesAndRequeuesInterruptedUploads(t *testing.T) {
	directory := t.TempDir()
	session := Session{BaseURL: "https://company.test", UserID: "71"}
	store, _ := OpenStore(directory, session, Settings{})
	store.update(func(state *localState) {
		state.Records["download"] = Record{LocalState: "downloading"}
		state.Records["saved"] = Record{LocalState: "saved", LocalPath: "完整文件.pdf"}
		state.Outgoing["send"] = Outgoing{State: "uploading", Source: &Source{FileID: "2110952103974817794", Version: 3}}
	})
	restored, err := OpenStore(directory, session, Settings{})
	if err != nil {
		t.Fatal(err)
	}
	state := restored.snapshot()
	if state.Records["download"].LocalState != "interrupted" || state.Records["saved"].LocalPath != "完整文件.pdf" {
		t.Fatal("重启后下载状态丢失或半截被当作完成")
	}
	if state.Outgoing["send"].State != "queued" || state.Outgoing["send"].Source.FileID != "2110952103974817794" {
		t.Fatal("重启后丢失已上传文件身份")
	}
}
func TestSaveFailureDoesNotChangeVisiblePreferences(t *testing.T) {
	directory := t.TempDir()
	store, _ := OpenStore(directory, Session{BaseURL: "https://company.test", UserID: "71"}, Settings{ReceiveMode: "ask"})
	if err := os.MkdirAll(store.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.update(func(state *localState) { state.Settings.ReceiveMode = "auto" }); err == nil {
		t.Fatal("磁盘拒绝仍报告设置成功")
	}
	if store.snapshot().Settings.ReceiveMode != "ask" {
		t.Fatal("保存失败修改了内存偏好")
	}
}
func TestDragGestureDoesNotInterceptSelectionAndSupportsLateModifier(t *testing.T) {
	var gesture DragGesture
	show, _ := gesture.Step(true, true, false, 50, 50, 8)
	if show {
		t.Fatal("Ctrl 多选点击就展开了圆环")
	}
	show, _ = gesture.Step(true, true, false, 52, 52, 8)
	if show {
		t.Fatal("未达到拖动阈值")
	}
	show, _ = gesture.Step(true, true, false, 60, 60, 8)
	if !show {
		t.Fatal("按键拖动没有触发")
	}
	_, hide := gesture.Step(true, true, true, 70, 70, 8)
	if !hide {
		t.Fatal("Esc 未关闭")
	}
	show, _ = gesture.Step(true, true, false, 80, 80, 8)
	if show {
		t.Fatal("取消后同一次拖动重新展开")
	}
	gesture.Step(false, false, false, 80, 80, 8)
	gesture.Step(true, false, false, 80, 80, 8)
	show, _ = gesture.Step(true, true, false, 100, 100, 8)
	if !show {
		t.Fatal("拖动后按住修饰键无法触发")
	}
}
