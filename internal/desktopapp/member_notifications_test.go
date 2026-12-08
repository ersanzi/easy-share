//go:build windows || darwin

package desktopapp

import (
	"encoding/json"
	"strings"
	"testing"

	"easyshare/internal/delivery"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func TestMemberNoticeKeepsOnlyOwnedIdentity(t *testing.T) {
	session := delivery.Session{BaseURL: "https://account.test", UserID: "42", Token: "private-ticket"}
	row := delivery.Record{DeliveryID: "delivery-1", SenderName: "小李", FileName: "交付.txt", LocalPath: "private-local-path", LocalState: "downloaded"}
	options := memberNoticeOptions(session, row)
	encoded, _ := json.Marshal(options)
	if strings.Contains(string(encoded), session.Token) || strings.Contains(string(encoded), row.LocalPath) {
		t.Fatal("通知携带了票据或本机路径")
	}
	if options.CategoryID != memberNoticeDownloaded || options.Data["owner"] == "" {
		t.Fatal("下载完成通知缺少动作或账号归属")
	}
	response := runtime.NotificationResult{Response: runtime.NotificationResponse{ID: options.ID, CategoryID: options.CategoryID, ActionIdentifier: memberNoticeFolder, UserInfo: options.Data}}
	if action, id := memberNoticeAction(session, response); action != "folder" || id != row.DeliveryID {
		t.Fatal("合法的下载完成通知不能打开所在位置")
	}
	for _, foreign := range []delivery.Session{
		{BaseURL: session.BaseURL, UserID: "43", Token: "other"},
		{BaseURL: "https://other-account.test", UserID: session.UserID, Token: session.Token},
		{},
	} {
		if action, _ := memberNoticeAction(foreign, response); action != "" {
			t.Fatal("旧通知能跨账号或控制面触发文件动作")
		}
	}
	session.Token = "renewed-ticket"
	if action, _ := memberNoticeAction(session, response); action != "folder" {
		t.Fatal("同一账号正常续期后无法使用自己的通知")
	}
}

func TestMemberNoticeRejectsUnrelatedActionsAndIdentity(t *testing.T) {
	session := delivery.Session{BaseURL: "https://account.test", UserID: "42", Token: "ticket"}
	options := memberNoticeOptions(session, delivery.Record{DeliveryID: "delivery-1"})
	response := runtime.NotificationResult{Response: runtime.NotificationResponse{ID: options.ID, CategoryID: options.CategoryID, ActionIdentifier: memberNoticeFolder, UserInfo: options.Data}}
	if action, _ := memberNoticeAction(session, response); action != "" {
		t.Fatal("尚未下载的通知包含文件打开动作")
	}
	response.Response.ActionIdentifier = memberNoticeHistory
	if action, _ := memberNoticeAction(session, response); action != "history" {
		t.Fatal("收件通知不能进入历史")
	}
	response.Response.ID = "unrelated-notification"
	if action, _ := memberNoticeAction(session, response); action != "" {
		t.Fatal("通知标识与投递标识不一致仍触发动作")
	}
	response.Response.ID = options.ID
	response.Response.ActionIdentifier = "execute-other-action"
	if action, _ := memberNoticeAction(session, response); action != "" {
		t.Fatal("未知通知动作被执行")
	}
}
