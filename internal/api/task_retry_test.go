package api

import (
	"context"
	"easyshare/internal/task"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func retryIntent(t *testing.T) task.ResumeIntent {
	t.Helper()
	name := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(name, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	fp, err := task.Fingerprint(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return task.ResumeIntent{Schema: 1, Space: "personal", ObjectKey: "secret.txt", SourcePath: name, Source: fp}
}

func TestTaskRetryAuthenticatesOwnerAndRejectsForgery(t *testing.T) {
	server, core := taskReviewServer(t)
	intent := retryIntent(t)
	forged := map[string]any{"kind": "cloud_upload", "resumeIntent": intent, "ownerId": "bob"}
	if r := taskReviewRequest(t, core, "alice", "POST", "/api/tasks/resumable", forged); r.Code != 400 {
		t.Fatal(r.Code, r.Body.String())
	}
	forged = map[string]any{"kind": "cloud_upload", "resumeIntent": intent}
	if r := taskReviewRequest(t, core, "", "POST", "/api/tasks/resumable", forged); r.Code != 401 {
		t.Fatal(r.Code)
	}
	r := taskReviewRequest(t, core, "alice", "POST", "/api/tasks/resumable", forged)
	if r.Code != 201 {
		t.Fatal(r.Code, r.Body.String())
	}
	var created task.Task
	if err := json.Unmarshal(r.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	owner, _ := server.taskOwner(context.Background(), "alice")
	if created.OwnerID != owner {
		t.Fatal("未采用实时账号")
	}
	process, _ := task.InspectProcess(os.Getpid())
	input := map[string]any{"process": process}
	for _, token := range []string{"bob", ""} {
		r = taskReviewRequest(t, core, token, "POST", "/api/tasks/"+created.ID+"/retry", input)
		if r.Code != 404 || strings.Contains(r.Body.String(), "secret") {
			t.Fatalf("跨账号泄露: %d %s", r.Code, r.Body.String())
		}
	}
	r = taskReviewRequest(t, core, "alice", "POST", "/api/tasks/"+created.ID+"/retry", input)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	var lease task.AttemptLease
	json.Unmarshal(r.Body.Bytes(), &lease)
	if lease.Token == "" || lease.Task.Resume == nil || lease.Task.Attempt != 1 {
		t.Fatal("领取结果不完整")
	}
	if r = taskReviewRequest(t, core, "alice", "POST", "/api/tasks/"+created.ID+"/retry", input); r.Code != 409 {
		t.Fatal(r.Code)
	}
	if r = taskReviewRequest(t, core, "alice", "PATCH", "/api/tasks/"+created.ID, map[string]string{"status": "failed"}); r.Code != 409 {
		t.Fatal("旧入口绕过领取", r.Code)
	}
	if r = taskReviewRequest(t, core, "bob", "PATCH", "/api/tasks/"+created.ID, map[string]string{"status": "failed"}); r.Code != 404 {
		t.Fatal("旧入口泄露任务", r.Code)
	}
	update := task.AttemptUpdate{Token: lease.Token, Status: task.StatusCompleted, TransferredBytes: 6}
	if r = taskReviewRequest(t, core, "bob", "PATCH", "/api/tasks/"+created.ID+"/attempt", update); r.Code != 404 {
		t.Fatal(r.Code)
	}
	if r = taskReviewRequest(t, core, "invalid", "PATCH", "/api/tasks/"+created.ID+"/attempt", update); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r = taskReviewRequest(t, core, "alice", "PATCH", "/api/tasks/"+created.ID+"/attempt", update); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = taskReviewRequest(t, core, "alice", "GET", "/api/tasks", nil)
	if strings.Contains(r.Body.String(), "sourcePath") || strings.Contains(r.Body.String(), lease.Token) || strings.Contains(r.Body.String(), "resumeIntent") {
		t.Fatal("列表包含执行私有参数")
	}
}

func TestTaskAbandonCapabilityReleasesAfterAccountRevoked(t *testing.T) {
	server, core := taskReviewServer(t)
	intent := retryIntent(t)
	response := taskReviewRequest(t, core, "alice", "POST", "/api/tasks/resumable", map[string]any{"kind": "cloud_upload", "resumeIntent": intent})
	var value task.Task
	json.Unmarshal(response.Body.Bytes(), &value)
	process, _ := task.InspectProcess(os.Getpid())
	response = taskReviewRequest(t, core, "alice", "POST", "/api/tasks/"+value.ID+"/retry", map[string]any{"process": process})
	var lease task.AttemptLease
	json.Unmarshal(response.Body.Bytes(), &lease)
	r := taskReviewRequest(t, core, "bob", "POST", "/api/tasks/"+value.ID+"/abandon", map[string]string{"attemptToken": "wrong"})
	if r.Code != http.StatusNoContent {
		t.Fatal(r.Code)
	}
	got, _ := server.tasks.Get(value.ID)
	if got.Status != task.StatusRunning {
		t.Fatal("伪凭据停止任务")
	}
	r = taskReviewRequest(t, core, "invalid", "POST", "/api/tasks/"+value.ID+"/abandon", map[string]string{"attemptToken": lease.Token})
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 {
		t.Fatal("释放泄露内容")
	}
	got, _ = server.tasks.Get(value.ID)
	if got.Status != task.StatusInterrupted || !got.Retryable {
		t.Fatal("撤权后未释放")
	}
}
