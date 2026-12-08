//go:build windows

package desktopapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	goruntime "runtime"
	"strings"
	"time"

	"git.sr.ht/~jackmordaunt/go-toast/v2"
	"git.sr.ht/~jackmordaunt/go-toast/v2/tmpl"
	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	"github.com/go-ole/go-ole"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

const memberToastPrefix = "easyshare-member:"

type memberToastPayload struct {
	Action  string                      `json:"action"`
	Options runtime.NotificationOptions `json:"options"`
}

type memberToastRequest struct {
	options runtime.NotificationOptions
	sound   bool
	done    chan error
}

// Wails 的 Startup 在普通 goroutine 中运行。注册激活器与每次 WinRT 推送必须归属
// 同一条常驻 MTA 线程，不能依赖 Go 调度器恰好复用已经初始化 COM 的线程。
func initializeMemberNotifications(a *App) error {
	push, close, err := startMemberToastThread(a.ctx, func() error {
		if err := runtime.InitializeNotifications(a.ctx); err != nil {
			return err
		}
		return bindMemberNotificationActions(a)
	}, func(options runtime.NotificationOptions, sound bool) error {
		a.accountMu.RLock()
		defer a.accountMu.RUnlock()
		owner, _ := options.Data["owner"].(string)
		if owner == "" || owner != memberNoticeOwner(a.memberSessionLocked()) {
			return fmt.Errorf("账号已切换，消息提醒已取消")
		}
		return pushMemberNotification(a.ctx, options, sound)
	})
	if err != nil {
		return err
	}
	a.memberNotificationPush, a.memberNotificationClose = push, close
	return nil
}

func startMemberToastThread(ctx context.Context, initialize func() error, send func(runtime.NotificationOptions, bool) error) (func(context.Context, runtime.NotificationOptions, bool) error, context.CancelFunc, error) {
	workerCtx, cancel := context.WithCancel(ctx)
	requests := make(chan memberToastRequest)
	ready := make(chan error, 1)
	go func() {
		goruntime.LockOSThread()
		defer goruntime.UnlockOSThread()
		com := windows.NewLazySystemDLL("combase.dll")
		status, _, _ := com.NewProc("RoInitialize").Call(1)
		if int32(status) < 0 {
			ready <- fmt.Errorf("初始化通知 MTA 线程：0x%x", status)
			return
		}
		defer com.NewProc("RoUninitialize").Call()
		if err := initialize(); err != nil {
			ready <- err
			return
		}
		ready <- nil
		for {
			select {
			case <-workerCtx.Done():
				return
			case request := <-requests:
				if workerCtx.Err() != nil {
					request.done <- workerCtx.Err()
					return
				}
				request.done <- send(request.options, request.sound)
			}
		}
	}()
	if err := <-ready; err != nil {
		cancel()
		return nil, nil, err
	}
	push := func(ctx context.Context, options runtime.NotificationOptions, sound bool) error {
		requestCtx, requestCancel := context.WithTimeout(ctx, 10*time.Second)
		defer requestCancel()
		request := memberToastRequest{options: options, sound: sound, done: make(chan error, 1)}
		select {
		case <-workerCtx.Done():
			return workerCtx.Err()
		case <-requestCtx.Done():
			return requestCtx.Err()
		case requests <- request:
		}
		select {
		case err := <-request.done:
			return err
		case <-workerCtx.Done():
			return workerCtx.Err()
		case <-requestCtx.Done():
			return requestCtx.Err()
		}
	}
	return push, cancel, nil
}

func memberToastArguments(action string, options runtime.NotificationOptions) string {
	data, _ := json.Marshal(memberToastPayload{Action: action, Options: options})
	return memberToastPrefix + base64.RawURLEncoding.EncodeToString(data)
}

func bindMemberNotificationActions(a *App) error {
	// Wails 初始化应用标识与 COM 激活器；只接管本应用的成员通知回调。
	toast.SetActivationCallback(func(arguments string, _ []toast.UserData) {
		if !strings.HasPrefix(arguments, memberToastPrefix) || len(arguments) > 65536 {
			return
		}
		data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(arguments, memberToastPrefix))
		var payload memberToastPayload
		if err != nil || json.Unmarshal(data, &payload) != nil {
			return
		}
		options := payload.Options
		go a.handleMemberNotification(runtime.NotificationResult{Response: runtime.NotificationResponse{
			ID: options.ID, ActionIdentifier: payload.Action, CategoryID: options.CategoryID, UserInfo: options.Data,
		}})
	})
	return nil
}

func memberWindowsToast(options runtime.NotificationOptions, sound bool) toast.Notification {
	notification := toast.Notification{
		// 模板正文采用 CDATA；拆开结束标记，既保留原文又避免文件名改变 XML 结构。
		Title: strings.ReplaceAll(options.Title, "]]>", "]]]]><![CDATA[>"), Body: strings.ReplaceAll(options.Body, "]]>", "]]]]><![CDATA[>"),
		ActivationType: toast.Foreground, ActivationArguments: memberToastArguments(memberNoticeHistory, options), Audio: toast.Silent, Duration: toast.Short,
	}
	if sound {
		notification.Audio = toast.IM
	}
	for _, category := range memberNoticeCategories() {
		if category.ID == options.CategoryID {
			for _, action := range category.Actions {
				notification.Actions = append(notification.Actions, toast.Action{Type: toast.Foreground, Content: html.EscapeString(action.Title), Arguments: memberToastArguments(action.ID, options)})
			}
		}
	}
	return notification
}

func pushMemberNotification(_ context.Context, options runtime.NotificationOptions, sound bool) error {
	// Wails 的发送接口固定使用默认音效；直接使用同一已初始化的通知服务才能独立控制静音。
	notification := memberWindowsToast(options, sound)
	var xml bytes.Buffer
	if err := tmpl.XMLTemplate.Execute(&xml, notification); err != nil {
		return err
	}
	err := wintoast.Push("", xml.String())
	var oleErr *ole.OleError
	// go-toast 2.0.3 把 RoInitialize 的 S_FALSE 误报为错误。此返回发生在发送正文前，
	// 首次调用只需继续一次；不启用 PowerShell 回退，避免先弹通知再重复推送。
	if errors.As(err, &oleErr) && oleErr.Code() == 1 {
		return wintoast.Push("", xml.String())
	}
	return err
}
