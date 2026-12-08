package drive

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 普通员工的雪花账号由控制面序列化为字符串，版本列表不能因此整页解析失败。
func TestVersionsPreserveSnowflakeAuthorAcrossTheBridge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("space") != "1876001234567890003" {
			t.Error("版本查询丢失协同空间")
		}
		_, _ = w.Write([]byte(`{"code":200,"data":[{"versionId":1,"fileSize":12,"createdBy":"1876001234567890123"},{"versionId":2,"fileSize":24,"createdBy":1},{"versionId":3,"fileSize":36,"createdBy":null}]}`))
	}))
	defer server.Close()
	entries, err := New(server.URL).Versions(context.Background(), "proof", "1876001234567890003", "工作记录.md")
	if err != nil || len(entries) != 3 {
		t.Fatalf("版本列表解析失败：%v", err)
	}
	if entries[0].CreatedBy != "1876001234567890123" || entries[1].CreatedBy != "1" || entries[2].CreatedBy != "" {
		t.Fatalf("版本作者标识错误：%v", entries)
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"createdBy":"1876001234567890123"`) {
		t.Fatal("Wails 边界把作者标识转成了不安全数字")
	}
}
