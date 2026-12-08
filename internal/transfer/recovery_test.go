package transfer

import (
	"context"
	"easyshare/internal/task"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPendingPersistenceFailureCanDeleteAfterStorageRecovery(t *testing.T) {
	s := task.NewStore()
	history := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(history)
	ready := make(chan task.Task, 1)
	r := NewReceiver(ReceiverOptions{Tasks: s, ReceiveDir: t.TempDir(), OnUpdate: func(v task.Task) {
		if v.Status == task.StatusPending {
			ready <- v
		}
	}})
	a, b := net.Pipe()
	defer b.Close()
	_ = b.SetDeadline(time.Now().Add(time.Second))
	go r.prepare(context.Background(), a)
	if err := writeMessage(b, Metadata{TaskID: "remote", FileName: "file", FileSize: 1}); err != nil {
		t.Fatal(err)
	}
	v := <-ready
	if err := s.DeleteFor(v.ID, ""); err != task.ErrTaskBusy {
		t.Fatal("live pending not busy", err)
	}
	s.EnablePersistence(t.TempDir())
	if err := r.Accept(v.ID); err == nil {
		t.Fatal("blocked persistence accepted")
	}
	stopped, _ := s.Get(v.ID)
	if stopped.Status != task.StatusInterrupted || stopped.Speed != 0 || stopped.ErrorCode != "TASK_INTERRUPTED" || stopped.Error == "" {
		t.Fatal("ended pending not visible", stopped)
	}
	if s.List()[0].Status != task.StatusInterrupted {
		t.Fatal("list disagrees with get")
	}
	s.EnablePersistence(history)
	if err := s.DeleteFor(v.ID, ""); err != nil {
		t.Fatal("ended pending requires restart", err)
	}
}

func TestRunningPersistenceFailureCanDeleteAfterStorageRecovery(t *testing.T) {
	s := task.NewStore()
	history := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(history)
	name := filepath.Join(t.TempDir(), "source")
	_ = os.WriteFile(name, []byte("payload"), 0600)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		var m Metadata
		if readMessage(c, &m) != nil {
			return
		}
		_ = writeMessage(c, response{Allowed: true})
	}()
	var id string
	err = Send(context.Background(), SendRequest{Address: ln.Addr().String(), FilePath: name, Tasks: s, OnUpdate: func(v task.Task) {
		id = v.ID
		if v.Status == task.StatusRunning {
			s.EnablePersistence(t.TempDir())
		}
	}})
	if err == nil {
		t.Fatal("blocked running persistence succeeded")
	}
	stopped, _ := s.Get(id)
	if stopped.Status != task.StatusInterrupted || stopped.Speed != 0 || stopped.Error == "" {
		t.Fatal("ended running not visible", stopped)
	}
	s.EnablePersistence(history)
	if err = s.DeleteFor(id, ""); err != nil {
		t.Fatal("ended running requires restart", err)
	}
}
