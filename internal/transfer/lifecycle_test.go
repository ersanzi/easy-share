package transfer

import (
	"context"
	"easyshare/internal/task"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestReceiverCompletionReceiptAndLegacy(t *testing.T) {
	for _, receipt := range []bool{false, true} {
		for _, valid := range []bool{false, true} {
			t.Run(fmt.Sprintf("receipt=%v/valid=%v", receipt, valid), func(t *testing.T) {
				s := task.NewStore()
				ready := make(chan task.Task, 1)
				r := NewReceiver(ReceiverOptions{Tasks: s, ReceiveDir: t.TempDir(), OnUpdate: func(v task.Task) {
					if v.Status == task.StatusPending {
						ready <- v
					}
				}})
				a, b := net.Pipe()
				defer b.Close()
				_ = b.SetDeadline(time.Now().Add(3 * time.Second))
				go r.prepare(context.Background(), a)
				kind := KindFile
				if !valid {
					kind = KindFolder
				}
				if err := writeMessage(b, Metadata{TaskID: "remote", FileName: "same", FileSize: 1, Kind: kind, Receipt: receipt}); err != nil {
					t.Fatal(err)
				}
				v := <-ready
				go func() { _ = r.Accept(v.ID) }()
				var reply response
				if err := readMessage(b, &reply); err != nil {
					t.Fatal(err)
				}
				if reply.Receipt != receipt {
					t.Fatal(reply)
				}
				if _, err := b.Write([]byte("x")); err != nil {
					t.Fatal(err)
				}
				if receipt {
					if err := readMessage(b, &reply); err != nil {
						t.Fatal(err)
					}
					if reply.Allowed != valid {
						t.Fatal(reply)
					}
				} else {
					var buf [1]byte
					if _, err := b.Read(buf[:]); err != io.EOF {
						t.Fatalf("legacy received unsolicited bytes: %v", err)
					}
				}
				got, _ := s.Get(v.ID)
				if valid && (got.Status != task.StatusCompleted || got.LocalPath == "") {
					t.Fatal(got)
				}
				if !valid && got.Status != task.StatusFailed {
					t.Fatal(got)
				}
			})
		}
	}
}

func TestSenderReceiptCompatibilityAndTruncation(t *testing.T) {
	for _, scenario := range []string{"old", "new", "failure", "truncate", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(name, []byte("payload"), 0600); err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			serverDone := make(chan struct{})
			go func() {
				defer close(serverDone)
				c, e := ln.Accept()
				if e != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				var m Metadata
				if readMessage(c, &m) != nil {
					return
				}
				if scenario == "cancel" {
					cancel()
					var b [1]byte
					_, _ = c.Read(b[:])
					return
				}
				if scenario == "truncate" {
					_ = os.WriteFile(name, nil, 0600)
				}
				support := scenario != "old"
				if writeMessage(c, response{Allowed: true, Receipt: support}) != nil {
					return
				}
				_, e = io.CopyN(io.Discard, c, m.FileSize)
				if e != nil {
					return
				}
				if support {
					_ = writeMessage(c, response{Allowed: scenario != "failure", Error: "disk full"})
				}
			}()
			s := task.NewStore()
			err = Send(ctx, SendRequest{Address: ln.Addr().String(), FilePath: name, Tasks: s})
			if (err == nil) != (scenario == "old" || scenario == "new") {
				t.Fatalf("%s: %v", scenario, err)
			}
			<-serverDone
			got := s.List()[0]
			if err != nil && got.Status != task.StatusFailed {
				t.Fatal(got)
			}
		})
	}
}

func TestConcurrentCommitPreservesBothFiles(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make(chan string, 2)
	for _, body := range []string{"one", "two"} {
		temp, err := os.CreateTemp(dir, "part")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = temp.WriteString(body)
		_ = temp.Close()
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			dest, e := commitFile(name, dir, "same.txt")
			if e != nil {
				results <- ""
			} else {
				results <- dest
			}
		}(temp.Name())
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for p := range results {
		if p == "" || seen[p] {
			t.Fatal("collision", p)
		}
		seen[p] = true
	}
}

func TestConcurrentDirectoryReservation(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make(chan string, 2)
	for i := 0; i < 2; i++ {
		source, err := os.MkdirTemp(dir, "stage-")
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func(source string) {
			defer wg.Done()
			dest, err := commitFile(source, dir, "same")
			if err != nil {
				results <- ""
			} else {
				results <- dest
			}
		}(source)
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for p := range results {
		if p == "" || seen[p] {
			t.Fatal("collision", p)
		}
		seen[p] = true
	}
}

func TestNoReplacePreservesExternalTarget(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "part")
	target := filepath.Join(dir, "existing")
	if err := os.WriteFile(source, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishNoReplace(source, target); err == nil {
		t.Fatal("overwrote target")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "keep" {
		t.Fatal(err, string(data))
	}
}

// 缩短底层测试连接的期限，证明无进度超时独立于上下文取消生效。
type shortDeadlineConn struct {
	net.Conn
	reads, writes int
}

func (c *shortDeadlineConn) SetReadDeadline(t time.Time) error {
	c.reads++
	return c.Conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
}
func (c *shortDeadlineConn) SetWriteDeadline(t time.Time) error {
	c.writes++
	return c.Conn.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
}
func TestBoundedConnectionStallDeadline(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &shortDeadlineConn{Conn: a}
	bounded := boundedConn{Conn: c}
	var p [1]byte
	if _, err := bounded.Read(p[:]); err == nil {
		t.Fatal("read did not time out")
	}
	if _, err := bounded.Write(p[:]); err == nil {
		t.Fatal("write did not time out")
	}
	if c.reads != 1 || c.writes != 1 {
		t.Fatal(c.reads, c.writes)
	}
}

func TestReceiverConnectionSlotsCoverPendingLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	r := NewReceiver(ReceiverOptions{Tasks: task.NewStore(), Host: "127.0.0.1", OnReady: func() { close(ready) }})
	done := make(chan error, 1)
	go func() { done <- r.Start(ctx) }()
	<-ready
	c, err := net.Dial("tcp", r.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = writeMessage(c, Metadata{TaskID: "id", FileName: "a", FileSize: 1}); err != nil {
		t.Fatal(err)
	}
	limit := time.Now().Add(time.Second)
	for len(r.options.Tasks.List()) == 0 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if len(r.connections) != 1 {
		t.Fatal("pending connection slot released", len(r.connections))
	}
	id := r.options.Tasks.List()[0].ID
	go func() { _ = r.Accept(id) }()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	var reply response
	if err := readMessage(c, &reply); err != nil {
		t.Fatal(err)
	}
	if len(r.connections) != 1 {
		t.Fatal("active receive connection slot released")
	}
	cancel()
	<-done
	for len(r.connections) != 0 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if len(r.connections) != 0 {
		t.Fatal("cancel leaked connection slot")
	}
}

type shortWriter struct{ data []byte }

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	w.data = append(w.data, p...)
	return len(p), nil
}
func TestFramingHandlesShortWrites(t *testing.T) {
	w := &shortWriter{}
	if err := writeMessage(w, response{Allowed: true}); err != nil {
		t.Fatal(err)
	}
	var got response
	if err := readMessage(&byteReader{data: w.data}, &got); err != nil || !got.Allowed {
		t.Fatal(err, got)
	}
}

type byteReader struct{ data []byte }

func (r *byteReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
