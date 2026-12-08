package task

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func TestOrdinaryPersistenceFailurePreservesMemoryAndHistory(t *testing.T) {
	for _, operation := range []string{"create", "update", "delete", "deleteFor", "clear", "clearFor"} {
		t.Run(operation, func(t *testing.T) {
			s := NewStore()
			name := filepath.Join(t.TempDir(), "history.json")
			s.EnablePersistence(name)
			v, err := s.Create(Task{Kind: KindLANSend, Status: StatusFailed, TotalBytes: 10})
			if err != nil {
				t.Fatal(err)
			}
			before := rawTaskSnapshot(s)
			disk, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			blocked := filepath.Join(t.TempDir(), "directory")
			if err = os.Mkdir(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			s.persistPath = blocked
			switch operation {
			case "create":
				_, err = s.Create(Task{Status: StatusQueued})
			case "update":
				_, err = s.Update(v.ID, func(v *Task) error { v.Status = StatusQueued; return nil })
			case "delete":
				err = s.Delete(v.ID)
			case "deleteFor":
				err = s.DeleteFor(v.ID, "")
			case "clear":
				err = s.ClearHistory()
			case "clearFor":
				err = s.ClearHistoryFor("")
			}
			if err == nil {
				t.Fatal("write failure reported success")
			}
			if !reflect.DeepEqual(before, rawTaskSnapshot(s)) {
				t.Fatal("memory changed after failed persistence")
			}
			after, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(disk, after) {
				t.Fatal("old history changed", err)
			}
		})
	}
}

func rawTaskSnapshot(s *Store) map[string]Task {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	copy := make(map[string]Task, len(s.tasks))
	for id, v := range s.tasks {
		copy[id] = cloneTask(v)
	}
	return copy
}

func TestOrdinaryConcurrentPersistenceKeepsLatestState(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	v, err := s.Create(Task{Kind: KindLANSend, Status: StatusRunning, TotalBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	fail := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Update(v.ID, func(v *Task) error { v.TransferredBytes++; return nil })
			if err != nil {
				fail <- err
			}
		}()
	}
	wg.Wait()
	close(fail)
	for err := range fail {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var saved []Task
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(v.ID)
	if got.TransferredBytes != 20 || len(saved) != 1 || saved[0].TransferredBytes != 20 {
		t.Fatal(got, saved)
	}
}

func TestDownloadHiddenMutationRollsBackOnPersistenceFailure(t *testing.T) {
	s := NewStore()
	v, err := s.Create(Task{Kind: KindCloudDownload, OwnerID: "owner", LocalPath: "download", Status: StatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	s.EnablePersistence(t.TempDir())
	if err = s.DeleteFor(v.ID, "owner"); err == nil {
		t.Fatal("failed hidden write succeeded")
	}
	got, _ := s.Get(v.ID)
	if got.Hidden || len(s.ListFor("owner")) != 1 {
		t.Fatal("failed hidden write changed visibility")
	}
}
