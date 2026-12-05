package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easyshare/internal/task"
)

func TestTaskRetryBatchRejectsWholeInvalidRequest(t *testing.T) {
	server, core := taskReviewServer(t)
	item := task.ResumableTaskInput{Kind: task.KindCloudUpload, BatchID: "folder", Resume: retryIntent(t)}
	valid, _ := json.Marshal(task.ResumableTaskBatch{Tasks: []task.ResumableTaskInput{item, item}})
	bad := item
	bad.Resume.ObjectKey = "../escape"
	badBody, _ := json.Marshal(task.ResumableTaskBatch{Tasks: []task.ResumableTaskInput{item, bad}})
	tooMany := make([]task.ResumableTaskInput, task.ResumableTaskBatchLimit+1)
	for i := range tooMany {
		tooMany[i] = item
	}
	tooManyBody, _ := json.Marshal(task.ResumableTaskBatch{Tasks: tooMany})
	for _, body := range []string{string(badBody), `{"tasks":[]}`, `{"tasks":null}`, string(tooManyBody), string(valid) + ` {}`, strings.Replace(string(valid), `"kind":`, `"ownerId":"bob","kind":`, 1), `{"ownerId":"bob","tasks":[]}`, string(valid) + strings.Repeat(" ", task.ResumableTaskBatchBytes)} {
		req := httptest.NewRequest("POST", "/api/tasks/resumable/batch", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ipc-secret")
		req.Header.Set(taskAccountHeader, "alice")
		response := httptest.NewRecorder()
		core.Config.Handler.ServeHTTP(response, req)
		if response.Code != 400 || len(server.tasks.List()) != 0 {
			t.Fatalf("坏批次部分成功: %d %s", response.Code, response.Body.String())
		}
	}
	for _, token := range []string{"", "invalid"} {
		response := taskReviewRequest(t, core, token, "POST", "/api/tasks/resumable/batch", task.ResumableTaskBatch{Tasks: []task.ResumableTaskInput{item}})
		if response.Code != 401 && response.Code != 403 {
			t.Fatal("未鉴权", response.Code)
		}
	}
}

func TestTaskRetryBatchOneSafeNotificationAndOwnerBoundaries(t *testing.T) {
	server, core := taskReviewServer(t)
	subscriber := newEventSubscriber()
	server.hub.subscribers[subscriber] = struct{}{}
	item := task.ResumableTaskInput{Kind: task.KindCloudUpload, BatchID: "folder", Resume: retryIntent(t)}
	input := make([]task.ResumableTaskInput, task.ResumableTaskBatchLimit)
	for i := range input {
		input[i] = item
	}
	response := taskReviewRequest(t, core, "alice", "POST", "/api/tasks/resumable/batch", task.ResumableTaskBatch{Tasks: input})
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body.String())
	}
	var values []task.Task
	if err := json.Unmarshal(response.Body.Bytes(), &values); err != nil {
		t.Fatal(err)
	}
	owner, _ := server.taskOwner(context.Background(), "alice")
	if len(values) != len(input) {
		t.Fatal("批次回执不完整")
	}
	process, err := task.InspectProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range values {
		if value.OwnerID != owner || value.Status != task.StatusQueued || value.Resume == nil || value.BatchID != item.BatchID {
			t.Fatal("任务归属或意图丢失")
		}
	}
	if len(subscriber.devices) != 1 || len(subscriber.tasks) != 0 {
		t.Fatal("批次淹没事件槽")
	}
	event := <-subscriber.devices
	if event.Type != "tasks.changed" || event.Data != nil {
		t.Fatalf("通知含私有正文: %+v", event)
	}
	for _, token := range []string{"bob", ""} {
		response = taskReviewRequest(t, core, token, "GET", "/api/tasks", nil)
		if response.Code != 200 || strings.Contains(response.Body.String(), values[0].ID) {
			t.Fatal("批次跨账号可见")
		}
		response = taskReviewRequest(t, core, token, "POST", "/api/tasks/"+values[0].ID+"/retry", map[string]any{"process": process})
		if response.Code != 404 {
			t.Fatal("批次跨账号领取", response.Code)
		}
	}
}

func TestTaskRetryBatchPersistenceFailureSendsNoSuccessNotification(t *testing.T) {
	server, core := taskReviewServer(t)
	subscriber := newEventSubscriber()
	server.hub.subscribers[subscriber] = struct{}{}
	block := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(block, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	server.tasks.EnablePersistence(filepath.Join(block, "history.json"))
	item := task.ResumableTaskInput{Kind: task.KindCloudUpload, Resume: retryIntent(t)}
	response := taskReviewRequest(t, core, "alice", "POST", "/api/tasks/resumable/batch", task.ResumableTaskBatch{Tasks: []task.ResumableTaskInput{item, item}})
	if response.Code < 400 || len(server.tasks.List()) != 0 || len(subscriber.devices) != 0 || len(subscriber.tasks) != 0 {
		t.Fatal("持久化失败仍部分成功")
	}
}
