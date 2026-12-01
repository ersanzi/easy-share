// 桌面端局域网传输、本地文件浏览、系统打开、目录选择与基础设置桥接。
package main

import (
	"easyshare/internal/config"
	"easyshare/internal/fsutil"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"strings"
	"time"
)

func (a *App) SendFile(peerID, path string) error {
	client, err := a.coreClient()
	if err == nil {
		err = client.Send(a.ctx, peerID, path, "")
	}
	a.reportError("send file", err)
	return err
}

// SendBatch 批量发送多个文件到同一设备，共享一个 batchID 用于前端分组展示。
func (a *App) SendBatch(peerID string, paths []string) error {
	client, err := a.coreClient()
	if err != nil {
		a.reportError("send batch", err)
		return err
	}
	batchID := fmt.Sprintf("batch-%d", time.Now().UnixMilli())
	for _, path := range paths {
		if sendErr := client.Send(a.ctx, peerID, path, batchID); sendErr != nil {
			a.reportError("send batch file", sendErr)
			return sendErr
		}
	}
	return nil
}

func (a *App) AcceptTransfer(id string) error {
	client, err := a.coreClient()
	if err == nil {
		err = client.Accept(a.ctx, id)
	}
	a.reportError("accept transfer", err)
	return err
}

func (a *App) AcceptTransferAs(id string) error {
	path, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择文件保存位置", DefaultDirectory: a.config.ReceiveDir})
	if err != nil || path == "" {
		return err
	}
	client, clientErr := a.coreClient()
	if clientErr != nil {
		a.reportError("accept transfer as", clientErr)
		return clientErr
	}
	err = client.AcceptTo(a.ctx, id, path)
	a.reportError("accept transfer as", err)
	return err
}

func (a *App) RejectTransfer(id string) error {
	client, err := a.coreClient()
	if err == nil {
		err = client.Reject(a.ctx, id)
	}
	a.reportError("reject transfer", err)
	return err
}

func (a *App) driveAction(operation, path string) error {
	client, err := a.coreClient()
	if err == nil {
		err = client.Action(a.ctx, path)
	}
	a.reportError(operation, err)
	return err
}

func (a *App) StartDrive() error { return a.driveAction("start WebDAV", "/api/drive/start") }

func (a *App) StopDrive() error { return a.driveAction("stop WebDAV", "/api/drive/stop") }

// OpenFile 用系统默认应用打开指定文件（Finder 双击 / 资源管理器双击）。
func (a *App) OpenFile(path string) error {
	if path == "" {
		return nil
	}
	err := a.openTaskPath(path, fsutil.OpenFile)
	a.reportError("open file", err)
	return err
}

// ShowInFolder 在文件管理器中定位并选中指定文件（下载完成后的「打开所在文件夹」）。
func (a *App) ShowInFolder(path string) error {
	if path == "" {
		return nil
	}
	err := a.openTaskPath(path, fsutil.ShowInFolder)
	a.reportError("show in folder", err)
	return err
}

// OpenReceiveFolder 在文件管理器中打开当前设置的文件接收目录。
func (a *App) OpenReceiveFolder() error {
	return a.openReceiveFolder(fsutil.OpenFolder)
}

// openReceiveFolder 每次从持久化配置读取接收目录，避免使用桌面端启动时的旧配置快照。
func (a *App) openReceiveFolder(openFolder func(string) error) error {
	value, err := config.Load(a.configPath)
	if err != nil {
		err = fmt.Errorf("读取接收目录配置失败：%w", err)
		a.reportError("open receive folder", err)
		return err
	}

	dir := strings.TrimSpace(value.ReceiveDir)
	if dir == "" {
		err = fmt.Errorf("接收目录未配置")
		a.reportError("open receive folder", err)
		return err
	}

	err = openFolder(dir)
	a.reportError("open receive folder", err)
	return err
}

func (a *App) ClearHistory() error {
	client, _, err := a.taskClient()
	if err == nil {
		err = client.ClearTasks(a.ctx)
	}
	a.reportError("clear history", err)
	return err
}

func (a *App) DeleteTask(id string) error {
	client, _, err := a.taskClient()
	if err == nil {
		err = client.DeleteTask(a.ctx, id)
	}
	a.reportError("delete task", err)
	return err
}

func (a *App) SelectShareDirectory() (string, error) {
	path, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择 WebDAV 共享目录", DefaultDirectory: a.config.WebDAVRoot})
	a.reportError("select share directory", err)
	return path, err
}

func (a *App) SelectReceiveDirectory() (string, error) {
	path, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择文件接收目录", DefaultDirectory: a.config.ReceiveDir})
	a.reportError("select receive directory", err)
	return path, err
}

// Settings is the user-facing subset of configuration exposed to the frontend.
type Settings struct {
	DeviceName string `json:"deviceName"`
	ReceiveDir string `json:"receiveDir"`
	WebDAVRoot string `json:"webdavRoot"`
}

func (a *App) GetSettings() Settings {
	return Settings{
		DeviceName: a.config.DeviceName,
		ReceiveDir: a.config.ReceiveDir,
		WebDAVRoot: a.config.WebDAVRoot,
	}
}

func (a *App) SaveSettings(deviceName, receiveDir, webdavRoot string) error {
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		return fmt.Errorf("设备名称不能为空")
	}
	if receiveDir == "" {
		return fmt.Errorf("接收目录不能为空")
	}
	if webdavRoot == "" {
		return fmt.Errorf("共享目录不能为空")
	}

	a.config.DeviceName = deviceName
	a.config.ReceiveDir = receiveDir
	a.config.WebDAVRoot = webdavRoot

	if err := config.Save(a.configPath, a.config); err != nil {
		a.reportError("save settings", err)
		return fmt.Errorf("保存配置失败：%w", err)
	}

	// Attempt to notify Core to reload configuration; non-fatal if unavailable.
	if client, err := a.coreClient(); err == nil {
		_ = client.Action(a.ctx, "/api/config/reload")
	}
	a.logger.Printf("settings saved: device=%s receive=%s webdav=%s", deviceName, receiveDir, webdavRoot)
	return nil
}

func (a *App) SelectFile() (string, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要发送的文件"})
	a.reportError("select file", err)
	return path, err
}

func (a *App) SelectFiles() ([]string, error) {
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要发送的文件（可多选）"})
	a.reportError("select files", err)
	return paths, err
}

func (a *App) ListDrives() ([]fsutil.DriveInfo, error) {
	drives, err := fsutil.ListDrives()
	a.reportError("list drives", err)
	return drives, err
}

func (a *App) ListDir(path string) ([]fsutil.FileEntry, error) {
	entries, err := fsutil.ListDir(path)
	a.reportError("list dir", err)
	return entries, err
}

func (a *App) Greet(name string) string {
	return fmt.Sprintf("Hello %s, It's show time!", name)
}
