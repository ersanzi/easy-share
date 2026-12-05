package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// null 表示存活探针未执行统计，经过 Go 网关仍须保留，真实零则保持零。
func TestClientHealthUnknownCounts(t *testing.T) {
	for _, body := range []string{`{"records":null,"documents":null,"llm":"configured"}`, `{"records":0,"documents":0,"llm":"configured"}`} {
		t.Run(body, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer remote.Close()
			health, err := NewClient(remote.URL).HealthWithTimeout(context.Background(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			output, err := json.Marshal(health)
			if err != nil {
				t.Fatal(err)
			}
			expected := `"documents":0`
			if strings.Contains(body, "null") {
				expected = `"documents":null`
			}
			if !strings.Contains(string(output), expected) {
				t.Fatalf("count state lost: %s", output)
			}
		})
	}
}
