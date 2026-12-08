package task

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLANCompletionAndBusyDeletion(t *testing.T) {
	s := NewStore()
	v, err := s.CreateLANExecution(Task{Kind: KindLANReceive, Status: StatusRunning, TotalBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteFor(v.ID, ""); err != ErrTaskBusy {
		t.Fatalf("active delete: %v", err)
	}
	if _, err = s.CompleteLANReceive(v.ID, "received.txt"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(v.ID)
	if got.Status != StatusCompleted || got.LocalPath != "received.txt" || got.TransferredBytes != 1 {
		t.Fatal(got)
	}
}

func TestLANExecutionFactOutlivesStatusAndClearsWithoutDisk(t *testing.T) {
	s := NewStore()
	v, err := s.CreateLANExecution(Task{Kind: KindLANSend, Status: StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Update(v.ID, func(v *Task) error { v.Status = StatusFailed; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteFor(v.ID, ""); err != ErrTaskBusy {
		t.Fatal("status released actual execution", err)
	}
	if err = s.ClearHistoryFor(""); err != nil {
		t.Fatal(err)
	}
	if _, exists := s.Get(v.ID); !exists {
		t.Fatal("clear removed executing terminal task")
	}
	s.EnablePersistence(t.TempDir())
	s.EndLANExecution(v.ID)
	if s.lanExecutingLocked(v.ID) {
		t.Fatal("disk failure prevented release")
	}
	s.EnablePersistence("")
	if err = s.DeleteFor(v.ID, ""); err != nil {
		t.Fatal(err)
	}
	if len(s.lanExecutions) != 0 {
		t.Fatal("occupancy leaked")
	}
}

func TestOrdinaryLANHistoryDoesNotInventExecution(t *testing.T) {
	s := NewStore()
	v, err := s.Create(Task{Kind: KindLANReceive, Status: StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteFor(v.ID, ""); err != nil {
		t.Fatal("history status invented execution", err)
	}
}

func TestReloadedLANHasNoActualExecution(t *testing.T) {
	name := filepath.Join(t.TempDir(), "history.json")
	s := NewStore()
	s.EnablePersistence(name)
	v, err := s.CreateLANExecution(Task{Kind: KindLANReceive, Status: StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	reloaded := NewStore()
	reloaded.EnablePersistence(name)
	if err = reloaded.DeleteFor(v.ID, ""); err != nil {
		t.Fatal("restored history invented active connection", err)
	}
}

func TestStoppedLANProjectionPreservesRawPersistenceAndCanClear(t *testing.T) {
	for _, status := range []Status{StatusPending, StatusAccepted, StatusRunning} {
		t.Run(string(status), func(t *testing.T) {
			s := NewStore()
			name := filepath.Join(t.TempDir(), "history.json")
			s.EnablePersistence(name)
			v, err := s.CreateLANExecution(Task{Kind: KindLANReceive, Status: status, TotalBytes: 10, Speed: 20})
			if err != nil {
				t.Fatal(err)
			}
			rawBefore := rawTaskSnapshot(s)
			diskBefore, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			s.EnablePersistence(t.TempDir())
			if _, err = s.Update(v.ID, func(v *Task) error { v.Status = StatusFailed; return nil }); err == nil {
				t.Fatal("blocked persistence succeeded")
			}
			s.EndLANExecution(v.ID)
			if !reflect.DeepEqual(rawBefore, rawTaskSnapshot(s)) {
				t.Fatal("projection rewrote raw state")
			}
			diskAfter, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(diskBefore, diskAfter) {
				t.Fatal("projection rewrote history", err)
			}
			got, _ := s.Get(v.ID)
			if got.Status != StatusInterrupted || got.Speed != 0 || got.Error == "" {
				t.Fatal(got)
			}
			if s.List()[0].Status != got.Status || s.ListFor("")[0].Status != got.Status {
				t.Fatal("public views differ")
			}
			if err = s.ClearHistoryFor(""); err == nil {
				t.Fatal("blocked clear succeeded")
			}
			if !reflect.DeepEqual(rawBefore, rawTaskSnapshot(s)) {
				t.Fatal("failed clear changed raw state")
			}
			s.EnablePersistence(name)
			if status == StatusPending {
				err = s.ClearHistory()
			} else {
				err = s.ClearHistoryFor("")
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(s.List()) != 0 || len(s.lanExecutions) != 0 {
				t.Fatal("stopped task did not clear")
			}
		})
	}
}

func TestStoppedLANClearingDoesNotExposeOrClearUnknownCloud(t *testing.T) {
	s := NewStore()
	cloud, err := s.Create(Task{Kind: KindCloudUpload, Status: StatusFailed})
	if err != nil {
		t.Fatal(err)
	}
	lan, err := s.CreateLANExecution(Task{Kind: KindLANSend, Status: StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	s.EndLANExecution(lan.ID)
	if err = s.ClearHistoryFor(""); err != nil {
		t.Fatal(err)
	}
	if _, exists := s.tasks[cloud.ID]; !exists {
		t.Fatal("cloud ownership loosened")
	}
	if len(s.ListFor("")) != 0 {
		t.Fatal("unknown cloud visible")
	}
}
