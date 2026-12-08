package account

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// CollaborationCreate 为部门与项目团队开通独立文档空间。
type CollaborationCreate struct {
	SpaceType   string `json:"spaceType"`
	SpaceName   string `json:"spaceName"`
	Description string `json:"description"`
	DeptID      string `json:"deptId,omitempty"`
	OwnerID     string `json:"ownerId,omitempty"`
	QuotaBytes  int64  `json:"quotaBytes"`
}

// CollaborationUpdate 负责人可改名称与用途，容量与停用仍由超管裁决。
type CollaborationUpdate struct {
	SpaceName   string  `json:"spaceName"`
	Description string  `json:"description"`
	QuotaBytes  *int64  `json:"quotaBytes,omitempty"`
	Status      *string `json:"status,omitempty"`
}

// CollaborationMember 的 source 区分固定负责人、自动部门与明确邀请。
type CollaborationMember struct {
	MemberType string `json:"memberType"`
	MemberID   string `json:"memberId"`
	Permission string `json:"permission"`
	Name       string `json:"name"`
	Source     string `json:"source"`
}

func collaborationPath(id string) (string, error) {
	if err := validateUserID(id); err != nil {
		return "", err
	}
	value, err := strconv.ParseInt(id, 10, 64)
	if err != nil || value <= 1 || id[0] == '0' {
		return "", fmt.Errorf("协同空间标识无效")
	}
	return "/easyshare/space/" + id, nil
}

// CreateCollaboration 调用管理员开通入口；服务端同时核验当前超管资格。
func (c *Client) CreateCollaboration(ctx context.Context, token string, body CollaborationCreate) (*Space, error) {
	var result Space
	if err := c.postValue(ctx, "/easyshare/space/admin/collaboration", token, body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CollaborationMembers 读取当前空间管理员可维护的成员，不能列举其它空间。
func (c *Client) CollaborationMembers(ctx context.Context, token, spaceID string) ([]CollaborationMember, error) {
	endpoint, err := collaborationPath(spaceID)
	if err != nil {
		return nil, err
	}
	var result []CollaborationMember
	err = c.getJSON(ctx, endpoint+"/members", token, &result)
	return result, err
}

// CollaborationCandidates 有界搜索有效组织成员供项目邀请。
func (c *Client) CollaborationCandidates(ctx context.Context, token, spaceID, keyword string) ([]SharedMember, error) {
	endpoint, err := collaborationPath(spaceID)
	if err != nil {
		return nil, err
	}
	var result []SharedMember
	err = c.getJSON(ctx, endpoint+"/candidates?limit=20&keyword="+url.QueryEscape(keyword), token, &result)
	return result, err
}

// GrantCollaboration 修改或撤销显式成员，自动部门与负责人由控制面保护。
func (c *Client) GrantCollaboration(ctx context.Context, token, spaceID, memberType, memberID, permission string) error {
	endpoint, err := collaborationPath(spaceID)
	if err != nil {
		return err
	}
	if err = validateUserID(memberID); err != nil {
		return err
	}
	return c.postValue(ctx, endpoint+"/members", token, map[string]string{"memberType": memberType, "userId": memberID, "permission": permission}, nil)
}

// UpdateCollaboration 修改空间资料，控制面保留容量与停用的管理员边界。
func (c *Client) UpdateCollaboration(ctx context.Context, token, spaceID string, body CollaborationUpdate) error {
	endpoint, err := collaborationPath(spaceID)
	if err != nil {
		return err
	}
	return c.putValue(ctx, endpoint, token, body, nil)
}
