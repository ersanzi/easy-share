package transfer

import (
	"context"
	"easyshare/internal/task"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSenderProcessingFramesAreNotFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	name := filepath.Join(t.TempDir(), "source")
	_ = os.WriteFile(name, []byte("x"), 0600)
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
		_ = writeMessage(c, map[string]any{"allowed": true, "receipt": true, "receiptProgress": true})
		_, _ = io.CopyN(io.Discard, c, 1)
		_ = writeMessage(c, map[string]any{"processing": true})
		_ = writeMessage(c, response{Allowed: true})
	}()
	if err = Send(context.Background(), SendRequest{Address: ln.Addr().String(), FilePath: name, Tasks: task.NewStore()}); err != nil {
		t.Fatal(err)
	}
}

func TestSlowCommitHeartbeatsAndCancellation(t *testing.T) {
	for _, cancelCommit := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelCommit), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := task.NewStore()
			ready := make(chan struct{})
			dir := t.TempDir()
			var receiver *Receiver
			receiver = NewReceiver(ReceiverOptions{Tasks: store, Host: "127.0.0.1", ReceiveDir: dir, receiptInterval: 10 * time.Millisecond, OnReady: func() { close(ready) }, OnUpdate: func(v task.Task) {
				if v.Status == task.StatusPending {
					go func() { _ = receiver.Accept(v.ID) }()
				}
			}, beforeCommit: func(c context.Context) error {
				if cancelCommit {
					cancel()
					return c.Err()
				}
				select {
				case <-time.After(200 * time.Millisecond):
					return nil
				case <-c.Done():
					return c.Err()
				}
			}})
			done := make(chan error, 1)
			go func() { done <- receiver.Start(ctx) }()
			<-ready
			source := filepath.Join(t.TempDir(), "folder")
			_ = os.Mkdir(source, 0755)
			_ = os.WriteFile(filepath.Join(source, "a"), []byte("payload"), 0600)
			senderStore := task.NewStore()
			err := Send(context.Background(), SendRequest{Address: receiver.listener.Addr().String(), FilePath: source, Tasks: senderStore, idleTimeout: 50 * time.Millisecond})
			if (err == nil) == cancelCommit {
				t.Fatalf("cancel=%v: %v", cancelCommit, err)
			}
			if !cancelCommit {
				v := store.List()[0]
				if v.Status != task.StatusCompleted {
					t.Fatal(v)
				}
				if senderStore.List()[0].Status != task.StatusCompleted {
					t.Fatal(senderStore.List())
				}
			}
			if cancelCommit {
				if _, e := os.Stat(filepath.Join(dir, "folder")); !os.IsNotExist(e) {
					t.Fatal("cancelled commit published directory", e)
				}
			}
			cancel()
			<-done
		})
	}
}

func TestCancelledArchiveLoopsAndPublication(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "source"), []byte("data"), 0600)
	archive, _, err := zipFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(archive)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = zipFolderContext(ctx, dir); err == nil {
		t.Fatal("cancelled zip continued")
	}
	if err = unzipToContext(ctx, archive, t.TempDir()); err == nil {
		t.Fatal("cancelled unzip continued")
	}
	if _, err = commitFileContext(ctx, filepath.Join(dir, "source"), dir, "published"); err == nil {
		t.Fatal("cancelled publication continued")
	}
}
