//go:build darwin

package desktopapp

/*
#cgo LDFLAGS: -framework Cocoa -framework UserNotifications
#include <stdlib.h>
#include "member_notifications_darwin.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"unsafe"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func initializeMemberNotifications(a *App) error {
	if err := runtime.InitializeNotifications(a.ctx); err != nil {
		return err
	}
	if err := bindMemberNotificationActions(a); err != nil {
		return err
	}
	a.memberNotificationPush = pushMemberNotification
	return nil
}

func bindMemberNotificationActions(a *App) error {
	for _, category := range memberNoticeCategories() {
		if err := runtime.RegisterNotificationCategory(a.ctx, category); err != nil {
			return err
		}
	}
	runtime.OnNotificationResponse(a.ctx, func(result runtime.NotificationResult) { go a.handleMemberNotification(result) })
	return nil
}

func pushMemberNotification(ctx context.Context, options runtime.NotificationOptions, sound bool) error {
	allowed, err := runtime.CheckNotificationAuthorization(ctx)
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("系统尚未允许桌面消息提醒，可在设置中开启")
	}
	data, err := json.Marshal(options)
	if err != nil {
		return err
	}
	payload := C.CString(string(data))
	defer C.free(unsafe.Pointer(payload))
	audio := C.int(0)
	if sound {
		audio = 1
	}
	if failure := C.easyshare_member_notification(payload, audio); failure != nil {
		defer C.free(unsafe.Pointer(failure))
		return fmt.Errorf("显示桌面消息提醒：%s", C.GoString(failure))
	}
	return nil
}
