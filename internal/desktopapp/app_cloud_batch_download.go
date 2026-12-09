//go:build windows || darwin

package desktopapp

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"easyshare/internal/drive"
	"easyshare/internal/task"
)

// CloudTransferFailure 只返回用户需要处理的文件和原因，不包含令牌或存储地址。
type CloudTransferFailure struct {
	Key   string `json:"key"`
	Error string `json:"error"`
}

type CloudTransferBatch struct {
	BatchID        string                 `json:"batchId"`
	QueuedFiles    int                    `json:"queuedFiles"`
	DirectoryCount int                    `json:"directoryCount"`
	TargetPath     string                 `json:"targetPath"`
	Failures       []CloudTransferFailure `json:"failures"`
}

// CloudDownloadBatchInSpace 把所选文件和目录登记为逐文件任务，保留空目录和树结构。
// 整批固定空间与远端版本，文件重试仍从原持久意图取值，不依赖页面当前选择。
func (a *App) CloudDownloadBatchInSpace(space string, keys []string) (result CloudTransferBatch, resultErr error) {
	if err := validateDriveSpace(space); err != nil {
		return result, err
	}
	core, session, err := a.taskClient()
	if err != nil {
		return result, err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return result, err
	}
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return result, staleProfileError()
	}
	selected := make(map[string]bool, len(keys))
	directorySelections := make(map[string]bool, len(keys))
	for _, key := range keys {
		clean := strings.TrimSuffix(key, "/")
		if clean == "" || path.IsAbs(clean) || path.Clean(clean) != clean || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(clean, "\\\x00") {
			return result, fmt.Errorf("下载选择中包含无效路径")
		}
		selected[clean] = true
		if strings.HasSuffix(key, "/") {
			directorySelections[clean] = true
		}
	}
	if len(selected) == 0 {
		return result, fmt.Errorf("请先选择要下载的文件或文件夹")
	}
	objects, err := client.ObjectsWithDirs(a.ctx, token, space)
	if err != nil {
		return result, err
	}
	var chosen []drive.Object
	found := make(map[string]bool, len(selected))
	for _, object := range objects {
		key := strings.TrimSuffix(object.Path, "/")
		if key == "" || path.IsAbs(key) || path.Clean(key) != key || key == ".." || strings.HasPrefix(key, "../") || strings.ContainsAny(key, "\\\x00") {
			return result, fmt.Errorf("云端列表包含无效路径，无法安全下载")
		}
		if directorySelections[key] && !object.Directory {
			return result, fmt.Errorf("所选文件夹已被替换为文件，请刷新后重新选择")
		}
		for current := key; current != "." && current != ""; current = path.Dir(current) {
			if selected[current] {
				found[current] = true
			}
		}
		if selectedPath(selected, key) {
			chosen = append(chosen, object)
		}
	}
	for key := range selected {
		if !found[key] {
			return result, fmt.Errorf("%s 已不存在或无访问权限，请刷新文件列表", path.Base(key))
		}
	}
	// 同批同名规范化可能产生冲突，固定排序使自动副本名称可以解释和复现。
	sort.Slice(chosen, func(i, j int) bool { return chosen[i].Path < chosen[j].Path })
	baseDir, err := a.downloadDirectory()
	if err != nil {
		return result, err
	}
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return result, err
	}
	baseDir, err = filepath.Abs(baseDir)
	if err == nil {
		baseDir, err = filepath.EvalSymlinks(baseDir)
	}
	if err != nil {
		return result, err
	}
	stripPrefix := ""
	folderName := "网盘下载 " + time.Now().Format("2006-01-02 15-04-05")
	if len(selected) == 1 {
		for key := range selected {
			for _, object := range chosen {
				if object.Directory || strings.HasPrefix(strings.TrimSuffix(object.Path, "/"), key+"/") {
					stripPrefix = key
					folderName, err = safeCloudDownloadName(key)
					break
				}
			}
		}
	}
	if err != nil {
		return result, err
	}
	if !a.taskSessionCurrent(session) {
		return result, staleProfileError()
	}
	root, err := reserveDownloadDirectory(baseDir, folderName)
	if err != nil {
		return result, err
	}
	result.TargetPath, result.Failures = root, []CloudTransferFailure{}
	batch := a.newResumableBatch(core, session, "download")
	result.BatchID = batch.batchID
	defer func() {
		result.QueuedFiles = len(batch.queued)
		// 后续准备失败不丢弃已经登记的前缀；未登记部分通过结果明确返回。
		if len(batch.queued) > 0 && a.taskSessionCurrent(session) {
			go func() { a.reportError("batch cloud download", batch.run(client, token)) }()
		}
	}()
	layout := downloadLayout{root: root, directories: map[string]string{"": root}, used: make(map[string]bool)}
	for _, object := range chosen {
		if !a.taskSessionCurrent(session) {
			return result, staleProfileError()
		}
		key := strings.TrimSuffix(object.Path, "/")
		relative := key
		if stripPrefix != "" {
			relative = strings.TrimPrefix(strings.TrimPrefix(key, stripPrefix), "/")
		}
		if object.Directory {
			if _, err := layout.directory(relative); err != nil {
				result.Failures = append(result.Failures, CloudTransferFailure{Key: key + "/", Error: err.Error()})
			}
			continue
		}
		if object.EffectiveRole == "read" {
			result.Failures = append(result.Failures, CloudTransferFailure{Key: key, Error: "此文件仅可查看，无法下载"})
			continue
		}
		target, err := layout.file(relative)
		if err != nil {
			result.Failures = append(result.Failures, CloudTransferFailure{Key: key, Error: err.Error()})
			continue
		}
		remote, err := resumeRemote([]drive.Object{object}, object.Path)
		if err != nil {
			result.Failures = append(result.Failures, CloudTransferFailure{Key: key, Error: err.Error()})
			continue
		}
		fingerprint, err := task.Fingerprint(a.ctx, target)
		if err != nil || fingerprint.Exists {
			message := "下载目标已被其他程序占用，请重新下载"
			if err != nil {
				message = err.Error()
			}
			result.Failures = append(result.Failures, CloudTransferFailure{Key: key, Error: message})
			continue
		}
		intent := task.ResumeIntent{Schema: 1, Space: space, ObjectKey: object.Path, Remote: remote,
			TargetPath: target, TargetParent: filepath.Dir(target), Target: fingerprint}
		if err := intent.Validate(task.KindCloudDownload, object.Size); err != nil {
			result.Failures = append(result.Failures, CloudTransferFailure{Key: key, Error: "云端文件信息不完整，请刷新重试"})
			continue
		}
		if err := batch.add(task.KindCloudDownload, intent); err != nil {
			return result, err
		}
	}
	result.DirectoryCount = len(layout.directories)
	if err := batch.flush(); err != nil {
		return result, err
	}
	return result, nil
}

func selectedPath(selected map[string]bool, key string) bool {
	for current := key; current != "." && current != ""; current = path.Dir(current) {
		if selected[current] {
			return true
		}
	}
	return false
}

// reserveDownloadDirectory 用原子 mkdir 预留新目录，绝不混入既有目录或覆盖旧文件。
func reserveDownloadDirectory(parent, name string) (string, error) {
	for index := 0; index < 10000; index++ {
		candidate := name
		if index > 0 {
			candidate = fmt.Sprintf("%s (%d)", name, index)
		}
		target := filepath.Join(parent, candidate)
		if err := os.Mkdir(target, 0755); err == nil {
			return target, nil
		} else if !os.IsExist(err) {
			return "", fmt.Errorf("创建下载目录失败：%w", err)
		}
	}
	return "", fmt.Errorf("同名下载目录过多，请整理接收目录后重试")
}

// downloadLayout 把远端目录段逐层映射到安全本地名称，大小写/保留名冲突自动加副本序号。
type downloadLayout struct {
	root        string
	directories map[string]string
	used        map[string]bool
}

func (layout *downloadLayout) directory(key string) (string, error) {
	if key == "." {
		key = ""
	}
	if existing, ok := layout.directories[key]; ok {
		resolved, err := filepath.EvalSymlinks(existing)
		if err != nil || resolved != existing {
			return "", fmt.Errorf("下载目录已变化，请重新下载")
		}
		return existing, nil
	}
	if path.IsAbs(key) || path.Clean(key) != key || key == ".." || strings.HasPrefix(key, "../") || strings.ContainsAny(key, "\\\x00") {
		return "", fmt.Errorf("云端目录路径无效")
	}
	parent, err := layout.directory(path.Dir(key))
	if err != nil {
		return "", err
	}
	target, err := layout.reserveName(parent, path.Base(key), true)
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(target, 0755); err != nil {
		return "", fmt.Errorf("创建子目录失败：%w", err)
	}
	layout.directories[key] = target
	return target, nil
}

func (layout *downloadLayout) file(key string) (string, error) {
	if key == "" || path.IsAbs(key) || path.Clean(key) != key || key == ".." || strings.HasPrefix(key, "../") || strings.ContainsAny(key, "\\\x00") {
		return "", fmt.Errorf("云端文件路径无效")
	}
	parent, err := layout.directory(path.Dir(key))
	if err != nil {
		return "", err
	}
	return layout.reserveName(parent, path.Base(key), false)
}

func (layout *downloadLayout) reserveName(parent, source string, directory bool) (string, error) {
	name, err := safeCloudDownloadName(source)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	if directory {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for index := 0; index < 10000; index++ {
		candidate := name
		if index > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, index, ext)
		}
		target := filepath.Join(parent, candidate)
		// macOS 会把 Unicode 等价名称视作同一个文件，准备阶段也要预留同一身份。
		identity := strings.ToLower(norm.NFC.String(target))
		if layout.used[identity] {
			continue
		}
		if _, err := os.Lstat(target); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		layout.used[identity] = true
		return target, nil
	}
	return "", fmt.Errorf("文件名规范化后冲突过多")
}
