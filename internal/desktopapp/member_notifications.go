//go:build windows || darwin

package desktopapp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"easyshare/internal/delivery"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	memberNoticeReceived   = "easyshare.member.received"
	memberNoticeDownloaded = "easyshare.member.downloaded"
	memberNoticeQueued     = "easyshare.member.queued"
	memberNoticeHistory    = "member-history"
	memberNoticeFolder     = "member-folder"
)

// 通知只保留账号归属摘要和投递标识，不携带登录票据或可由外部替换的本机路径。
func memberNoticeOwner(session delivery.Session) string {
	if session.UserID == "" || session.Token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(session.BaseURL + "\n" + session.UserID))
	return hex.EncodeToString(sum[:])
}

func memberNoticeCategories() []runtime.NotificationCategory {
	return []runtime.NotificationCategory{
		{ID: memberNoticeReceived, Actions: []runtime.NotificationAction{{ID: memberNoticeHistory, Title: "查看文件"}}},
		{ID: memberNoticeDownloaded, Actions: []runtime.NotificationAction{{ID: memberNoticeFolder, Title: "打开所在位置"}}},
		{ID: memberNoticeQueued, Actions: []runtime.NotificationAction{{ID: memberNoticeHistory, Title: "查看发送进度"}}},
	}
}

func memberNoticeOptions(session delivery.Session, row delivery.Record) runtime.NotificationOptions {
	options := runtime.NotificationOptions{
		ID: "member-file-" + row.DeliveryID, Title: "收到成员文件", CategoryID: memberNoticeReceived,
		Body: row.SenderName + " 向你发送了《" + row.FileName + "》",
		Data: map[string]interface{}{"owner": memberNoticeOwner(session), "deliveryId": row.DeliveryID},
	}
	if row.LocalState == "downloaded" {
		options.Title = "文件已下载"
		options.CategoryID = memberNoticeDownloaded
		options.Body = "《" + row.FileName + "》已保存，可以打开所在位置。"
	}
	return options
}

func (a *App) ensureMemberNotifications() bool {
	if a.ctx == nil || a.ctx.Value("frontend") == nil {
		return false
	}
	a.memberNotificationOnce.Do(func() {
		a.memberNotificationErr = initializeMemberNotifications(a)
		a.reportError("初始化成员消息提醒", a.memberNotificationErr)
	})
	return a.memberNotificationErr == nil
}

// 退出后不再创建通知线程；Once 同时等待正在进行的初始化发布其关闭方法。
func (a *App) stopMemberNotifications() {
	a.memberNotificationOnce.Do(func() { a.memberNotificationErr = fmt.Errorf("桌面消息提醒已关闭") })
	if a.memberNotificationClose != nil {
		a.memberNotificationClose()
	}
}

// 是否允许提醒只查询系统状态；首次授权由用户在设置中明确触发。
func (a *App) MemberNotificationAllowed() (bool, error) {
	if a.memberSession().UserID == "" {
		return false, fmt.Errorf("请先登录并开通成员文件收发")
	}
	if !a.ensureMemberNotifications() {
		return false, fmt.Errorf("桌面消息提醒暂时不可用")
	}
	return runtime.CheckNotificationAuthorization(a.ctx)
}

func (a *App) MemberRequestNotifications() (bool, error) {
	if a.memberSession().UserID == "" {
		return false, fmt.Errorf("请先登录并开通成员文件收发")
	}
	if !a.ensureMemberNotifications() {
		return false, fmt.Errorf("桌面消息提醒暂时不可用")
	}
	return runtime.RequestNotificationAuthorization(a.ctx)
}

func (a *App) sendMemberNotice(options runtime.NotificationOptions, sound bool) bool {
	owner, _ := options.Data["owner"].(string)
	if owner == "" || owner != memberNoticeOwner(a.memberSession()) || !a.ensureMemberNotifications() {
		return false
	}
	err := a.memberNotificationPush(a.ctx, options, sound)
	a.reportError("显示成员消息提醒", err)
	return err == nil
}

// 系统通知参数属于外部输入。只接受本应用的动作，且再次校验当前登录账号。
func memberNoticeAction(session delivery.Session, result runtime.NotificationResult) (action, id string) {
	if result.Error != nil {
		return "", ""
	}
	response := result.Response
	owner, _ := response.UserInfo["owner"].(string)
	if owner == "" || owner != memberNoticeOwner(session) {
		return "", ""
	}
	switch response.CategoryID {
	case memberNoticeReceived, memberNoticeDownloaded:
		id, _ = response.UserInfo["deliveryId"].(string)
		if id == "" || len(id) > 80 || response.ID != "member-file-"+id {
			return "", ""
		}
	case memberNoticeQueued:
		batch, _ := response.UserInfo["batchId"].(string)
		if batch == "" || len(batch) > 80 || response.ID != "member-queue-"+batch {
			return "", ""
		}
	default:
		return "", ""
	}
	switch response.ActionIdentifier {
	case memberNoticeFolder:
		if response.CategoryID == memberNoticeDownloaded {
			return "folder", id
		}
	case memberNoticeHistory, "DEFAULT_ACTION", "com.apple.UNNotificationDefaultActionIdentifier", "":
		return "history", id
	}
	return "", ""
}

func (a *App) handleMemberNotification(result runtime.NotificationResult) {
	if a.isQuitting() {
		return
	}
	action, id := memberNoticeAction(a.memberSession(), result)
	if action == "" {
		return
	}
	a.showWindow()
	a.emitKnowledgeEvent("desktop:open-view", "history")
	if action == "folder" {
		_ = a.MemberOpenLocal(id, true)
	}
}
