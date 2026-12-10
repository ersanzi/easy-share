//go:build windows || darwin

package desktopapp

import (
	"path"
	"strconv"
	"strings"

	"easyshare/internal/cloud"
	"easyshare/internal/drive"
)

// DriveDirectoryPageVo 沿用字符串身份，目录页不经过旧个人盘的数字 ID 模型。
type DriveDirectoryPageVo struct {
	Items        []DriveFileVo `json:"items"`
	NextCursor   string        `json:"nextCursor"`
	HasMore      bool          `json:"hasMore"`
	Indexing     bool          `json:"indexing"`
	Legacy       bool          `json:"legacy"`
	StarredPaths []string      `json:"starredPaths"`
}

// CloudDirectoryPage 在读取结束再次核验登录身份，迟到结果不能交给新账号。
func (a *App) CloudDirectoryPage(space string, query drive.DirectoryQuery) (DriveDirectoryPageVo, error) {
	var result DriveDirectoryPageVo
	if err := validateDriveSpace(space); err != nil {
		return result, err
	}
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	client, token, err := a.driveClient()
	if err != nil {
		return result, err
	}
	page, err := client.DirectoryPage(a.ctx, token, space, query)
	if !a.taskSessionCurrent(session) {
		return result, staleProfileError()
	}
	if err != nil {
		return result, err
	}
	result = DriveDirectoryPageVo{Items: make([]DriveFileVo, 0, len(page.Items)), NextCursor: page.NextCursor,
		HasMore: page.HasMore, Indexing: page.Indexing, Legacy: page.Legacy, StarredPaths: page.StarredPaths}
	for _, object := range page.Items {
		result.Items = append(result.Items, driveObjectToVo(object))
	}
	return result, nil
}

func driveObjectToVo(object drive.Object) DriveFileVo {
	key := object.Path
	if object.Directory {
		key = strings.TrimSuffix(key, "/") + "/"
	}
	contentType := cloud.ContentTypeForKey(key)
	return DriveFileVo{Key: key, Name: path.Base(strings.TrimSuffix(key, "/")), Size: object.Size,
		LastModified: object.LastModified, FileID: strconv.FormatInt(object.FileId.Int64(), 10),
		VersionID: strconv.FormatInt(object.VersionId.Int64(), 10), UploadByName: object.UploadByName,
		EffectiveRole: object.EffectiveRole, ContentType: contentType,
		PreviewKind: cloud.DetectPreviewKind(contentType, key), CreatedAt: object.CreatedAt}
}
