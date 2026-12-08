//go:build windows || darwin

package desktopapp

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"easyshare/internal/account"
	"easyshare/internal/config"
	"easyshare/internal/desktop"
	"easyshare/internal/knowledge"
)

func knowledgeConnectionApp(t *testing.T, coreHandler http.HandlerFunc) *App {
	t.Helper()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/easyshare/service/config" || r.Header.Get("Authorization") != "Bearer account-fixture" {
			t.Errorf("意外的服务发现请求 %s", r.URL.Path)
		}
		io.WriteString(w, `{"code":200,"data":{"knowledgeUrl":"https://knowledge.test"}}`)
	}))
	core := httptest.NewServer(coreHandler)
	t.Cleanup(control.Close)
	t.Cleanup(core.Close)
	return &App{ctx: context.Background(), logger: log.New(io.Discard, "", 0),
		config: config.Config{PlatformBaseURL: control.URL}, client: desktop.NewClient(core.URL, "ipc-fixture"),
		accountSession: &account.Session{Token: "account-fixture", User: account.User{UserID: "71", UserName: "alice"}},
		features:       account.AllFeatures()}
}

func TestKnowledgeStatusMigratesValidSessionToRegisteredServer(t *testing.T) {
	var target atomic.Value
	target.Store("https://old-knowledge.test")
	var registrations, signouts atomic.Int32
	a := knowledgeConnectionApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/knowledge/status":
			json.NewEncoder(w).Encode(knowledge.StatusView{Configured: true, LoggedIn: true, Mode: knowledge.ModeSSO, ServerURL: target.Load().(string), Username: "alice"})
		case "/api/knowledge/logout":
			signouts.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case "/api/knowledge/sso":
			var input struct {
				ServerURL string `json:"serverUrl"`
				Token     string `json:"token"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ServerURL != "https://knowledge.test" || input.Token != "account-fixture" {
				t.Error("迁移必须使用控制面登记的地址和当前客户端票据")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			target.Store(input.ServerURL)
			registrations.Add(1)
			json.NewEncoder(w).Encode(knowledge.StatusView{Configured: true, LoggedIn: true, Mode: knowledge.ModeSSO, ServerURL: input.ServerURL, Username: "alice"})
		case "/api/knowledge/documents":
			if target.Load().(string) != "https://knowledge.test" {
				t.Error("文档请求仍发往旧知识服务")
			}
			io.WriteString(w, `{"documents":[]}`)
		default:
			t.Errorf("意外的知识请求 %s", r.URL.Path)
		}
	})
	status, err := a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || status.ServerURL != "https://knowledge.test" || registrations.Load() != 1 || signouts.Load() != 1 {
		t.Fatalf("有效的旧会话没有自动迁移：status=%+v registrations=%d signouts=%d err=%v", status, registrations.Load(), signouts.Load(), err)
	}
	if _, err = a.KnowledgeDocuments(20); err != nil || registrations.Load() != 1 {
		t.Fatal("迁移后的文档请求需要再次登录或重复登记", err)
	}
}

func TestKnowledgeTargetChangedRespectsRegisteredAndDerivedAddresses(t *testing.T) {
	for _, test := range []struct {
		name, current, target, platform string
		authoritative, changed          bool
	}{
		{"登记地址迁移", "https://old.test", "https://new.test", "http://127.0.0.1:8090", true, true},
		{"同源规范化", "https://knowledge.test/", "https://knowledge.test", "https://account.test", true, false},
		{"保留本地联调", "http://127.0.0.1:9002", "http://127.0.0.1:8000", "http://127.0.0.1:8090", false, false},
		{"保留远端独立地址", "https://knowledge.test", "https://account.test:8000", "https://account.test", false, false},
		{"远端账号纠正旧回环", "http://127.0.0.1:8000", "https://account.test:8000", "https://account.test", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			status := knowledge.StatusView{ServerURL: test.current}
			endpoints := ServiceEndpoints{KnowledgeURL: test.target, PlatformBaseURL: test.platform, KnowledgeURLAuthoritative: test.authoritative}
			if changed := knowledgeTargetChanged(status, endpoints); changed != test.changed {
				t.Fatalf("服务归属变化=%v，期望 %v", changed, test.changed)
			}
		})
	}
}

func TestKnowledgeStatusRecoversMissingUnifiedSession(t *testing.T) {
	connected, registrations := false, 0
	a := knowledgeConnectionApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/knowledge/status":
			json.NewEncoder(w).Encode(knowledge.StatusView{LoggedIn: connected, Mode: knowledge.ModeSSO, ServerURL: "https://knowledge.test", Username: "alice"})
		case "/api/knowledge/sso":
			var input struct {
				ServerURL string `json:"serverUrl"`
				Token     string `json:"token"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Fatal(err)
			}
			if input.Token != "account-fixture" || input.ServerURL != "https://knowledge.test" {
				t.Fatal("统一登录丢失账号或服务目标")
			}
			connected = true
			registrations++
			json.NewEncoder(w).Encode(knowledge.StatusView{Configured: true, LoggedIn: true, Mode: knowledge.ModeSSO, ServerURL: input.ServerURL, Username: "alice"})
		default:
			t.Errorf("意外的知识请求 %s", r.URL.Path)
		}
	})
	status, err := a.KnowledgeStatus()
	if err != nil || !status.LoggedIn || registrations != 1 {
		t.Fatalf("有效客户端账号未恢复知识连接 status=%+v registrations=%d err=%v", status, registrations, err)
	}
	if _, err := a.KnowledgeStatus(); err != nil || registrations != 1 {
		t.Fatal("有效知识连接被重复登记")
	}
}

func TestKnowledgeReadRecoversOnlyExpiredKnowledgeSession(t *testing.T) {
	for _, code := range []string{"knowledge_auth_expired", "knowledge_forbidden"} {
		t.Run(code, func(t *testing.T) {
			requests, registrations := 0, 0
			a := knowledgeConnectionApp(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/knowledge/health":
					requests++
					if requests == 1 {
						w.WriteHeader(http.StatusUnauthorized)
						json.NewEncoder(w).Encode(map[string]string{"code": code, "message": "连接未获授权"})
						return
					}
					io.WriteString(w, `{"documents":3}`)
				case "/api/knowledge/status":
					io.WriteString(w, `{"loggedIn":true,"mode":"sso","username":"alice","serverUrl":"https://knowledge.test"}`)
				case "/api/knowledge/sso":
					registrations++
					io.WriteString(w, `{"configured":true,"loggedIn":true,"mode":"sso","username":"alice","serverUrl":"https://knowledge.test"}`)
				default:
					t.Errorf("意外的知识请求 %s", r.URL.Path)
				}
			})
			_, err := a.KnowledgeHealth()
			if code == "knowledge_auth_expired" {
				if err != nil || requests != 2 || registrations != 1 {
					t.Fatalf("知识连接未自动恢复 requests=%d registrations=%d err=%v", requests, registrations, err)
				}
			} else if err == nil || requests != 1 || registrations != 0 {
				t.Fatal("权限拒绝被重试或当作成功")
			}
		})
	}
}
