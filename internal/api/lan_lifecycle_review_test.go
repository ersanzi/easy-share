package api

import (
	"easyshare/internal/task"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestPublicLANPatchCannotReleaseActiveExecution(t *testing.T) {
	for _, status := range []string{"cancelled", "paused", "failed", "completed"} {
		t.Run(status, func(t *testing.T) {
			s, core := taskReviewServer(t)
			v, err := s.tasks.CreateLANExecution(task.Task{Kind: task.KindLANReceive, Status: task.StatusRunning, TotalBytes: 0})
			if err != nil {
				t.Fatal(err)
			}
			response := taskReviewRequest(t, core, "", "PATCH", "/api/tasks/"+v.ID, map[string]any{"status": status})
			if response.Code < 400 {
				t.Fatalf("public mutation freed live execution: %d", response.Code)
			}
			response = taskReviewRequest(t, core, "", "DELETE", "/api/tasks/"+v.ID, nil)
			if response.Code == http.StatusOK {
				t.Fatal("deleted live task")
			}
		})
	}
}

func TestHistoryMutationPersistenceFailureReportsFailure(t *testing.T) {
	for _, method := range []string{"DELETE", "POST"} {
		t.Run(method, func(t *testing.T) {
			s, core := taskReviewServer(t)
			v, err := s.tasks.Create(task.Task{Kind: task.KindLANSend, Status: task.StatusCompleted})
			if err != nil {
				t.Fatal(err)
			}
			blocked := filepath.Join(t.TempDir(), "directory")
			if err = os.Mkdir(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			s.tasks.EnablePersistence(blocked)
			path := "/api/tasks/" + v.ID
			if method == "POST" {
				path = "/api/tasks/clear"
			}
			response := taskReviewRequest(t, core, "", method, path, nil)
			if response.Code != http.StatusInternalServerError {
				t.Fatal(response.Code, response.Body.String())
			}
			if _, exists := s.tasks.Get(v.ID); !exists {
				t.Fatal("failed deletion removed history")
			}
		})
	}
}

func TestStoppedLANSnapshotAndClearAfterStorageRecovery(t *testing.T) {
	s, core := taskReviewServer(t)
	name := filepath.Join(t.TempDir(), "history.json")
	s.tasks.EnablePersistence(name)
	v, err := s.tasks.CreateLANExecution(task.Task{Kind: task.KindLANReceive, Status: task.StatusPending, Speed: 10})
	if err != nil {
		t.Fatal(err)
	}
	s.tasks.EnablePersistence(t.TempDir())
	if _, err = s.tasks.Update(v.ID, func(v *task.Task) error { v.Status = task.StatusAccepted; return nil }); err == nil {
		t.Fatal("blocked update succeeded")
	}
	s.tasks.EndLANExecution(v.ID)
	response := taskReviewRequest(t, core, "", "GET", "/api/tasks", nil)
	if response.Code != http.StatusInternalServerError || s.tasks.PersistenceError() == nil {
		t.Fatal("恢复失败被伪装成正常历史", response.Code, response.Body.String())
	}
	stopped, found := s.tasks.Get(v.ID)
	if !found || stopped.Status != task.StatusInterrupted || stopped.Speed != 0 || stopped.Error == "" {
		t.Fatal("停止后的内存任务丢失", stopped)
	}
	response = taskReviewRequest(t, core, "", "POST", "/api/tasks/clear", nil)
	if response.Code != http.StatusInternalServerError {
		t.Fatal(response.Code)
	}
	s.tasks.EnablePersistence(name)
	response = taskReviewRequest(t, core, "", "POST", "/api/tasks/clear", nil)
	if response.Code != http.StatusOK || len(s.tasks.List()) != 0 {
		t.Fatal(response.Code, s.tasks.List())
	}
}
