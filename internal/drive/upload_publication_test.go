package drive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// 小型旧测试共用明确的确认路由；其他路由仍由各自测试断言。
func publicationReply(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/easyshare/drive/upload-session/complete" {
		return false
	}
	io.WriteString(w, `{"code":200,"data":{"fileId":"9007199254740993"}}`)
	return true
}

func TestUploadRequiresPublicationAndRetriesOnlyConfirmation(t *testing.T) {
	for _, scenario := range []string{"lost-confirmation", "empty-receipt", "rejected", "legacy", "unsafe-dedup"} {
		t.Run(scenario, func(t *testing.T) {
			var puts, prepares, confirms atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/easyshare/drive/presign-put":
					prepares.Add(1)
					var request map[string]any
					if json.NewDecoder(r.Body).Decode(&request) != nil || request["commitProtocol"] != float64(2) {
						t.Error("missing publication protocol")
					}
					data := map[string]any{"url": "http://" + r.Host + "/isolated-stage", "sessionId": "9007199254740993", "commitProtocol": 2}
					if scenario == "legacy" {
						delete(data, "sessionId")
						delete(data, "commitProtocol")
					}
					if scenario == "unsafe-dedup" {
						data["deduped"] = true
					}
					json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": data})
				case "/isolated-stage":
					puts.Add(1)
					body, _ := io.ReadAll(r.Body)
					if string(body) != "abc" {
						t.Errorf("PUT lost content: %q", body)
					}
				case "/easyshare/drive/upload-session/complete":
					n := confirms.Add(1)
					var request struct {
						SessionID FlexInt64
						Parts     []PartETag
					}
					if json.NewDecoder(r.Body).Decode(&request) != nil || request.SessionID.Int64() != 9007199254740993 || request.Parts == nil || len(request.Parts) != 0 {
						t.Error("confirmation lost exact intent")
					}
					if scenario == "rejected" || scenario == "lost-confirmation" && n == 1 {
						io.WriteString(w, `{"code":500,"msg":"confirmation unavailable"}`)
					} else if scenario == "empty-receipt" {
						io.WriteString(w, `{"code":200}`)
					} else {
						publicationReply(w, r)
					}
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
			}))
			defer server.Close()
			err := New(server.URL).Upload(context.Background(), "token", SpacePersonal, "a.txt", strings.NewReader("abc"), 3)
			if (err == nil) != (scenario == "lost-confirmation") {
				t.Fatalf("unexpected outcome: %v", err)
			}
			if prepares.Load() != 1 {
				t.Fatal("confirmation retry must not obtain another PUT URL")
			}
			if scenario == "legacy" || scenario == "unsafe-dedup" {
				if puts.Load() != 0 || confirms.Load() != 0 {
					t.Fatal("unsafe server must not receive bytes")
				}
			} else if puts.Load() != 1 {
				t.Fatal("confirmation retry re-uploaded content")
			}
		})
	}
}

func TestUploadFileProgressDoesNotConsumeRetryReader(t *testing.T) {
	var puts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicationReply(w, r) {
			return
		}
		if r.URL.Path == "/easyshare/drive/presign-put" {
			json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"url": "http://" + r.Host + "/put", "sessionId": 9, "commitProtocol": 2}})
			return
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "abcdef" {
			t.Errorf("retry body: %q", body)
		}
		if puts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := New(server.URL).UploadFile(context.Background(), "token", SpacePersonal, "file.txt", path, func(sent, total int64) {
		if sent > total {
			t.Error("progress overflow")
		}
	}); err != nil {
		t.Fatal(err)
	}
	if puts.Load() != 2 {
		t.Fatal("did not exercise retry")
	}
}

func TestSessionStoreSeparatesAuthorityAndImmutableUser(t *testing.T) {
	dir := t.TempDir()
	first := NewScopedSessionStore(dir, "https://one.example/", "21")
	same := NewScopedSessionStore(dir, "https://one.example", "21")
	otherUser := NewScopedSessionStore(dir, "https://one.example", "22")
	otherServer := NewScopedSessionStore(dir, "https://two.example", "21")
	s := &sessionState{SessionID: 9, PartSize: 8, Space: SpacePersonal, Path: "a.txt", Size: 1, ModTime: 1}
	if err := first.Save(s); err != nil {
		t.Fatal(err)
	}
	if same.Load(SpacePersonal, "a.txt", 1, 1) == nil {
		t.Fatal("same account lost resume")
	}
	if otherUser.Load(SpacePersonal, "a.txt", 1, 1) != nil || otherServer.Load(SpacePersonal, "a.txt", 1, 1) != nil {
		t.Fatal("resume leaked across account")
	}
	if NewScopedSessionStore(dir, "https://one.example", "") != nil {
		t.Fatal("unowned session must not be claimed")
	}
}
