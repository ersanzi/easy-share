package account

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PermissionBaseline 只决定尚未初始化的账号，不更改既有显式授权。
type PermissionBaseline struct {
	Revision  int64 `json:"revision"`
	Knowledge bool  `json:"knowledge"`
	Meeting   bool  `json:"meeting"`
	Drive     bool  `json:"drive"`
	Shared    bool  `json:"shared"`
	Plugin    bool  `json:"plugin"`
}

// PermissionAuditQuery 不接受客户端声明管理范围，ID 保持十进制字符串。
type PermissionAuditQuery struct {
	Limit        int    `json:"limit"`
	BeforeID     string `json:"beforeId,omitempty"`
	TargetUserID string `json:"targetUserId,omitempty"`
	ActorID      string `json:"actorId,omitempty"`
	Action       string `json:"action,omitempty"`
	FromTime     string `json:"fromTime,omitempty"`
	ToTime       string `json:"toTime,omitempty"`
}
type PermissionAuditFlags struct {
	Knowledge *bool `json:"knowledge"`
	Meeting   *bool `json:"meeting"`
	Drive     *bool `json:"drive"`
	Shared    *bool `json:"shared"`
	Plugin    *bool `json:"plugin"`
}

// PermissionAuditItem 只有安全投影，不定义原始审计、姓名、路径或令牌字段。
type PermissionAuditItem struct {
	AuditID           string                `json:"auditId"`
	ActorID           *string               `json:"actorId"`
	Action            string                `json:"action"`
	TargetID          *string               `json:"targetId"`
	TargetUserID      *string               `json:"targetUserId"`
	CreateTime        string                `json:"createTime"`
	BeforePermissions *PermissionAuditFlags `json:"beforePermissions"`
	AfterPermissions  *PermissionAuditFlags `json:"afterPermissions"`
}
type PermissionAuditPage struct {
	Items        []PermissionAuditItem `json:"items"`
	NextBeforeID *string               `json:"nextBeforeId"`
	HasMore      bool                  `json:"hasMore"`
}

// PermissionAuditExport 每次只导出一页，不在后台无界遍历。
type PermissionAuditExport struct {
	CSV          string  `json:"csv"`
	NextBeforeID *string `json:"nextBeforeId"`
	HasMore      bool    `json:"hasMore"`
}
type PermissionResolution struct {
	Permissions      FeatureFlags `json:"permissions"`
	PermissionSource string       `json:"permissionSource"`
	BaselineRevision *int64       `json:"baselineRevision"`
}
type PermissionHandoverAssets struct {
	PersonalActiveFiles     int64 `json:"personalActiveFiles"`
	PersonalRecycledFiles   int64 `json:"personalRecycledFiles"`
	PersonalRegisteredBytes int64 `json:"personalRegisteredBytes"`
	SharedUploadedFiles     int64 `json:"sharedUploadedFiles"`
	ExplicitSpaceGrants     int64 `json:"explicitSpaceGrants"`
	ExplicitFileGrants      int64 `json:"explicitFileGrants"`
}
type PermissionHandoverSummary struct {
	UserID            string                   `json:"userId"`
	Status            string                   `json:"status"`
	DeptID            *string                  `json:"deptId"`
	Permission        PermissionResolution     `json:"permission"`
	AdminScope        string                   `json:"adminScope"`
	AssignedRoleCount int64                    `json:"assignedRoleCount"`
	Assets            PermissionHandoverAssets `json:"assets"`
	AssetCoverage     string                   `json:"assetCoverage"`
	TransferSupported bool                     `json:"transferSupported"`
}

var permissionAuditActions = map[string]bool{
	"feature.save": true, "role.assign": true, "role.save": true, "role.delete": true,
	"baseline.save": true, "baseline.initialize": true, "space.grant": true, "space.revoke": true,
	"file.members.replace": true, "file.member.remove": true, "file.visibility": true,
}

// ValidPermissionID 校验 Java Long 边界，绝不转换成浮点数。
func ValidPermissionID(id string) bool {
	if id == "" || len(id) > 19 || id[0] == '0' {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0
}
func permissionLocalTime(value string) (time.Time, error) {
	// 时间原样传递，不接受时区后缀，也不转换成 UTC。
	if len(value) == 16 {
		return time.Parse("2006-01-02T15:04", value)
	}
	return time.Parse("2006-01-02T15:04:05.999999999", value)
}

// Values 为所有 IPC 层统一编码查询。
func (q PermissionAuditQuery) Values() (url.Values, error) {
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, governanceError(400)
	}
	values := url.Values{"limit": {strconv.Itoa(limit)}}
	for key, id := range map[string]string{"beforeId": q.BeforeID, "targetUserId": q.TargetUserID, "actorId": q.ActorID} {
		if id != "" {
			if !ValidPermissionID(id) {
				return nil, governanceError(400)
			}
			values.Set(key, id)
		}
	}
	if q.Action != "" {
		if !permissionAuditActions[q.Action] {
			return nil, governanceError(400)
		}
		values.Set("action", q.Action)
	}
	var from, to time.Time
	var err error
	if q.FromTime != "" {
		from, err = permissionLocalTime(q.FromTime)
		if err != nil {
			return nil, governanceError(400)
		}
		values.Set("fromTime", q.FromTime)
	}
	if q.ToTime != "" {
		to, err = permissionLocalTime(q.ToTime)
		if err != nil {
			return nil, governanceError(400)
		}
		values.Set("toTime", q.ToTime)
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		return nil, governanceError(400)
	}
	return values, nil
}

// UnmarshalJSON 拒绝漏字段/null，不能把遗漏误当作关闭。
func (p *PermissionBaseline) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Revision  json.RawMessage `json:"revision"`
		Knowledge *bool           `json:"knowledge"`
		Meeting   *bool           `json:"meeting"`
		Drive     *bool           `json:"drive"`
		Shared    *bool           `json:"shared"`
		Plugin    *bool           `json:"plugin"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Knowledge == nil || wire.Meeting == nil || wire.Drive == nil || wire.Shared == nil || wire.Plugin == nil {
		return governanceError(400)
	}
	revision, err := permissionInteger(wire.Revision)
	if err != nil {
		return governanceError(400)
	}
	*p = PermissionBaseline{revision, *wire.Knowledge, *wire.Meeting, *wire.Drive, *wire.Shared, *wire.Plugin}
	return p.Validate()
}
func (p PermissionBaseline) Validate() error {
	if p.Revision < 1 || p.Revision > 9007199254740991 || (p.Shared && !p.Drive) {
		return governanceError(400)
	}
	return nil
}
func permissionInteger(raw json.RawMessage) (int64, error) {
	value := strings.TrimSpace(string(raw))
	if strings.HasPrefix(value, "\"") {
		if json.Unmarshal(raw, &value) != nil {
			return 0, governanceError(502)
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, governanceError(502)
	}
	return n, nil
}
func (p *PermissionAuditPage) validate(limit int, beforeID string) error {
	if p.Items == nil || len(p.Items) > limit || (p.HasMore && (len(p.Items) == 0 || p.NextBeforeID == nil)) {
		return governanceError(502)
	}
	previous := int64(0)
	if beforeID != "" {
		previous, _ = strconv.ParseInt(beforeID, 10, 64)
	}
	for _, row := range p.Items {
		if !ValidPermissionID(row.AuditID) || (!permissionAuditActions[row.Action] && row.Action != "other") {
			return governanceError(502)
		}
		current, _ := strconv.ParseInt(row.AuditID, 10, 64)
		if previous != 0 && current >= previous {
			return governanceError(502)
		}
		previous = current
		for _, id := range []*string{row.ActorID, row.TargetUserID} {
			if id != nil && !ValidPermissionID(*id) {
				return governanceError(502)
			}
		}
		if row.TargetID != nil && !permissionTargetID(*row.TargetID) {
			return governanceError(502)
		}
		if _, err := permissionLocalTime(row.CreateTime); err != nil {
			return governanceError(502)
		}
	}
	if p.HasMore {
		if *p.NextBeforeID != p.Items[len(p.Items)-1].AuditID {
			return governanceError(502)
		}
	} else if p.NextBeforeID != nil {
		return governanceError(502)
	}
	return nil
}
func permissionTargetID(value string) bool {
	parts := strings.Split(value, ":")
	switch len(parts) {
	case 1:
		return ValidPermissionID(value)
	case 2:
		return (parts[0] == "user" || parts[0] == "dept") && ValidPermissionID(parts[1])
	case 3:
		return ValidPermissionID(parts[0]) && (parts[1] == "user" || parts[1] == "dept") && ValidPermissionID(parts[2])
	}
	return false
}
