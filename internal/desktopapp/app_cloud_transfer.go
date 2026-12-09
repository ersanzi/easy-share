//go:build windows || darwin

package desktopapp

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"easyshare/internal/config"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// joinObjectKey 把目标目录前缀与相对键拼成对象键（目录为空=根目录）。
// 目录规范为不带首尾斜杠（如 "photos/2024"）。
func joinObjectKey(dir, key string) string {
	dir = strings.Trim(dir, "/")
	if dir == "" {
		return key
	}
	return dir + "/" + strings.TrimLeft(key, "/")
}

// objectVersionMap 把对象列表转成 path -> versionId。
//
// CAS 的关键在于「上传方带回自己看到的版本」；这份 map 就是上传方在本次动作开始时
// 看到的世界。后面每次写入都会把它带回控制面，服务端发现别人先改过就拒绝。
func objectVersionMap(objects []drive.Object) map[string]int64 {
	versions := make(map[string]int64, len(objects))
	for _, obj := range objects {
		versions[obj.Path] = obj.VersionId.Int64()
	}
	return versions
}

// isVersionConflict 判断是否是 CAS 拒绝。
//
// 只在**版本冲突**这一类错误上做自动改名重试；配额、权限、网络错误绝不能改名重试——
// 那样会把“没权限”变成“写到别的地方”，既掩盖根因也可能越权。
func isVersionConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "已被其他人修改") ||
		strings.Contains(msg, "已被删除") ||
		strings.Contains(msg, "版本") && strings.Contains(msg, "已过期")
}

// conflictObjectKey 生成不覆盖任何现有文件的冲突副本路径。
//
// 规则来自路线图切片 3：保双方、冲突副本、不覆盖。
// 先尝试 “原名 (冲突副本).ext”；若仍被占用则递增 “(冲突副本2)”。
func conflictObjectKey(versions map[string]int64, key string) string {
	ext := filepath.Ext(key)
	base := strings.TrimSuffix(key, ext)
	if _, exists := versions[base+" (冲突副本)"+ext]; !exists {
		return base + " (冲突副本)" + ext
	}
	for i := 2; ; i++ {
		candidate := base + " (冲突副本" + strconv.Itoa(i) + ")" + ext
		if _, exists := versions[candidate]; !exists {
			return candidate
		}
	}
}

// CloudUpload 选择单个文件上传到网盘（targetDir 非空时落到该目录下）。
func (a *App) CloudUpload(targetDir string) (string, error) {
	return a.CloudUploadInSpace(drive.SpacePersonal, targetDir)
}

// CloudUploadInSpace 选择文件后进入同一持久传输队列，目标绑定空间身份。
func (a *App) CloudUploadInSpace(space, targetDir string) (string, error) {
	if err := validateDriveSpace(space); err != nil {
		return "", err
	}
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传到网盘的文件（可多选）"})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	if err := a.CloudUploadPathsInSpace(space, paths, targetDir); err != nil {
		return "", err
	}
	if len(paths) == 1 {
		return filepath.Base(paths[0]), nil
	}
	return fmt.Sprintf("%d 个文件", len(paths)), nil
}

// CloudUploadPaths 将指定路径（文件或文件夹）上传到当前目标空间，供拖拽调用。
// 文件以文件名为键，文件夹保留目录结构（"文件夹名/相对路径"）。
//
// 目标空间取自悬浮窗切换器的选择（默认个人空间）——这就是那个滑动开关的落点：
// 切到「共享」后，拖进去的文件进共享空间而不是个人空间。
func (a *App) CloudUploadPaths(paths []string) error {
	return a.CloudUploadPathsInSpace(a.targetSpace(), paths, "")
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
	return a.uploadResumableFile(core, driveClient, token, space, filePath, objectKey, "")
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
		a.accountMu.RLock()
		current := a.accountSession != nil && a.accountSession.Token == token
		a.accountMu.RUnlock()
		if !current {
			return staleProfileError()
		}
		// 目录遍历不跟随子级符号链接，避免把用户未选择的树外文件上传。
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("文件夹内包含符号链接，请单独选择链接目标：%s", info.Name())
		}
		if info.IsDir() {
			rel, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				return relErr
			}
			remoteDir := joinObjectKey(baseDir, folderName)
			if rel != "." {
				remoteDir += "/" + filepath.ToSlash(rel)
			}
			if _, err := driveClient.CreateDirectory(a.ctx, token, space, remoteDir); err != nil {
				return fmt.Errorf("创建云端目录 %s：%w", info.Name(), err)
			}
		} else {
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
	return a.uploadResumableFolder(core, driveClient, token, space, dir, baseDir, files)
}

// CloudUploadFolder 选择文件夹并逐文件上传到网盘，保留目录结构。
// 对象键格式为 "文件夹名/相对路径"（如 "photos/2024/img.jpg"）。
// CloudUploadFolder 选择文件夹并逐文件上传到网盘，保留目录结构（targetDir
// 非空时整棵文件夹落到该目录下）。对象键格式为 "文件夹名/相对路径"
// （如 "photos/2024/img.jpg"）。
func (a *App) CloudUploadFolder(targetDir string) (string, error) {
	return a.CloudUploadFolderInSpace(drive.SpacePersonal, targetDir)
}

// CloudUploadFolderInSpace 上传文件夹时保留目录结构与所选协同空间。
func (a *App) CloudUploadFolderInSpace(space, targetDir string) (string, error) {
	if err := validateDriveSpace(space); err != nil {
		return "", err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传到网盘的文件夹"})
	if err != nil || dir == "" {
		return "", err
	}
	core, driveClient, token, err := a.uploadClients()
	if err != nil {
		return "", err
	}
	go func() {
		err := a.uploadDir(core, driveClient, token, space, dir, targetDir)
		a.reportCloudTransferPreparation(token, err)
	}()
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
	return a.startResumableDownload(space, key, dir, name)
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
	// 设备名按第一个点前的部分判断，CON.report.pdf 仍是设备名，不能只去最后扩展名。
	deviceName := strings.TrimRight(strings.SplitN(cleaned, ".", 2)[0], ". ")
	if windowsReservedNames[strings.ToUpper(deviceName)] {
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
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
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

// CloudUploadPathsInSpace 绑定当前文件工作区与目录，避免拖放误投个人或浮窗空间。
func (a *App) CloudUploadPathsInSpace(space string, paths []string, targetDir string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	if err := a.assertSpaceWritable(space); err != nil {
		return err
	}
	core, client, token, err := a.uploadClients()
	if err != nil {
		return err
	}
	paths = append([]string(nil), paths...)
	go func() {
		// 无效路径逐项记录，不能因为一个文件已被移走就吞掉整批有效文件。
		var files, directories []string
		var failures []error
		for _, source := range paths {
			info, err := os.Stat(source)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s：%w", filepath.Base(source), err))
			} else if info.IsDir() {
				directories = append(directories, source)
			} else if info.Mode().IsRegular() {
				files = append(files, source)
			} else {
				failures = append(failures, fmt.Errorf("%s 不是普通文件，未上传", info.Name()))
			}
		}
		if len(files) > 0 {
			failures = append(failures, a.uploadResumableSelection(core, client, token, space, targetDir, files))
		}
		for _, source := range directories {
			a.accountMu.RLock()
			valid := a.accountSession != nil && a.accountSession.Token == token
			a.accountMu.RUnlock()
			if !valid {
				return
			}
			failures = append(failures, a.uploadDir(core, client, token, space, source, targetDir))
		}
		a.reportCloudTransferPreparation(token, errors.Join(failures...))
	}()
	return nil
}

// 准备阶段没有任务可展示，错误必须回到当前账号的界面，不能只落日志。
func (a *App) reportCloudTransferPreparation(token string, err error) {
	if err == nil {
		return
	}
	a.reportError("prepare cloud transfer", err)
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if a.accountSession != nil && a.accountSession.Token == token && a.ctx != nil {
		runtime.EventsEmit(a.ctx, "cloud:transfer-error", map[string]string{
			"ownerId": a.accountSession.User.UserID, "message": err.Error(),
		})
	}
}
