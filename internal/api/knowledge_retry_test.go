package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"easyshare/internal/config"
	"easyshare/internal/knowledge"
	"easyshare/internal/task"
)

func knowledgeRetryServer(t *testing.T, remoteHandler http.HandlerFunc) (*httptest.Server, *knowledge.Service) {
	t.Helper()
	remote := httptest.NewServer(remoteHandler)
	t.Cleanup(remote.Close)
	service := knowledge.NewService(knowledge.NewStore(filepath.Join(t.TempDir(), "knowledge.json")))
	if err := service.SignIn(knowledge.Session{ServerURL: remote.URL, Token: "knowledge-token", Mode: knowledge.ModePassword}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(config.Config{APIToken: "ipc-token"}, task.NewStore())
	server.ConfigureKnowledge(service)
	core := httptest.NewServer(server.httpServer.Handler)
	t.Cleanup(core.Close)
	return core, service
}

func TestKnowledgeRetryPreservesActionableFailures(t *testing.T) {
	for _, status := range []int{401, 403, 404, 409, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			core, service := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				io.WriteString(w, `{"detail":"retry denied"}`)
			})
			code, body := knowledgeRequest(t, http.MethodPost, core.URL+"/api/knowledge/jobs/job-1/retry", "ipc-token", map[string]int{"expected_retry_count": 0})
			if code != status {
				t.Fatalf("status lost: %d %v", code, body)
			}
			if status != 401 && body["message"] != "retry denied" {
				t.Fatal(body)
			}
			if (service.Current().Token == "") != (status == 401) {
				t.Fatal("wrong session invalidated")
			}
		})
	}
}

func TestKnowledgeRetryRejectsMalformedPreconditionsBeforeUpstream(t *testing.T) {
	core, _ := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid request reached knowledge server") })
	for _, body := range []string{
		"", "{}", "null", `{"expected_retry_count":null}`,
		`{"expected_retry_count":-1}`, `{"expected_retry_count":1.5}`,
		`{"expected_retry_count":"0"}`, `{"expected_retry_count":0,"owner":"other"}`,
		`{"expected_retry_count":0} {}`, strings.Repeat(" ", 4096) + "{}",
	} {
		req, err := http.NewRequest(http.MethodPost, core.URL+"/api/knowledge/jobs/job-1/retry", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer ipc-token")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 400 {
			t.Errorf("invalid input accepted: %d", response.StatusCode)
		}
	}
}

func TestKnowledgeRetryRequiresIPCAndKnowledgeSessions(t *testing.T) {
	core, service := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("unauthenticated request reached knowledge server")
	})
	path := core.URL + "/api/knowledge/jobs/job-1/retry"
	code, _ := knowledgeRequest(t, http.MethodPost, path, "wrong-ipc-token", map[string]int{"expected_retry_count": 0})
	if code != 401 {
		t.Fatalf("IPC status %d", code)
	}
	if err := service.SignOut(); err != nil {
		t.Fatal(err)
	}
	code, _ = knowledgeRequest(t, http.MethodPost, path, "ipc-token", map[string]int{"expected_retry_count": 0})
	if code != 401 {
		t.Fatalf("knowledge status %d", code)
	}
}

func TestKnowledgeRetryRejectsStaleSSOCallerBeforeUpstream(t *testing.T) {
	core, service := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) { t.Error("wrong identity reached knowledge server") })
	session := service.Current()
	session.Mode = knowledge.ModeSSO
	if err := service.SignIn(session); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "old-account-token"} {
		req, _ := http.NewRequest(http.MethodPost, core.URL+"/api/knowledge/jobs/job-1/retry", strings.NewReader(`{"expected_retry_count":0}`))
		req.Header.Set("Authorization", "Bearer ipc-token")
		req.Header.Set(taskAccountHeader, token)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 409 {
			t.Fatalf("stale identity status %d", response.StatusCode)
		}
	}
}

func TestKnowledgeRetryDropsLateResultAndLateErrorAfterAccountSwitch(t *testing.T) {
	for _, status := range []int{202, 401, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var service *knowledge.Service
			core, current := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) {
				next := service.Current()
				next.Token = "new-account-token"
				if err := service.SignIn(next); err != nil {
					t.Error(err)
				}
				w.WriteHeader(status)
				io.WriteString(w, `{"id":"old-private-task","filename":"old-secret.pdf","detail":"old-secret.pdf"}`)
			})
			service = current
			code, body := knowledgeRequest(t, http.MethodPost, core.URL+"/api/knowledge/jobs/job-1/retry", "ipc-token", map[string]int{"expected_retry_count": 0})
			if code != 409 || body["code"] != "knowledge_session_changed" || strings.Contains(fmtBody(body), "old-secret") {
				t.Fatalf("late data escaped: %d %v", code, body)
			}
			if service.Current().Token != "new-account-token" {
				t.Fatal("late 401 cleared new account")
			}
		})
	}
}

func fmtBody(body map[string]any) string { data, _ := json.Marshal(body); return string(data) }

func TestKnowledgeDocumentsKeepRetryAndPreviousReadableVersion(t *testing.T) {
	core, _ := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"documents":[{"job_id":"job-1","status":"failed","can_retry":true,"retry_count":2,"ready":true,"read_version_id":"previous-success"}]}`)
	})
	code, body := knowledgeRequest(t, http.MethodGet, core.URL+"/api/knowledge/documents", "ipc-token", nil)
	if code != 200 {
		t.Fatal(code)
	}
	documents := body["documents"].([]any)
	row := documents[0].(map[string]any)
	if row["can_retry"] != true || row["retry_count"] != float64(2) || row["ready"] != true || row["read_version_id"] != "previous-success" {
		t.Fatalf("lifecycle fields lost: %v", row)
	}
}

func TestKnowledgeRetryPreservesZeroPreconditionAndTaskResult(t *testing.T) {
	core, _ := knowledgeRetryServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/jobs/job-1/retry" || r.Header.Get("Authorization") != "Bearer knowledge-token" {
			t.Errorf("unexpected retry request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 1 || body["expected_retry_count"] != float64(0) {
			t.Errorf("zero precondition must be sent: %v", body)
		}
		w.WriteHeader(http.StatusAccepted)
		// 重放请求可能已再次失败，网关不得伪造排队成功。
		io.WriteString(w, `{"id":"job-1","file_id":"f1","version_id":"v2","filename":"file.pdf","status":"failed","stage":"extract","progress":10,"retry_count":1,"error_code":"extract_failed","error_message":"retry failed","object_key":"private-source","owner":"alice"}`)
	})
	code, body := knowledgeRequest(t, http.MethodPost, core.URL+"/api/knowledge/jobs/job-1/retry", "ipc-token", map[string]int{"expected_retry_count": 0})
	if code != http.StatusAccepted || body["id"] != "job-1" || body["status"] != "failed" || body["retry_count"] != float64(1) || body["error_code"] != "extract_failed" || body["error_message"] != "retry failed" {
		t.Fatalf("retry response: %d %v", code, body)
	}
	if _, leaked := body["object_key"]; leaked {
		t.Fatal("source locator leaked")
	}
}
