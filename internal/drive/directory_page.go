package drive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

// DirectoryQuery 只描述员工选择的目录、筛选和排序；存储前缀仍由控制面决定。
type DirectoryQuery struct {
	Directory string `json:"directory"`
	Query     string `json:"query"`
	Sort      string `json:"sort"`
	Direction string `json:"direction"`
	Filter    string `json:"filter"`
	Kind      string `json:"kind"`
	Cursor    string `json:"cursor"`
	Limit     int    `json:"limit"`
}

// DirectoryPage 不返回虚构总数；hasMore 与下一游标共同证明还有后续页。
type DirectoryPage struct {
	Items        []Object  `json:"items"`
	NextCursor   string    `json:"nextCursor"`
	HasMore      bool      `json:"hasMore"`
	Indexing     bool      `json:"indexing"`
	SpaceVersion FlexInt64 `json:"spaceVersion"`
	StarredPaths []string  `json:"starredPaths"`
	Legacy       bool      `json:"legacy"`
}

// NormalizeDirectoryQuery 在桥接前统一边界，避免不同客户端默默选择不同的排序。
func NormalizeDirectoryQuery(query DirectoryQuery) (DirectoryQuery, error) {
	query.Directory = strings.Trim(strings.TrimSpace(query.Directory), "/")
	query.Query = strings.TrimSpace(query.Query)
	if query.Sort == "" {
		query.Sort = "lastModified"
	}
	if query.Direction == "" {
		query.Direction = "desc"
	}
	if query.Filter == "" {
		query.Filter = "all"
	}
	if query.Kind == "" {
		query.Kind = "all"
	}
	if query.Limit == 0 {
		query.Limit = 100
	}
	if len([]rune(query.Directory)) > 768 || len([]rune(query.Query)) > 160 || query.Limit < 1 || query.Limit > 200 || len(query.Cursor) > 4096 {
		return query, fmt.Errorf("目录查询参数超出范围")
	}
	for _, part := range strings.Split(query.Directory, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") || part == "" && query.Directory != "" {
			return query, fmt.Errorf("目录路径无效")
		}
	}
	if query.Sort != "name" && query.Sort != "size" && query.Sort != "lastModified" || query.Direction != "asc" && query.Direction != "desc" ||
		query.Filter != "all" && query.Filter != "starred" && query.Filter != "recent" || query.Kind != "all" && query.Kind != "directories" ||
		query.Kind == "directories" && (query.Filter != "all" || query.Query != "") {
		return query, fmt.Errorf("目录筛选或排序无效")
	}
	return query, nil
}

// DirectoryPage 按协商能力选择协议；真实分页失败不能伪装成旧接口成功。
func (c *Client) DirectoryPage(ctx context.Context, token, space string, query DirectoryQuery) (DirectoryPage, error) {
	var result DirectoryPage
	space = normalizeSpace(space)
	if err := ValidateSpace(space); err != nil {
		return result, err
	}
	query, err := NormalizeDirectoryQuery(query)
	if err != nil {
		return result, err
	}
	if !c.PagedDirectoryListing {
		return c.legacyDirectoryPage(ctx, token, space, query)
	}
	values := url.Values{"space": {space}, "directory": {query.Directory}, "query": {query.Query}, "sort": {query.Sort},
		"direction": {query.Direction}, "filter": {query.Filter}, "kind": {query.Kind}, "cursor": {query.Cursor}, "limit": {strconv.Itoa(query.Limit)}}
	if err := c.call(ctx, http.MethodGet, "/easyshare/drive/objects/page?"+values.Encode(), token, nil, &result); err != nil {
		return result, fmt.Errorf("读取目录页: %w", err)
	}
	if result.Items == nil || len(result.Items) > query.Limit || result.HasMore && result.NextCursor == "" || !result.HasMore && result.NextCursor != "" ||
		result.Indexing && (len(result.Items) != 0 || result.HasMore) {
		return DirectoryPage{}, fmt.Errorf("目录分页响应不完整，请刷新重试")
	}
	if result.Items == nil {
		result.Items = []Object{}
	}
	return result, nil
}

// 老控制面仍可使用，完整列举留在 Go 侧，返回 WebView 的条目始终有界。
// 此兼容路径没有服务端分页的性能收益，不缓存跨账号或跨请求的授权结果。
func (c *Client) legacyDirectoryPage(ctx context.Context, token, space string, query DirectoryQuery) (DirectoryPage, error) {
	objects, err := c.ObjectsWithDirs(ctx, token, space)
	if err != nil {
		return DirectoryPage{}, err
	}
	stars, err := c.Stars(ctx, token, space)
	if err != nil {
		return DirectoryPage{}, fmt.Errorf("读取目录收藏: %w", err)
	}
	sort.Strings(stars)
	starSet := make(map[string]bool, len(stars))
	for _, key := range stars {
		starSet[key] = true
	}
	recentSet := map[string]bool{}
	if query.Filter == "recent" {
		recents, err := c.Recents(ctx, token, space, 50)
		if err != nil {
			return DirectoryPage{}, err
		}
		for _, key := range recents {
			recentSet[key] = true
		}
	}
	folders := map[string]Object{}
	directoryRows := map[string]Object{}
	files := []Object{}
	prefix := query.Directory
	if prefix != "" {
		prefix += "/"
	}
	for _, object := range objects {
		if object.Directory || strings.HasSuffix(object.Path, "/") {
			directoryRows[strings.TrimRight(object.Path, "/")] = object
		}
	}
	for i, object := range objects {
		if i%500 == 0 && ctx.Err() != nil {
			return DirectoryPage{}, ctx.Err()
		}
		key := strings.TrimRight(object.Path, "/")
		isDirectory := object.Directory || key != object.Path
		if query.Filter != "all" && (isDirectory || query.Filter == "starred" && !starSet[key] || query.Filter == "recent" && !recentSet[key]) {
			continue
		}
		if query.Filter == "all" && !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := strings.TrimPrefix(key, prefix)
		if query.Query == "" && query.Filter == "all" && (isDirectory || strings.Contains(rest, "/")) {
			name := strings.SplitN(rest, "/", 2)[0]
			if name == "" {
				continue
			}
			directory := prefix + name
			folder, exists := directoryRows[directory]
			if !exists {
				folder = Object{Path: directory, EffectiveRole: "read"}
			}
			folder.Path = directory
			folder.Directory = true
			folders[directory] = folder
			continue
		}
		if isDirectory || query.Kind == "directories" || !strings.Contains(strings.ToLower(path.Base(key)), strings.ToLower(query.Query)) {
			continue
		}
		object.Path = key
		files = append(files, object)
	}
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		order := 0
		switch query.Sort {
		case "name":
			order = strings.Compare(strings.ToLower(path.Base(a.Path)), strings.ToLower(path.Base(b.Path)))
		case "size":
			if a.Size < b.Size {
				order = -1
			} else if a.Size > b.Size {
				order = 1
			}
		default:
			order = a.LastModified.Compare(b.LastModified)
		}
		if order == 0 {
			if a.FileId < b.FileId {
				order = -1
			} else if a.FileId > b.FileId {
				order = 1
			} else {
				order = strings.Compare(a.Path, b.Path)
			}
		}
		if query.Direction == "desc" {
			return order > 0
		}
		return order < 0
	})
	directories := make([]string, 0, len(folders))
	for directory := range folders {
		directories = append(directories, directory)
	}
	sort.Strings(directories)
	items := make([]Object, 0, len(directories)+len(files))
	for _, directory := range directories {
		items = append(items, folders[directory])
	}
	items = append(items, files...)
	intent := query
	intent.Cursor = ""
	encoded, err := json.Marshal(struct {
		Space string
		Query DirectoryQuery
		Items []Object
		Stars []string
	}{space, intent, items, stars})
	if err != nil {
		return DirectoryPage{}, err
	}
	hash := sha256.New()
	hash.Write([]byte(c.baseURL))
	hash.Write([]byte{0})
	hash.Write([]byte(token))
	hash.Write([]byte{0})
	hash.Write(encoded)
	fingerprint := hex.EncodeToString(hash.Sum(nil))
	position := 0
	if query.Cursor != "" {
		var saved struct {
			Fingerprint string `json:"fingerprint"`
			Position    int    `json:"position"`
		}
		data, decodeErr := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(query.Cursor, "legacy:"))
		if !strings.HasPrefix(query.Cursor, "legacy:") || decodeErr != nil || json.Unmarshal(data, &saved) != nil || saved.Fingerprint != fingerprint || saved.Position < 0 || saved.Position >= len(items) {
			return DirectoryPage{}, fmt.Errorf("DRIVE_DIRECTORY_RESET_REQUIRED：目录已更新，请重新读取第一页")
		}
		position = saved.Position
	}
	end := min(position+query.Limit, len(items))
	result := DirectoryPage{Items: items[position:end], HasMore: end < len(items), Legacy: true, StarredPaths: []string{}}
	for _, item := range result.Items {
		if starSet[item.Path] {
			result.StarredPaths = append(result.StarredPaths, item.Path)
		}
	}
	if result.HasMore {
		cursor, err := json.Marshal(struct {
			Fingerprint string `json:"fingerprint"`
			Position    int    `json:"position"`
		}{fingerprint, end})
		if err != nil {
			return DirectoryPage{}, err
		}
		result.NextCursor = "legacy:" + base64.RawURLEncoding.EncodeToString(cursor)
	}
	return result, nil
}
