//go:build windows

package desktopapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"strings"
	"sync"
	"testing"

	"easyshare/internal/delivery"
	"git.sr.ht/~jackmordaunt/go-toast/v2"
	"git.sr.ht/~jackmordaunt/go-toast/v2/tmpl"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

func TestMemberWindowsNotificationsUseOneCOMThread(t *testing.T) {
	var thread uint32
	push, stop, err := startMemberToastThread(context.Background(), func() error {
		thread = windows.GetCurrentThreadId()
		return nil
	}, func(runtime.NotificationOptions, bool) error {
		if current := windows.GetCurrentThreadId(); current != thread {
			t.Errorf("通知离开已初始化的 COM 线程：%d != %d", current, thread)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	var callers sync.WaitGroup
	for i := 0; i < 8; i++ {
		callers.Add(1)
		go func() {
			defer callers.Done()
			if err := push(context.Background(), runtime.NotificationOptions{}, false); err != nil {
				t.Error(err)
			}
		}()
	}
	callers.Wait()
	stop()
	if err := push(context.Background(), runtime.NotificationOptions{}, false); err == nil {
		t.Fatal("关闭后仍接受通知推送")
	}
}

func TestMemberWindowsNoticeIsSilentAndEscapesFileText(t *testing.T) {
	session := delivery.Session{BaseURL: "https://account.test", UserID: "42", Token: "ticket"}
	options := memberNoticeOptions(session, delivery.Record{DeliveryID: "delivery-1", SenderName: "小李", FileName: `预算<&>]]>.txt`, LocalState: "downloaded"})
	notice := memberWindowsToast(options, false)
	if notice.Audio != toast.Silent || len(notice.Actions) != 1 {
		t.Fatal("关闭音效后通知仍播放声音，或下载后缺少动作")
	}
	var body bytes.Buffer
	if err := tmpl.XMLTemplate.Execute(&body, notice); err != nil {
		t.Fatal(err)
	}
	var document struct {
		Visual struct {
			Binding struct {
				Texts []string `xml:"text"`
			} `xml:"binding"`
		} `xml:"visual"`
	}
	if err := xml.Unmarshal(body.Bytes(), &document); err != nil || len(document.Visual.Binding.Texts) != 2 || document.Visual.Binding.Texts[1] != options.Body {
		t.Fatal("文件名被当成 XML 或通知正文被破坏", err)
	}
	encoded := strings.TrimPrefix(notice.Actions[0].Arguments, memberToastPrefix)
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	var payload memberToastPayload
	if err != nil || json.Unmarshal(data, &payload) != nil || payload.Action != memberNoticeFolder || payload.Options.Data["deliveryId"] != "delivery-1" {
		t.Fatal("系统通知动作没有保留投递身份", err)
	}
	if audible := memberWindowsToast(options, true); audible.Audio != toast.IM {
		t.Fatal("允许音效时没有使用收件提示音")
	}
}
