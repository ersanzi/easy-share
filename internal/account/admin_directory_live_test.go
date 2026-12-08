package account

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 只读取本任务控制面，核验真实 SQL、雪花标识和非管理员拒绝；不使用企业会话。
func TestLiveAdminUserDirectory(t *testing.T) {
	fixturePath := os.Getenv("EASYSHARE_MEMBER_DIRECTORY_LIVE_ACCESS")
	if fixturePath == "" {
		t.Skip("需要本任务独立控制面会话")
	}
	var fixture struct {
		Admin    struct{ BaseURL, Token string }
		Sessions []struct{ BaseURL, Token, UserID string }
	}
	data, err := os.ReadFile(fixturePath)
	if err != nil || json.Unmarshal(data, &fixture) != nil || len(fixture.Sessions) != 3 || fixture.Admin.BaseURL != "http://127.0.0.1:36091" {
		t.Fatal("成员目录验收会话不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := New(fixture.Admin.BaseURL)
	member, err := client.SessionInfo(ctx, fixture.Sessions[0].Token)
	if err != nil {
		t.Fatal("独立成员身份验证失败", err)
	}
	matching, err := client.QueryUsers(ctx, fixture.Admin.Token, UserQuery{PageNum: 1, PageSize: 30, Keyword: member.User.UserName, Status: "0"})
	if err != nil || matching.Total != 1 || len(matching.Rows) != 1 || matching.Rows[0].UserID != member.User.UserID {
		t.Fatal("真实姓名/账号查询或字符串成员标识不一致", err)
	}
	first, err := client.QueryUsers(ctx, fixture.Admin.Token, UserQuery{PageNum: 1, PageSize: 1})
	if err != nil || first.Total < 2 || len(first.Rows) != 1 {
		t.Fatal("真实目录第一页读取失败", err)
	}
	second, err := client.QueryUsers(ctx, fixture.Admin.Token, UserQuery{PageNum: 2, PageSize: 1})
	if err != nil || second.Total != first.Total || len(second.Rows) != 1 || second.Rows[0].UserID == first.Rows[0].UserID {
		t.Fatal("真实目录分页重复或总数不一致", err)
	}
	if _, err = client.QueryUsers(ctx, fixture.Sessions[0].Token, UserQuery{PageNum: 1, PageSize: 30}); err == nil {
		t.Fatal("非管理员能读取完整管理目录")
	}
	proof, _ := json.MarshalIndent(map[string]any{"source": "真实控制面 + PostgreSQL", "query": true, "pagination": true, "stringIdentity": true, "nonAdminDenied": true, "total": first.Total}, "", "  ")
	if err = os.WriteFile(filepath.Join("..", "..", "build", "diag", "member-delivery-live", "admin-directory-proof.json"), proof, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("真实成员查询、分页、字符串身份与非管理员拒绝通过")
}
