package transfer

import (
	"context"
	"easyshare/internal/task"
	"os"
	"path/filepath"
	"testing"
)

func TestSendPersistenceFailureDoesNotEmitOrDial(t *testing.T) {
	name := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	s := task.NewStore()
	s.EnablePersistence(t.TempDir())
	emitted := 0
	err := Send(context.Background(), SendRequest{Address: "invalid-address", FilePath: name, Tasks: s, OnUpdate: func(task.Task) { emitted++ }})
	if err == nil || emitted != 0 || len(s.List()) != 0 {
		t.Fatal("failed creation started transmission", err, emitted, s.List())
	}
}
