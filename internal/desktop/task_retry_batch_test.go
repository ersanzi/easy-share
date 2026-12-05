package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"easyshare/internal/task"
)

func TestCreateResumableTasksKeepsScopedIdentityAndIntent(t *testing.T) {
	input := []task.ResumableTaskInput{{Kind: task.KindCloudUpload, BatchID: "folder", Resume: task.ResumeIntent{Schema: 1, Space: "personal", ObjectKey: "source.txt", SourcePath: "private-source"}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tasks/resumable/batch" || r.Method != http.MethodPost || r.Header.Get("X-EasyShare-Account-Token") != "alice" || r.Header.Get("Authorization") != "Bearer ipc" {
			t.Error("批次借用其他身份或协议")
		}
		var got task.ResumableTaskBatch
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || len(got.Tasks) != 1 || got.Tasks[0] != input[0] {
			t.Error("意图丢失", err)
		}
		_ = json.NewEncoder(w).Encode([]task.Task{{ID: "queued", OwnerID: "alice-owner", Status: task.StatusQueued}})
	}))
	defer server.Close()
	base := NewClient(server.URL, "ipc")
	alice := base.WithAccountToken("alice")
	_ = base.WithAccountToken("bob")
	values, err := alice.CreateResumableTasks(context.Background(), input)
	if err != nil || len(values) != 1 || values[0].ID != "queued" || base.accountToken != "" {
		t.Fatal("批次回执或客户端身份损坏", err)
	}
}
