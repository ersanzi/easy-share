//go:build windows || darwin

package desktopapp

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"easyshare/internal/drive"
	"easyshare/internal/driveerr"
)

// CloudSelectedMutation 传递选择时的身份，字符串保持雪花 ID 无损；账号字段只是换号守卫。
type CloudSelectedMutation struct {
	Space          string `json:"space"`
	Key            string `json:"key"`
	FileID         string `json:"fileId"`
	VersionID      string `json:"versionId"`
	ExpectedUserID string `json:"expectedUserId"`
	TargetDir      string `json:"targetDir"`
	OperationID    string `json:"operationId"`
	Recursive      bool   `json:"recursive,omitempty"`
}

func (a *App) selectedMutationClient(input CloudSelectedMutation) (*drive.Client, string, int64, int64, error) {
	if err := validateDriveSpace(input.Space); err != nil {
		return nil, "", 0, 0, err
	}
	key := input.Key
	if input.Recursive {
		key = strings.TrimSuffix(key, "/")
	}
	if key == "" || path.IsAbs(key) || path.Clean(key) != key || key == ".." || strings.HasPrefix(key, "../") || strings.ContainsAny(key, "\\\x00") {
		return nil, "", 0, 0, fmt.Errorf("文件选择路径无效")
	}
	fileID, idErr := strconv.ParseInt(input.FileID, 10, 64)
	version, versionErr := strconv.ParseInt(input.VersionID, 10, 64)
	if idErr != nil || versionErr != nil || fileID <= 0 || version < 0 {
		return nil, "", 0, 0, fmt.Errorf("文件选择信息不完整，请刷新后重新选择")
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || input.ExpectedUserID == "" || session.User.UserID != input.ExpectedUserID {
		return nil, "", 0, 0, staleProfileError()
	}
	client, token, err := a.driveClient()
	if err != nil {
		return nil, "", 0, 0, err
	}
	if session.Token != token || !a.taskSessionCurrent(session) {
		return nil, "", 0, 0, staleProfileError()
	}
	return client, token, fileID, version, nil
}

// CloudDeleteSelected 复用安全回收协议；回执不明时查询同一个操作，不按当前路径重删。
func (a *App) CloudDeleteSelected(input CloudSelectedMutation) error {
	client, token, fileID, version, err := a.selectedMutationClient(input)
	if err != nil {
		return err
	}
	result, deleteErr := client.DeleteOperation(a.ctx, token, input.Space, fileID, input.Key, &version, input.OperationID, input.Recursive)
	if deleteErr != nil {
		var queryErr error
		result, queryErr = client.QueryRecycleOperation(a.ctx, token, input.Space, fileID, input.OperationID)
		if queryErr != nil {
			a.reportError("selected delete result not confirmed", errors.Join(deleteErr, queryErr))
			return selectedMutationDisplayError("删除", deleteErr)
		}
	}
	if result == nil || result.Status != "recycled" {
		if result != nil && result.Status == "restored" {
			return fmt.Errorf("本次删除已被还原，请刷新后重新选择，未再次删除")
		}
		return fmt.Errorf("原删除操作尚未确认回收，请稍后重试")
	}
	a.cloudMutationChanged()
	return nil
}

// CloudMoveSelected 目标目录是本次动作的快照；文件 ID 和版本由服务端在事务内核对。
func (a *App) CloudMoveSelected(input CloudSelectedMutation) error {
	client, token, fileID, version, err := a.selectedMutationClient(input)
	if err != nil {
		return err
	}
	dir := strings.Trim(input.TargetDir, "/")
	if strings.ContainsAny(dir, "\\:\x00") || dir != "" && (path.Clean(dir) != dir || dir == ".." || strings.HasPrefix(dir, "../")) {
		return fmt.Errorf("目标目录无效")
	}
	target := path.Join(dir, path.Base(input.Key))
	if err := client.MoveSelected(a.ctx, token, input.Space, input.Key, target, fileID, version); err != nil {
		a.reportError("selected cloud move", err)
		if strings.Contains(err.Error(), "HTTP 404") {
			return fmt.Errorf("云盘服务暂不支持安全移动，请联系管理员升级服务端")
		}
		return selectedMutationDisplayError("移动", err)
	}
	a.cloudMutationChanged()
	return nil
}

// UI 给出文件与可执行的下一步；原操作编号、服务地址及完整诊断仍保存在日志里。
func selectedMutationDisplayError(operation string, err error) error {
	if errors.Is(err, drive.ErrSafeRecycleUnsupported) {
		return fmt.Errorf("云盘服务暂不支持安全删除，请联系管理员升级服务端")
	}
	if driveerr.Classify(err).Code == driveerr.CodeNetwork {
		return fmt.Errorf("网络连接中断，%s结果暂未确认，请稍后重试未完成项", operation)
	}
	cause := err
	for errors.Unwrap(cause) != nil {
		cause = errors.Unwrap(cause)
	}
	return fmt.Errorf("%s未完成：%w", operation, cause)
}
