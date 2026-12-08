package account

import (
	"context"
	"fmt"
	"net/url"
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
