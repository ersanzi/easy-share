//go:build windows || darwin

package desktopapp

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"time"

	"easyshare/internal/config"
	"easyshare/internal/delivery"
	"easyshare/internal/drive"
	"easyshare/internal/fsutil"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) memberSession() delivery.Session {
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	return a.memberSessionLocked()
}

// 调用者持有 accountMu，文件打开与换号按同一个锁排序。
func (a *App) memberSessionLocked() delivery.Session {
	session := a.accountSession
	if session == nil || session.Token == "" || session.Expired(time.Now()) || !a.features.Drive {
		return delivery.Session{}
	}
	name := session.User.NickName
	if name == "" {
		name = session.User.UserName
	}
	return delivery.Session{BaseURL: a.config.PlatformBaseURL, Token: session.Token, UserID: session.User.UserID, Name: name}
}
func (a *App) deliveryManager() *delivery.Manager {
	a.memberMu.Lock()
	defer a.memberMu.Unlock()
	if a.memberManager == nil {
		shortcut := "Ctrl"
		if goruntime.GOOS == "darwin" {
			shortcut = "Alt"
		}
		path := a.configPath
		if path == "" {
			path = config.DefaultConfigPath()
		}
		directory := a.config.ReceiveDir
		if directory == "" {
			home, _ := os.UserHomeDir()
			directory = filepath.Join(home, "Downloads", "EasyShare")
		}
		a.memberManager = delivery.NewManager(a.knowledgeContext(), delivery.Options{
			Directory: filepath.Dir(path), Defaults: delivery.Settings{SaveDir: directory, ReceiveMode: "ask", Sound: true, Notifications: true, QuickSend: true, Shortcut: shortcut},
			Current: a.memberSession, Upload: a.uploadMemberFile,
			Emit:   func(event string, payload any) { a.emitKnowledgeEvent(event, payload) },
			Notify: a.notifyMemberDelivery, Error: func(err error) { a.reportError("成员收发", err) },
		})
	}
	return a.memberManager
}
func (a *App) startMemberDelivery() { a.deliveryManager().Wake(); startMemberQuickSend(a) }
func (a *App) stopMemberDelivery() {
	stopMemberQuickSend(a)
	a.memberMu.Lock()
	manager := a.memberManager
	a.memberManager = nil
	a.memberMu.Unlock()
	if manager != nil {
		manager.Close()
	}
}

// 上传复用现有受控正文发布；按请求标识保存的目标可恢复，网络重试不产生另一份投递。
func (a *App) uploadMemberFile(ctx context.Context, session delivery.Session, job delivery.Outgoing, progress func(int64, int64)) (delivery.Source, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return delivery.Source{}, err
	}
	if token != session.Token || !a.memberSession().Same(session) {
		return delivery.Source{}, fmt.Errorf("账号已切换，发送已停止")
	}
	file, err := os.Open(job.LocalPath)
	if err != nil {
		return delivery.Source{}, fmt.Errorf("读取发送文件：%w", err)
	}
	hash := md5.New()
	_, readErr := io.Copy(hash, file)
	file.Close()
	if readErr != nil {
		return delivery.Source{}, fmt.Errorf("校验发送文件：%w", readErr)
	}
	md5sum := hex.EncodeToString(hash.Sum(nil))
	// 上一次上传已完成而本机落盘失败时，先核对同一目标的大小和摘要，不重复上传覆盖。
	objects, err := client.Objects(ctx, token, drive.SpacePersonal)
	if err != nil {
		return delivery.Source{}, err
	}
	for _, object := range objects {
		if object.Path == job.ObjectPath {
			if object.Size != job.Size || object.ContentMd5 != md5sum || object.FileId.Int64() <= 0 {
				return delivery.Source{}, fmt.Errorf("待发送文件已变化，请重新选择文件发送")
			}
			return delivery.Source{FileID: strconv.FormatInt(object.FileId.Int64(), 10), Version: object.VersionId.Int64(), ContentMD5: md5sum}, nil
		}
	}
	zero := int64(0)
	if err = client.UploadFileIfVersion(ctx, token, drive.SpacePersonal, job.ObjectPath, job.LocalPath, &zero, progress); err != nil {
		return delivery.Source{}, err
	}
	if !a.memberSession().Same(session) {
		return delivery.Source{}, fmt.Errorf("账号已切换，文件尚未投递")
	}
	proof, err := client.CommitUpload(ctx, token, drive.SpacePersonal, job.ObjectPath, job.Size, md5sum)
	if err != nil {
		return delivery.Source{}, err
	}
	return delivery.Source{FileID: strconv.FormatInt(proof.FileID.Int64(), 10), Version: proof.Version.Int64(), ContentMD5: md5sum}, nil
}
func (a *App) notifyMemberDelivery(row delivery.Record, settings delivery.Settings, first bool) {
	session := a.memberSession()
	if session.UserID == "" || row.RecipientID != session.UserID {
		return
	}
	if first {
		a.showWindow()
		if a.ctx != nil && a.ctx.Value("frontend") != nil {
			wailsruntime.WindowCenter(a.ctx)
		}
	}
	sound := settings.Sound && row.LocalState != "downloaded"
	notified := settings.Notifications && a.sendMemberNotice(memberNoticeOptions(session, row), sound)
	if sound && !notified {
		playMemberDeliverySound()
	}
}

func (a *App) MemberList(keyword string) ([]delivery.Member, error) {
	return a.deliveryManager().Members(keyword)
}
func (a *App) MemberHistory(direction, cursor, keyword string) (delivery.Page, error) {
	return a.deliveryManager().History(direction, cursor, keyword)
}
func (a *App) MemberInbox() ([]delivery.Record, error)    { return a.deliveryManager().Inbox() }
func (a *App) MemberSettings() (delivery.Settings, error) { return a.deliveryManager().Settings() }
func (a *App) MemberSaveSettings(settings delivery.Settings) error {
	if err := a.deliveryManager().SaveSettings(settings); err != nil {
		return err
	}
	syncMemberQuickSettings(a, settings)
	return nil
}
func (a *App) MemberPreferences() ([]delivery.Preference, error) {
	return a.deliveryManager().Preferences()
}
func (a *App) MemberSetPreference(sender, mode string) error {
	return a.deliveryManager().SetPreference(sender, mode)
}
func (a *App) MemberDefer(id string) error { return a.deliveryManager().Defer(id) }
func (a *App) MemberAction(id, action string) (delivery.Record, error) {
	return a.deliveryManager().Action(id, action)
}
func (a *App) MemberDownload(id string) (delivery.Record, error) {
	return a.deliveryManager().Download(id)
}

// MemberOpenLocal 按投递身份定位本机已接收文件，不借用 Core 的其它任务路径授权。
func (a *App) MemberOpenLocal(id string, folder bool) error {
	open := fsutil.OpenFile
	if folder {
		open = fsutil.ShowInFolder
	}
	err := a.openMemberLocal(id, open)
	a.reportError("打开成员文件", err)
	return err
}

func (a *App) openMemberLocal(id string, open func(string) error) error {
	session := a.memberSession()
	row, err := a.deliveryManager().LocalRecord(id)
	if err != nil {
		return err
	}
	if row.RecipientID != session.UserID || !filepath.IsAbs(row.LocalPath) || row.LocalState != "downloaded" && row.LocalState != "saved" {
		return fmt.Errorf("请先下载这份成员文件")
	}
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if !a.memberSessionLocked().Same(session) {
		return staleProfileError()
	}
	return open(row.LocalPath)
}
func (a *App) MemberSend(recipient delivery.Member, paths []string) (string, error) {
	return a.memberSendExpected(a.memberSession(), recipient, paths)
}
func (a *App) memberSendExpected(session delivery.Session, recipient delivery.Member, paths []string) (string, error) {
	batch, err := a.deliveryManager().EnqueueFor(session, recipient, paths)
	if err == nil && a.memberSession().Same(session) {
		name := recipient.NickName
		if name == "" {
			name = recipient.UserName
		}
		a.emitKnowledgeEvent("delivery:queued", map[string]any{"ownerId": session.UserID, "recipientName": name, "fileCount": len(paths)})
		settings, settingsErr := a.MemberSettings()
		if settingsErr == nil && settings.Notifications {
			a.sendMemberNotice(wailsruntime.NotificationOptions{ID: "member-queue-" + batch, CategoryID: memberNoticeQueued, Title: "已开始发送", Body: fmt.Sprintf("正在发送 %d 个文件给%s，进度可在历史记录中查看", len(paths), name), Data: map[string]interface{}{"owner": memberNoticeOwner(session), "batchId": batch}}, false)
		}
	}
	return batch, err
}
func (a *App) MemberSendSource(recipient string, fileID string, version int64, name string, size int64) (string, error) {
	return a.deliveryManager().SendSource(recipient, delivery.Source{FileID: fileID, Version: version}, name, size)
}
func (a *App) MemberRetry(request string) error  { return a.deliveryManager().Retry(request) }
func (a *App) MemberCancel(request string) error { return a.deliveryManager().Cancel(request) }
func (a *App) MemberChooseFiles() ([]string, error) {
	return wailsruntime.OpenMultipleFilesDialog(a.ctx, wailsruntime.OpenDialogOptions{Title: "选择要发送给成员的文件"})
}
func (a *App) MemberChooseDirectory() (string, error) {
	settings, err := a.MemberSettings()
	if err != nil {
		return "", err
	}
	return wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{Title: "选择成员文件保存位置", DefaultDirectory: settings.SaveDir})
}
