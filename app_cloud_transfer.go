// 桌面端云盘上传与下载流式传输（含并发冲突处理与安全落盘）。
package main

import (
	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/driveerr"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// CloudUpload 选择单个文件上传到网盘（targetDir 非空时落到该目录下）。
func (a *App) CloudUpload(targetDir string) (string, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传到网盘的文件"})
	if err != nil || path == "" {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	core, driveClient, token, err := a.uploadClients()
	if err != nil {
		return "", err
	}
	objectKey := joinObjectKey(targetDir, filepath.Base(path))
	go a.uploadSingleFile(core, driveClient, token, drive.SpacePersonal, path, objectKey)
	return filepath.Base(path), nil
}

// CloudUploadPaths 将指定路径（文件或文件夹）上传到当前目标空间，供拖拽调用。
// 文件以文件名为键，文件夹保留目录结构（"文件夹名/相对路径"）。
//
// 目标空间取自悬浮窗切换器的选择（默认个人空间）——这就是那个滑动开关的落点：
// 切到「共享」后，拖进去的文件进共享空间而不是个人空间。
func (a *App) CloudUploadPaths(paths []string) error {
	core, driveClient, token, err := a.uploadClients()
	if err != nil {
		return err
	}
	space := a.targetSpace()
	go func() {
		for _, path := range paths {
			info, statErr := os.Stat(path)
			if statErr != nil {
				continue
			}
			if info.IsDir() {
				a.uploadDir(core, driveClient, token, space, path, "")
			} else {
				a.uploadSingleFile(core, driveClient, token, space, path, filepath.Base(path))
			}
		}
	}()
	return nil
}

// uploadClients 一次取齐上传所需的两个客户端：Core 记任务进度，控制面客户端传字节。
func (a *App) uploadClients() (*desktop.Client, *drive.Client, string, error) {
	core, err := a.coreClient()
	if err != nil {
		return nil, nil, "", err
	}
	driveClient, token, err := a.driveClient()
	if err != nil {
		return nil, nil, "", err
	}
	return core.WithAccountToken(token), driveClient, token, nil
}

// uploadSingleFile 上传单个文件：字节经控制面预签名直传 RustFS，
// 进度仍写入 Core 的统一任务存储（Core 保留传输任务职责，ADR-0007 不变量 3）。
func (a *App) uploadSingleFile(core *desktop.Client, driveClient *drive.Client, token, space, filePath, objectKey string) error {
	fileName := filepath.Base(filePath)
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	fileSize := info.Size()
	created, createErr := core.CreateTask(a.ctx, map[string]any{
		"kind": "cloud_upload", "fileName": fileName, "direction": "send",
		"peer": "网盘", "totalBytes": fileSize, "status": "running",
	})
	if createErr != nil {
		a.reportError("create cloud upload task", createErr)
		return createErr
	}
	// 上传前先看一眼当前版本：这是 CAS 的“我看到的世界”。
	objects, listErr := driveClient.Objects(a.ctx, token, space)
	if listErr != nil {
		a.reportError("cloud upload list", listErr)
		a.failTask(core, created.ID, listErr)
		return listErr
	}
	versions := objectVersionMap(objects)

	start := time.Now()
	var lastPatch time.Time
	progress := func(sent, total int64) {
		now := time.Now()
		if now.Sub(lastPatch) < 200*time.Millisecond && sent < total {
			return
		}
		lastPatch = now
		elapsed := now.Sub(start).Seconds()
		speed := 0.0
		if elapsed > 0 {
			speed = float64(sent) / elapsed
		}
		_ = core.PatchTask(a.ctx, created.ID, map[string]any{
			"transferredBytes": sent, "speed": speed, "status": "running",
		})
	}
	uploadErr := driveClient.UploadFileIfVersion(a.ctx, token, space, objectKey, filePath,
		expectedVersionFor(versions, objectKey), progress)

	// 版本冲突：不覆盖对方内容，自动落到冲突副本（切片 3 的固定规则）。
	if isVersionConflict(uploadErr) {
		fresh, freshErr := driveClient.Objects(a.ctx, token, space)
		if freshErr != nil {
			a.reportError("cloud upload refresh", freshErr)
			a.failTask(core, created.ID, uploadErr)
			return uploadErr
		}
		// 情形 1（哈希去重）：远端那份与我这次要写的内容逐字节相同 →
		// 认作同一文件，直接算成功，不再留一份多余副本。
		if sameContentOnRemote(fresh, objectKey, filePath) {
			a.logger.Printf("cloud upload conflict resolved by content hash: %s（内容相同，视为同一文件）", objectKey)
			_ = core.PatchTask(a.ctx, created.ID, map[string]any{
				"transferredBytes": fileSize, "speed": 0, "status": "completed",
			})
			return nil
		}
		// 情形 2（内容不同）：保双方，本地落到冲突副本
		versions = objectVersionMap(fresh)
		conflictKey := conflictObjectKey(versions, objectKey)
		zero := int64(0) // 冲突副本是新建，不允许覆盖任何人
		a.logger.Printf("cloud upload conflict: %s -> %s", objectKey, conflictKey)
		uploadErr = driveClient.UploadFileIfVersion(a.ctx, token, space, conflictKey, filePath, &zero, progress)
	}

	if uploadErr != nil {
		a.reportError("cloud upload", uploadErr)
		a.failTask(core, created.ID, uploadErr)
		return uploadErr
	}
	_ = core.PatchTask(a.ctx, created.ID, map[string]any{
		"transferredBytes": fileSize, "speed": 0, "status": "completed",
	})
	return nil
}

// uploadDir 遍历目录逐文件上传，保留目录结构（baseDir 为网盘内目标目录前缀）。
// 进度写入 Core 统一任务存储。
func (a *App) uploadDir(core *desktop.Client, driveClient *drive.Client, token, space, dir, baseDir string) error {
	folderName := filepath.Base(dir)
	var files []string
	walkErr := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if len(files) == 0 {
		_, err := driveClient.CreateDirectory(a.ctx, token, space, joinObjectKey(baseDir, folderName))
		return err
	}
	// 文件夹级任务：totalBytes 为文件数，transferredBytes 为已完成文件数
	created, createErr := core.CreateTask(a.ctx, map[string]any{
		"kind": "cloud_upload", "fileName": folderName + "/", "direction": "send",
		"peer": "网盘", "totalBytes": int64(len(files)), "status": "running",
	})
	if createErr != nil {
		a.reportError("create cloud folder upload task", createErr)
		return createErr
	}
	// 批量上传只列一次版本，避免每个文件都打一遍控制面。
	objects, listErr := driveClient.Objects(a.ctx, token, space)
	if listErr != nil {
		a.reportError("cloud folder upload list", listErr)
		a.failTask(core, created.ID, listErr)
		return listErr
	}
	versions := objectVersionMap(objects)

	for i, filePath := range files {
		rel, relErr := filepath.Rel(dir, filePath)
		if relErr != nil {
			continue
		}
		objectKey := joinObjectKey(baseDir, folderName+"/"+filepath.ToSlash(rel))
		uploadErr := driveClient.UploadFileIfVersion(a.ctx, token, space, objectKey, filePath,
			expectedVersionFor(versions, objectKey), nil)

		// 版本冲突：生成副本，不覆盖远端；副本名仍避开所有现有文件。
		if isVersionConflict(uploadErr) {
			fresh, freshErr := driveClient.Objects(a.ctx, token, space)
			if freshErr != nil {
				a.reportError("cloud folder upload refresh", freshErr)
				a.failTask(core, created.ID, uploadErr)
				return uploadErr
			}
			// 情形 1（哈希去重）：内容相同 → 视为同一文件，跳过
			if sameContentOnRemote(fresh, objectKey, filePath) {
				a.logger.Printf("cloud folder upload conflict resolved by content hash: %s", objectKey)
				versions = objectVersionMap(fresh)
				_ = core.PatchTask(a.ctx, created.ID, map[string]any{
					"transferredBytes": int64(i + 1), "status": "running",
				})
				continue
			}
			// 情形 2（内容不同）：保双方
			versions = objectVersionMap(fresh)
			conflictKey := conflictObjectKey(versions, objectKey)
			zero := int64(0)
			a.logger.Printf("cloud folder upload conflict: %s -> %s", objectKey, conflictKey)
			uploadErr = driveClient.UploadFileIfVersion(a.ctx, token, space, conflictKey, filePath, &zero, nil)
		}

		if uploadErr != nil {
			a.reportError("cloud folder upload", uploadErr)
			a.failTask(core, created.ID, uploadErr)
			return uploadErr
		}
		_ = core.PatchTask(a.ctx, created.ID, map[string]any{
			"transferredBytes": int64(i + 1), "status": "running",
		})
	}
	a.logger.Printf("cloud folder upload done: %s (%d files)", folderName, len(files))
	_ = core.PatchTask(a.ctx, created.ID, map[string]any{
		"transferredBytes": int64(len(files)), "speed": 0, "status": "completed",
	})
	return nil
}

// CloudUploadFolder 选择文件夹并逐文件上传到网盘，保留目录结构。
// 对象键格式为 "文件夹名/相对路径"（如 "photos/2024/img.jpg"）。
// CloudUploadFolder 选择文件夹并逐文件上传到网盘，保留目录结构（targetDir
// 非空时整棵文件夹落到该目录下）。对象键格式为 "文件夹名/相对路径"
// （如 "photos/2024/img.jpg"）。
func (a *App) CloudUploadFolder(targetDir string) (string, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传到网盘的文件夹"})
	if err != nil || dir == "" {
		return "", err
	}
	core, driveClient, token, err := a.uploadClients()
	if err != nil {
		return "", err
	}
	go a.uploadDir(core, driveClient, token, drive.SpacePersonal, dir, targetDir)
	return filepath.Base(dir), nil
}

// CloudDownload 把云端文件下载到本机接收目录，进度写入 Core 统一任务存储。
//
// 不走浏览器：预签名 URL 只在本进程内取字节。WPS / 钉钉桌面端同样是
// 「默认落到下载目录 + 传输面板里给进度」，把保存动作甩给浏览器会丢失
// 进度、失败原因和完成后的打开入口——用户在应用里看不到下载发生过。
func (a *App) CloudDownload(key string) error {
	return a.startCloudDownload(key, "", "")
}

// CloudDownloadAs 弹保存框让用户另选落点；取消时不创建任务。
func (a *App) CloudDownloadAs(key string) error {
	return a.CloudDownloadAsInSpace(drive.SpacePersonal, key)
}

// CloudDownloadInSpace 下载所选空间的原件，read在控制面被拒绝。
func (a *App) CloudDownloadInSpace(space, key string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	return a.startCloudDownloadInSpace(space, key, "", "")
}

// CloudDownloadAsInSpace 保留保存框与任务模型，只替换受控空间。
func (a *App) CloudDownloadAsInSpace(space, key string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	defaultDir, err := a.downloadDirectory()
	if err != nil {
		return err
	}
	defaultName, err := safeCloudDownloadName(key)
	if err != nil {
		return err
	}
	target, dialogErr := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "另存云端文件",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultName,
	})
	if dialogErr != nil {
		a.reportError("cloud download dialog", dialogErr)
		return dialogErr
	}
	if target == "" {
		return nil
	}
	return a.startCloudDownloadInSpace(space, key, filepath.Dir(target), filepath.Base(target))
}

// startCloudDownload 打开远端流并登记任务，字节复制交给后台 goroutine。
//
// 远端流在这里同步打开：未登录、无权限、对象不存在这类错误要立刻回到
// 调用方（前端能马上提示），而不是等用户去任务面板里发现一条失败记录。
// dir/name 为空表示走默认接收目录，并在重名时自动加序号。
func (a *App) startCloudDownload(key, dir, name string) error {
	return a.startCloudDownloadInSpace(drive.SpacePersonal, key, dir, name)
}

// startCloudDownloadInSpace 个人与共享使用同一传输任务执行器。
func (a *App) startCloudDownloadInSpace(space, key, dir, name string) error {
	core, err := a.coreClient()
	if err != nil {
		return err
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	core = core.WithAccountToken(token)
	body, size, err := client.Open(a.ctx, token, space, key)
	if err != nil {
		a.reportError("cloud download", err)
		return err
	}
	started := false
	defer func() {
		if !started {
			_ = body.Close()
		}
	}()

	if !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	explicitTarget := name != ""
	if dir == "" {
		dir, err = a.downloadDirectory()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		wrapped := driveerr.Wrap(fmt.Errorf("创建下载目录失败：%w", err), driveerr.CodeLocal)
		a.reportError("cloud download mkdir", wrapped)
		return wrapped
	}
	if name == "" {
		name, err = safeCloudDownloadName(key)
		if err != nil {
			return err
		}
	}
	target := filepath.Join(dir, name)
	if !explicitTarget {
		// 默认下载与同目录重名时不让用户覆盖（WPS / 钉钉同款
		// 「文件 (1).ext」规则）；另存为的落点由保存框确认。
		target = uniqueDownloadPath(target)
	}
	if size < 0 {
		size = 0
	}
	// 先写临时文件再改名：失败时不会留下一个「看起来下载完了」的半截文件。
	temp, err := os.CreateTemp(dir, ".easyshare-download-*.part")
	if err != nil {
		wrapped := driveerr.Wrap(fmt.Errorf("创建本地文件失败：%w", err), driveerr.CodeLocal)
		a.reportError("cloud download create temp", wrapped)
		return wrapped
	}
	created, createErr := core.CreateTask(a.ctx, map[string]any{
		"kind": "cloud_download", "fileName": filepath.Base(target), "direction": "receive",
		"peer": "网盘", "totalBytes": size, "status": "running", "localPath": target,
	})
	if createErr != nil {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
		a.reportError("create cloud download task", createErr)
		return createErr
	}
	started = true
	go a.copyCloudDownload(core, created.ID, body, temp, target, size, session)
	return nil
}

// copyCloudDownload 把远端流写进临时文件，200ms 节流上报进度，完成后原子落位。
func (a *App) copyCloudDownload(core *desktop.Client, taskID string, body io.ReadCloser, file *os.File, target string, total int64, session *account.Session) {
	defer body.Close()
	tempPath := file.Name()
	start := time.Now()
	var lastPatch time.Time
	written := int64(0)

	fail := func(cause error) {
		_ = file.Close()
		_ = os.Remove(tempPath)
		a.reportError("cloud download", cause)
		a.failTask(core, taskID, cause)
	}

	buffer := make([]byte, 256*1024)
	for {
		read, readErr := body.Read(buffer)
		if !a.taskSessionCurrent(session) {
			fail(staleProfileError())
			return
		}
		if read > 0 {
			if _, writeErr := file.Write(buffer[:read]); writeErr != nil {
				fail(driveerr.Wrap(fmt.Errorf("写入本地文件失败：%w", writeErr), driveerr.CodeLocal))
				return
			}
			written += int64(read)
			if now := time.Now(); total > 0 && written < total && now.Sub(lastPatch) >= 200*time.Millisecond {
				lastPatch = now
				speed := 0.0
				if elapsed := now.Sub(start).Seconds(); elapsed > 0 {
					speed = float64(written) / elapsed
				}
				reported := written
				if reported > total {
					reported = total
				}
				_ = core.PatchTask(a.ctx, taskID, map[string]any{
					"transferredBytes": reported, "speed": speed, "status": "running",
				})
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			fail(fmt.Errorf("下载中断：%w", readErr))
			return
		}
	}

	// 短读不得落位成成功文件；控制面失联或撤权后也不再提交本地结果。
	if total > 0 && written != total {
		fail(fmt.Errorf("下载内容长度不符：收到 %d，预期 %d", written, total))
		return
	}
	if err := core.CheckTaskPath(a.ctx, target); err != nil {
		fail(err)
		return
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(tempPath)
		a.failTask(core, taskID, driveerr.Wrap(fmt.Errorf("关闭本地文件失败：%w", err), driveerr.CodeLocal))
		return
	}
	a.accountMu.RLock()
	if session == nil || a.accountSession != session {
		a.accountMu.RUnlock()
		fail(staleProfileError())
		return
	}
	placeErr := placeDownloadedFile(tempPath, target)
	a.accountMu.RUnlock()
	if err := placeErr; err != nil {
		_ = os.Remove(tempPath)
		a.failTask(core, taskID, driveerr.Wrap(fmt.Errorf("保存文件失败：%w", err), driveerr.CodeLocal))
		return
	}
	patch := map[string]any{"speed": 0, "status": "completed"}
	if total > 0 {
		patch["transferredBytes"] = total
	}
	if err := core.PatchTask(a.ctx, taskID, patch); err != nil {
		a.reportError("complete cloud download task", err)
	}
	a.logger.Printf("cloud download completed: %s (%d bytes)", target, written)
}

// downloadDirectory 取当前配置的接收目录（下载默认落在这里）。
// 每次从持久化配置读取，避免桌面端启动快照与设置页刚改的值不一致。
func (a *App) downloadDirectory() (string, error) {
	value, err := config.Load(a.configPath)
	if err != nil {
		wrapped := fmt.Errorf("读取下载目录配置失败：%w", err)
		a.reportError("cloud download directory", wrapped)
		return "", wrapped
	}
	dir := strings.TrimSpace(value.ReceiveDir)
	if dir == "" {
		err := fmt.Errorf("下载目录未配置")
		a.reportError("cloud download directory", err)
		return "", err
	}
	return dir, nil
}

// safeCloudDownloadName 从云端键取单段文件名，并清掉 Windows 不允许的字符。
// 文件名来自用户内容，不能直接拼进本地路径（分隔符、保留名、尾点都会出问题）。
func safeCloudDownloadName(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	name := path.Base(strings.TrimSuffix(trimmed, "/"))
	if name == "" || name == "." || name == ".." || name == "/" {
		return "", fmt.Errorf("云端路径不合法：%s", key)
	}
	cleaned := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	cleaned = strings.TrimSpace(strings.TrimRight(cleaned, ". "))
	if cleaned == "" {
		cleaned = "下载文件"
	}
	stem := strings.TrimSuffix(cleaned, filepath.Ext(cleaned))
	if windowsReservedNames[strings.ToUpper(stem)] {
		cleaned = "_" + cleaned
	}
	return cleaned, nil
}

// windowsReservedNames 是 Windows 设备名：即便带扩展名也不能作为文件名。
var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// uniqueDownloadPath 在重名时生成「文件 (1).ext」，与 WPS / 钉钉的下载落盘规则一致。
func uniqueDownloadPath(target string) string {
	if _, err := os.Stat(target); err != nil {
		return target
	}
	ext := filepath.Ext(target)
	stem := strings.TrimSuffix(target, ext)
	for index := 1; index <= 9999; index++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, index, ext)
		if _, err := os.Stat(candidate); err != nil {
			return candidate
		}
	}
	return target
}

// placeDownloadedFile 把临时文件改名为最终文件。
// Windows 的 Rename 不能覆盖已存在文件；另存为时保存框已确认覆盖，
// 因此改名失败且目标存在时先移除旧文件——下载失败时旧文件原样保留。
func placeDownloadedFile(tempPath, target string) error {
	if err := os.Rename(tempPath, target); err == nil {
		return nil
	}
	if removeErr := os.Remove(target); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return removeErr
	}
	return os.Rename(tempPath, target)
}
