package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQueryUsersKeepsUnicodeFiltersPaginationAndStringIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/easyshare/admin/users" || query.Get("pageNum") != "2" || query.Get("pageSize") != "30" ||
			query.Get("keyword") != "王_强 & 技术" || query.Get("status") != "0" {
			t.Errorf("成员查询参数错误：%s", r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("成员目录请求未携带账号会话")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"total":61,"rows":[{"userId":"1876001234567890123","userName":"wang_qiang","nickName":"王强","status":"0"}]}}`))
	}))
	defer server.Close()
	page, err := New(server.URL).QueryUsers(context.Background(), "test-token", UserQuery{PageNum: 2, PageSize: 30, Keyword: " 王_强 & 技术 ", Status: "0"})
	if err != nil || page.Total != 61 || len(page.Rows) != 1 || page.Rows[0].UserID != "1876001234567890123" {
		t.Fatalf("目录分页或成员标识错误：%+v / %v", page, err)
	}
}

func TestSetUserDepartmentPreservesLargeIDsAndSupportsUnassigned(t *testing.T) {
	requested := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/easyshare/admin/users/1876001234567890123/department" || r.Header.Get("Authorization") != "Bearer proof" {
			t.Errorf("部门设置请求错误：%s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		requested = append(requested, body["deptId"])
		_, _ = w.Write([]byte(`{"code":200,"msg":"操作成功"}`))
	}))
	defer server.Close()
	for _, deptID := range []string{"1876001234567890999", ""} {
		if err := New(server.URL).SetUserDepartment(context.Background(), "proof", "1876001234567890123", deptID); err != nil {
			t.Fatal(err)
		}
	}
	if len(requested) != 2 || requested[0] != "1876001234567890999" || requested[1] != "" {
		t.Fatalf("部门标识被转换：%v", requested)
	}
}

func TestSetUserDepartmentRejectsMalformedIDsBeforeRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("非法部门设置仍发出请求") }))
	defer server.Close()
	for _, ids := range [][2]string{{"", ""}, {"42", "0"}, {"042", "103"}, {"42", "../103"}, {"42", "9223372036854775808"}} {
		if err := New(server.URL).SetUserDepartment(context.Background(), "proof", ids[0], ids[1]); err == nil {
			t.Errorf("非法标识未拒绝：%v", ids)
		}
	}
}

func TestQueryUsersRejectsInvalidFiltersWithoutRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
	defer server.Close()
	for _, query := range []UserQuery{{PageNum: 100001}, {Status: "../../admin"}, {Keyword: strings.Repeat("名", 101)}} {
		if _, err := New(server.URL).QueryUsers(context.Background(), "test-token", query); err == nil {
			t.Errorf("非法查询未拒绝：%+v", query)
		}
	}
	if requests != 0 {
		t.Fatalf("非法查询仍发起了 %d 次请求", requests)
	}
}
