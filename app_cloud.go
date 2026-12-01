// 桌面端云盘核心操作：列举、预览、目录、删除、改名、移动、星标、回收站、分享与版本。
package main

import (
	"crypto/md5"
	"easyshare/internal/cloud"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/driveerr"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// driveClient 返回云盘客户端与当前登录用户的 JWT。未登录或未配置控制面时报错。
func (a *App) driveClient() (*drive.Client, string, error) {
	base := strings.TrimSpace(a.config.PlatformBaseURL)
	if base == "" {
		return nil, "", fmt.Errorf("未配置账号服务地址")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token == "" {
		return nil, "", fmt.Errorf("请先登录后再使用网盘")
	}
	client := drive.New(base)
	capabilities, err := client.Capabilities(a.ctx, session.Token)
	if err != nil {
		return nil, "", err
	}
	if !a.taskSessionCurrent(session) {
		return nil, "", staleProfileError()
	}
	client.VerifyUploadCommit = capabilities.UploadCommitVerification
	// 大文件会话持久化目录：与 config.json 同级（数据根），进程重启后同指纹
	// 文件自动续传（断点续传的"断点"落在本机，服务端会话状态由控制面记账）
	client.Sessions = drive.NewSessionStore(filepath.Join(filepath.Dir(a.configPath), "upload-sessions"))
	return client, session.Token, nil
}

// driveObjectToFile 把控制面返回的对象转成前端已在用的 cloud.File。
// 控制面不返回 contentType（S3 列举本就没有），按扩展名推断。
func driveObjectToFile(object drive.Object) cloud.File {
	// 前端沿用尾斜杠目录视图；服务器的Directory才是持久目录身份，不创建标记对象。
	if object.Directory {
		object.Path = strings.TrimSuffix(object.Path, "/") + "/"
	}
	contentType := cloud.ContentTypeForKey(object.Path)
	// 目录标记对象的 Path 带尾斜杠（"photos/"）：Base 前先去掉，
	// 否则不同平台上对尾斜杠的处理不一致，Name 可能带上斜杠
	name := filepath.Base(strings.TrimRight(object.Path, "/"))
	return cloud.File{
		Key:          object.Path,
		Name:         name,
		Size:         object.Size,
		ContentType:  contentType,
		LastModified: object.LastModified,
		PreviewKind:  cloud.DetectPreviewKind(contentType, object.Path),
		FileId:       object.FileId.Int64(),
		CreatedAt:    object.CreatedAt,
		UploadByName: object.UploadByName,
		VersionId:    object.VersionId.Int64(),
	}
}

// DriveFileVo 前端动作身份全程按字符串传递，避免雪花ID经过JS数字。
type DriveFileVo struct {
	Key           string            `json:"key"`
	Name          string            `json:"name"`
	Size          int64             `json:"size"`
	LastModified  time.Time         `json:"lastModified"`
	FileID        string            `json:"fileId"`
	VersionID     string            `json:"versionId"`
	UploadByName  string            `json:"uploadByName"`
	EffectiveRole string            `json:"effectiveRole,omitempty"`
	ContentType   string            `json:"contentType"`
	PreviewKind   cloud.PreviewKind `json:"previewKind"`
	CreatedAt     *time.Time        `json:"createdAt,omitempty"`
}

// CloudListInSpace 列举所选空间；不复用含数字ID的旧个人盘响应。
func (a *App) CloudListInSpace(space string) ([]DriveFileVo, error) {
	if err := validateDriveSpace(space); err != nil {
		return nil, err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	objects, err := client.ObjectsWithDirs(a.ctx, token, space)
	if err != nil {
		return nil, err
	}
	files := make([]DriveFileVo, 0, len(objects))
	for _, object := range objects {
		key := object.Path
		if object.Directory {
			key = strings.TrimSuffix(key, "/") + "/"
		}
		files = append(files, DriveFileVo{Key: key, Name: path.Base(strings.TrimSuffix(key, "/")), Size: object.Size,
			LastModified: object.LastModified, FileID: strconv.FormatInt(object.FileId.Int64(), 10),
			VersionID: strconv.FormatInt(object.VersionId.Int64(), 10), UploadByName: object.UploadByName, EffectiveRole: object.EffectiveRole,
			ContentType: cloud.ContentTypeForKey(key), PreviewKind: cloud.DetectPreviewKind(cloud.ContentTypeForKey(key), key), CreatedAt: object.CreatedAt})
	}
	return files, nil
}

// validateDriveSpace 只接受明确空间，不能把拼错空间默默当个人盘。
func validateDriveSpace(space string) error {
	if space != drive.SpacePersonal && space != drive.SpaceShared {
		return errors.New("未知空间类型")
	}
	return nil
}

func (a *App) CloudList() ([]cloud.File, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	// 带目录列举：网盘页要把空文件夹也显示出来（目录标记对象）。
	// 其他出口（挂载盘 / WebDAV / 快搜）继续走不带目录的 Objects，行为不变。
	objects, err := client.ObjectsWithDirs(a.ctx, token, drive.SpacePersonal)
	if err != nil {
		a.reportError("cloud list", err)
		return nil, err
	}
	files := make([]cloud.File, 0, len(objects))
	for _, object := range objects {
		files = append(files, driveObjectToFile(object))
	}
	return files, nil
}

// SharedFileVo 共享空间文件条目（管理页「文件访问角色」卡的数据源）。
// fileId 是雪花 ID，**必须按字符串下发**（KI-21：cloud.File 的 number 形式
// fileId 经 JS number 往返会撞值，不能用）。
type SharedFileVo struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	UploadByName string `json:"uploadByName"`
	FileID       string `json:"fileId"`
}

// SharedFileList 列举共享空间对象（含目录标记），带 fileId（字符串）与上传者。
// 供管理页「文件访问角色」卡选文件用：成员角色按 fileId 定位，路径不行
// （改名/移动会换路径，fileId 稳定）。可见性由控制面按四档梯子裁剪。
func (a *App) SharedFileList() ([]SharedFileVo, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	objects, err := client.ObjectsWithDirs(a.ctx, token, drive.SpaceShared)
	if err != nil {
		a.reportError("shared file list", err)
		return nil, err
	}
	files := make([]SharedFileVo, 0, len(objects))
	for _, object := range objects {
		files = append(files, SharedFileVo{
			Key:          object.Path,
			Name:         filepath.Base(strings.TrimRight(object.Path, "/")),
			Size:         object.Size,
			UploadByName: object.UploadByName,
			FileID:       strconv.FormatInt(object.FileId.Int64(), 10),
		})
	}
	return files, nil
}

// CloudPreview 返回文件的安全预览能力。
// 图片/PDF 交给 WebView2 直接加载控制面签发的预签名 URL；文本内容由本进程限量读入后内联。
// SVG 等可含主动内容的类型在 DetectPreviewKind 里已归为 unsupported，不会拿到 URL。
func (a *App) CloudPreview(key string) (cloud.Preview, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return cloud.Preview{}, err
	}
	contentType := cloud.ContentTypeForKey(key)
	preview := cloud.Preview{
		Key:         key,
		Name:        filepath.Base(key),
		ContentType: contentType,
		Kind:        cloud.DetectPreviewKind(contentType, key),
	}

	switch preview.Kind {
	case cloud.PreviewImage, cloud.PreviewPDF:
		url, presignErr := client.PresignGet(a.ctx, token, drive.SpacePersonal, key)
		if presignErr != nil {
			a.reportError("cloud preview", presignErr)
			return cloud.Preview{}, presignErr
		}
		preview.ContentURL = url
		if size, sizeErr := a.driveObjectSize(client, token, key); sizeErr == nil {
			preview.Size = size
		}
	case cloud.PreviewText:
		body, size, openErr := client.Open(a.ctx, token, drive.SpacePersonal, key)
		if openErr != nil {
			a.reportError("cloud preview", openErr)
			return cloud.Preview{}, openErr
		}
		defer body.Close()
		if size > 0 {
			preview.Size = size
		}
		if fillErr := cloud.FillTextPreview(&preview, body); fillErr != nil {
			a.reportError("cloud preview", fillErr)
			return cloud.Preview{}, fillErr
		}
	default:
		if size, sizeErr := a.driveObjectSize(client, token, key); sizeErr == nil {
			preview.Size = size
		}
	}
	return preview, nil
}

// driveObjectSize 从控制面列举结果里取对象大小。
// 预签名 URL 不暴露元数据，而控制面暂无单对象 stat 接口，故按列举匹配。
func (a *App) driveObjectSize(client *drive.Client, token, key string) (int64, error) {
	objects, err := client.Objects(a.ctx, token, drive.SpacePersonal)
	if err != nil {
		return 0, err
	}
	for _, object := range objects {
		if object.Path == key {
			return object.Size, nil
		}
	}
	return 0, fmt.Errorf("对象不存在：%s", key)
}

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

// expectedVersionFor 返回上传时带回给控制面的版本指针。
//
// 语义：0 = 我认为这个路径还不存在；n>0 = 我看到的是第 n 版。
// 必须返回指针而不是值，nil 与 0 在服务端是两个语义（nil = 旧客户端不校验）。
func expectedVersionFor(versions map[string]int64, key string) *int64 {
	if v, ok := versions[key]; ok {
		return &v
	}
	zero := int64(0)
	return &zero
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

// failTask 把一个任务标记为失败，并写入错误三件套（路线图切片 7）。
//
// 三个字段缺一个，用户看到的就只是「失败」：
//   - error       人读文本（中文，直接展示）
//   - errorCode   业务码（稳定字符串，工单/埋点/日志检索用）
//   - systemCode  系统码（HTTP 状态 / OS 错误号；没有就空）
//
// 分类走 internal/driveerr.Classify（只从已有信息推断，不改变行为）。
func (a *App) failTask(core *desktop.Client, taskID string, err error) {
	triple := driveerr.Classify(err)
	// 调用点显式标注的分类优先：本地写盘失败在中文文案里未必带
	// 英文 errno / "permission denied"，不让它掉进 UNKNOWN。
	if code := driveerr.CodeOf(err); code != "" {
		triple.Code = code
	}
	message, code, system := triple.Format()
	patch := map[string]any{
		"status": "failed",
		"error":  message,
	}
	if code != "" {
		patch["errorCode"] = code
	}
	if system != "" {
		patch["systemCode"] = system
	}
	_ = core.PatchTask(a.ctx, taskID, patch)
	a.logger.Printf("task %s failed: %s", taskID, triple.Error())
}

// fileContentMD5 整文件读算十六进制 MD5（与 internal/drive 上传路径同口径）。
func fileContentMD5(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := md5.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// CloudMkdir 在网盘当前目录下新建文件夹。
//
// targetDir 语义与 CloudUploadPaths 一致。通过与Windows写回相同的持久目录接口创建，
// 不再用对象存储零字节标记伪造目录；同名文件必须由服务端拒绝。
//
// 重复创建同名文件夹幂等成功，与本地文件系统行为对齐——用户为点第二次
// 「新建文件夹」先手动删一次，是不可接受的交互。
//
// name 只接受单段名：与 CloudRename 同款校验，拒绝分隔符与 ..
// （新建不该顺手把目录建到别处去）。
func (a *App) CloudMkdir(targetDir, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("文件夹名不能为空")
	}
	if strings.ContainsAny(name, `/\`) {
		return errors.New("文件夹名不能包含路径分隔符")
	}
	if name == "." || name == ".." {
		return errors.New("文件夹名不合法")
	}
	dir := strings.Trim(strings.TrimSpace(targetDir), "/")
	if dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") {
		return errors.New("目标目录不合法")
	}
	target := name
	if dir != "" {
		target = path.Join(dir, name)
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	if _, err := client.CreateDirectory(a.ctx, token, drive.SpacePersonal, target); err != nil {
		a.reportError("cloud mkdir", err)
		return err
	}
	return nil
}

func (a *App) CloudDelete(key string) error {
	if handled, err := a.deleteNativeCloudKey(key); handled {
		a.reportError("cloud delete", err)
		a.cloudMutationChanged()
		return err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	// 保留上游主窗口递归目录删除；新目录有身份时带fileId，旧marker仍按路径兼容。
	if strings.HasSuffix(key, "/") {
		objects, listErr := client.Objects(a.ctx, token, drive.SpacePersonal)
		if listErr != nil {
			return listErr
		}
		var directoryID int64
		for _, object := range objects {
			if object.Path == strings.TrimSuffix(key, "/") && object.Directory {
				directoryID = object.FileId.Int64()
				break
			}
		}
		if directoryID > 0 {
			err = client.DeleteTreeByFileID(a.ctx, token, drive.SpacePersonal, directoryID, key)
		} else {
			err = client.DeleteTree(a.ctx, token, drive.SpacePersonal, key)
		}
	} else {
		// 软删（P1 回收站）：控制面置 state='recycled'，对象保留，可经回收站还原
		err = client.Delete(a.ctx, token, drive.SpacePersonal, key)
	}
	a.reportError("cloud delete", err)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}

// CloudDeleteInSpace 共享文件删除不借用个人空间路径；目录动作暂不开放。
func (a *App) CloudDeleteInSpace(space, key string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	if space == drive.SpacePersonal {
		return a.CloudDelete(key)
	}
	if strings.HasSuffix(key, "/") {
		return errors.New("共享目录请逐文件管理")
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	if err = client.Delete(a.ctx, token, space, key); err != nil {
		return err
	}
	a.cloudMutationChanged()
	return nil
}

// CloudRename 重命名文件（只改同目录下的末段名），底层复用控制面 /move。
//
// 刻意只做「改名」不做「移动」：跨目录移动是另一个语义（会改变路径层级、
// 可能与目标目录同名冲突），混在一个方法里会让调用方分不清自己触发了什么。
//
// key 是空间内相对路径（cloud.File.Key），不是 S3 物理键。
func (a *App) CloudRename(key, newName string) error {
	return a.CloudRenameInSpace(drive.SpacePersonal, key, newName)
}

// CloudRenameInSpace 改名只改变所选空间中的末段文件名。
func (a *App) CloudRenameInSpace(space, key, newName string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	name := strings.TrimSpace(newName)
	if name == "" {
		return errors.New("文件名不能为空")
	}
	// 拒绝路径分隔符：改名不该顺手把文件搬到别的目录去
	if strings.ContainsAny(name, `/\`) {
		return errors.New("文件名不能包含路径分隔符")
	}
	if name == path.Base(key) {
		return nil
	}
	target := path.Join(path.Dir(key), name)
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	err = client.Move(a.ctx, token, space, key, target)
	a.reportError("cloud rename", err)
	return err
}

// CloudMove 把文件移到另一个目录（文件名保持不变）。
//
// 与 CloudRename 的分工：rename 动末段名、位置不变；move 动目录、名字不变。
// 底层同为控制面 /move（服务端复制+删源，**fileId 不变**，分享链接与任务引用不失效），
// 拆成两个导出方法只是为了「调用点能表达出用户到底想干什么」，避免一个方法混两种语义。
//
// targetDir 是空间内相对目录（” 或 '/' 表示根）。
func (a *App) CloudMove(key, targetDir string) error {
	name := path.Base(key)
	dir := strings.Trim(strings.TrimSpace(targetDir), "/")
	// 拒绝向上逃逸：路径是相对空间的，出现 .. 说明调用方拼错了
	if dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") {
		return errors.New("目标目录不合法")
	}
	target := name
	if dir != "" {
		target = path.Join(dir, name)
	}
	if target == key {
		// 原地不动：不必惊动服务端（也避免一次无意义的复制+删源）
		return nil
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	err = client.Move(a.ctx, token, drive.SpacePersonal, key, target)
	a.reportError("cloud move", err)
	return err
}

// CloudStar 设置或取消星标。
//
// 星标是「用户 × 路径」的标记，不挂 fileId——同名文件删掉重建会换 fileId，
// 但用户认知里星标的还是那个位置。
func (a *App) CloudStar(key string, starred bool) error {
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	err = client.Star(a.ctx, token, drive.SpacePersonal, key, starred)
	a.reportError("cloud star", err)
	return err
}

// CloudStars 取当前空间的星标路径列表。
func (a *App) CloudStars() ([]string, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	return client.Stars(a.ctx, token, drive.SpacePersonal)
}

// CloudTouch 记录一次最近访问。
//
// 刻意不返回 error：这是埋点，记录失败不该让「打开文件」这件事跟着失败。
func (a *App) CloudTouch(key string) {
	client, token, err := a.driveClient()
	if err != nil {
		return
	}
	_ = client.Touch(a.ctx, token, drive.SpacePersonal, key)
}

// CloudRecents 取最近访问路径（时间倒序）。
func (a *App) CloudRecents(limit int) ([]string, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	return client.Recents(a.ctx, token, drive.SpacePersonal, limit)
}

// CloudRecycleList 列举个人空间回收站。
//
// ⚠️ 出参的 fileId 是**十进制字符串**，不是数字——这是一个必须守住的边界。
//
// 雪花 ID 是 19 位，超出 JS 安全整数 2^53-1。RuoYi 因此把 Long 序列化成字符串
// （Go 侧用 drive.FlexInt64 收下），但**跨 Wails 边界时又变回了 JSON number**：
// 前端拿到的是被静默截断的值，再传回来就查不到任何行。
// 实测本机 13 行真实 ID 经一次往返**全部改变**（known-issues.md KI-21）。
//
// 所以 JS 边界上只用字符串：能无损表示 19 位整数的最小改动，
// 也是控制面本身的选择（前后端在这件事上不该有两套表示法）。
func (a *App) CloudRecycleList() ([]drive.RecycleEntryView, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	entries, err := client.RecycleList(a.ctx, token, drive.SpacePersonal)
	a.reportError("cloud recycle list", err)
	if err != nil {
		return nil, err
	}
	views := make([]drive.RecycleEntryView, 0, len(entries))
	for _, entry := range entries {
		views = append(views, entry.View())
	}
	return views, nil
}

// CloudRecycleRestore 按 fileId 还原到原位置；原位置被占用时错误透出冲突说明。
//
// fileID 是十进制字符串（理由见 CloudRecycleList）：JS 侧没有那个整数的精确值，
// 收 number 就等于收一个已经错了的值。
func (a *App) CloudRecycleRestore(fileID string) error {
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	safe, capabilityErr := client.SupportsSafeRecycle(a.ctx, token, drive.SpacePersonal)
	if capabilityErr != nil {
		return capabilityErr
	}
	if safe {
		result, restoreErr := client.RestoreOperation(a.ctx, token, drive.SpacePersonal, id)
		err = restoreErr
		if err == nil {
			err = a.restoreNativeCloudResult(result)
		}
	} else {
		err = client.RecycleRestore(a.ctx, token, drive.SpacePersonal, id)
	}
	a.reportError("cloud recycle restore", err)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}

// CloudRecyclePurge 按 fileId 彻底删除（摘行 + 删对象，不可还原）。
func (a *App) CloudRecyclePurge(fileID string) error {
	id, err := drive.ParseFileID(fileID)
	if err != nil {
		return err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	err = client.RecyclePurge(a.ctx, token, drive.SpacePersonal, id)
	a.reportError("cloud recycle purge", err)
	if err == nil {
		a.cloudMutationChanged()
	}
	return err
}

// CloudShare 生成可分享的链接。
//
// 当前实现返回控制面签发的预签名下载 URL，其有效期由控制面统一约束
// （easyshare.drive.get-expiry，默认 10 分钟），**不接受调用方指定的小时数**——
// 长效外链需要控制面提供独立的分享接口（可撤销、可审计），属后续阶段。
func (a *App) CloudShare(key string, expiryHours int) (string, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return "", err
	}
	url, err := client.PresignGet(a.ctx, token, drive.SpacePersonal, key)
	a.reportError("cloud share", err)
	return url, err
}

// CloudShareLink 创建**长效且可撤销**的分享链接。
//
// 与 CloudShare 的区别：后者是 10 分钟就失效、也收不回的预签名地址，
// 只适合「马上要下载一次」；发给同事/客户的链接必须是这一条——它落到
// es_share 表，能撤销、能设有效期、能统计访问。
//
// expiresHours <= 0 时由控制面取默认 7 天，上限 30 天。
func (a *App) CloudShareLink(key string, expiresHours int) (*drive.ShareLink, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	link, err := client.CreateShare(a.ctx, token, drive.SpacePersonal, key, expiresHours)
	a.reportError("cloud share link", err)
	return link, err
}

// CloudShares 列出我创建的分享（含已撤销与已过期）。
func (a *App) CloudShares() ([]drive.ShareLink, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	return client.Shares(a.ctx, token)
}

// CloudRevokeShare 撤销一条分享，立即生效。
func (a *App) CloudRevokeShare(shareID string) (bool, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return false, err
	}
	ok, err := client.RevokeShare(a.ctx, token, shareID)
	a.reportError("cloud revoke share", err)
	return ok, err
}

// CloudVersions 某个文件的历史版本（版本号倒序）。
//
// 只有被覆盖过的文件才有历史：留档发生在 presign-put 那一刻，
// 首次上传没有旧内容可留，返回空数组是正常结果。
func (a *App) CloudVersions(key string) ([]drive.VersionEntry, error) {
	client, token, err := a.driveClient()
	if err != nil {
		return nil, err
	}
	return client.Versions(a.ctx, token, drive.SpacePersonal, key)
}

// CloudRestoreVersion 回滚到指定版本。
//
// 控制面会先把当前内容留档再覆盖，所以这个动作本身也可撤销。
func (a *App) CloudRestoreVersion(key string, versionID int64) error {
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	err = client.RestoreVersion(a.ctx, token, drive.SpacePersonal, key, versionID)
	a.reportError("cloud restore version", err)
	return err
}
