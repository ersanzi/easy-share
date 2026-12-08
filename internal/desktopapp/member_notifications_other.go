//go:build !windows && !darwin

package desktopapp

import (
	"context"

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
	if sound {
		playMemberDeliverySound()
	}
	return runtime.SendNotificationWithActions(ctx, options)
}
