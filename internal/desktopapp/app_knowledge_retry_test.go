//go:build windows || darwin

package desktopapp

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"easyshare/internal/account"
)

func TestKnowledgeRetryFacadeCarriesIdentityAndPrecondition(t *testing.T) {
	app := taskScopeReviewApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/knowledge/jobs/job-1/retry" || r.Header.Get("Authorization") != "Bearer ipc-fixture" || r.Header.Get("X-EasyShare-Account-Token") != "alice" {
			t.Errorf("retry identity lost: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 1 || body["expected_retry_count"] != float64(0) {
			t.Error(body)
		}
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"id":"job-1","status":"completed","retry_count":1}`)
	})
	result, err := app.KnowledgeRetryJob("job-1", 0)
	if err != nil || result.ID != "job-1" || result.Status != "completed" || result.RetryCount != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestKnowledgeRetryFacadeDropsPreviousAccountResult(t *testing.T) {
	var app *App
	app = taskScopeReviewApp(t, func(w http.ResponseWriter, r *http.Request) {
		app.accountMu.Lock()
		app.accountSession = &account.Session{Token: "bob"}
		app.accountMu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"id":"old-private-job","filename":"old-private.pdf","retry_count":1}`)
	})
	result, err := app.KnowledgeRetryJob("job-1", 0)
	if err == nil || result.ID != "" || result.Filename != "" {
		t.Fatalf("stale result=%+v err=%v", result, err)
	}
}

func TestKnowledgeRetryFacadeDoesNotTurnDenialIntoSuccess(t *testing.T) {
	app := taskScopeReviewApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"code":"knowledge_document_error","message":"refresh task"}`)
	})
	result, err := app.KnowledgeRetryJob("job-1", 0)
	if err == nil || err.Error() != "refresh task" || result.ID != "" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
