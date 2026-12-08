package account

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// UserQuery 按姓名或账号查找成员；分页和状态筛选由控制面统一裁决。
type UserQuery struct {
	PageNum  int    `json:"pageNum"`
	PageSize int    `json:"pageSize"`
	Keyword  string `json:"keyword"`
	Status   string `json:"status"`
}

func (c *Client) QueryUsers(ctx context.Context, token string, query UserQuery) (*UserPage, error) {
	query.Keyword = strings.TrimSpace(query.Keyword)
	query.Status = strings.TrimSpace(query.Status)
	if query.PageNum < 1 {
		query.PageNum = 1
	}
	if query.PageSize < 1 || query.PageSize > 100 {
		query.PageSize = 30
	}
	if query.PageNum > 100000 || utf8.RuneCountInString(query.Keyword) > 100 ||
		(query.Status != "" && query.Status != "0" && query.Status != "1") {
		return nil, fmt.Errorf("成员查询条件无效")
	}
	values := url.Values{}
	values.Set("pageNum", fmt.Sprint(query.PageNum))
	values.Set("pageSize", fmt.Sprint(query.PageSize))
	values.Set("keyword", query.Keyword)
	values.Set("status", query.Status)
	var page UserPage
	if err := c.getJSON(ctx, "/easyshare/admin/users?"+values.Encode(), token, &page); err != nil {
		return nil, fmt.Errorf("查询成员：%w", err)
	}
	return &page, nil
}

// SetUserDepartment 调整成员所属部门，空串表示未分配；稳定标识始终按字符串透传。
func (c *Client) SetUserDepartment(ctx context.Context, token, userID, deptID string) error {
	userID, deptID = strings.TrimSpace(userID), strings.TrimSpace(deptID)
	if userID == "" {
		return fmt.Errorf("成员标识不能为空")
	}
	for _, id := range []string{userID, deptID} {
		if id == "" {
			continue
		}
		value, err := strconv.ParseInt(id, 10, 64)
		if err != nil || value <= 0 || id != strconv.FormatInt(value, 10) {
			return fmt.Errorf("成员或部门标识无效")
		}
	}
	if err := c.putValue(ctx, "/easyshare/admin/users/"+userID+"/department", token, map[string]string{"deptId": deptID}, nil); err != nil {
		return fmt.Errorf("调整成员部门：%w", err)
	}
	return nil
}
