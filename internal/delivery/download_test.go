package delivery

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ticketServer(t *testing.T, content []byte) (Ticket, *httptest.Server) {
	t.Helper()
	hash := md5.Sum(content)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("存储下载泄露了账号令牌")
		}
		w.Write(content)
	}))
	t.Cleanup(server.Close)
	return Ticket{URL: server.URL, FileName: "设计方案.pdf", FileSize: int64(len(content)), ContentMD5: hex.EncodeToString(hash[:])}, server
}
func TestDownloadPublishesVerifiedContentWithoutOverwriting(t *testing.T) {
	directory := t.TempDir()
	original := filepath.Join(directory, "设计方案.pdf")
	os.WriteFile(original, []byte("保留的旧文件"), 0o600)
	ticket, _ := ticketServer(t, []byte("新的设计方案"))
	paths := make(chan string, 2)
	var group sync.WaitGroup
	for index := 0; index < 2; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			path, err := downloadFile(context.Background(), ticket, directory, func() bool { return true }, nil)
			if err != nil {
				t.Error(err)
				return
			}
			paths <- path
		}()
	}
	group.Wait()
	close(paths)
	seen := map[string]bool{}
	for path := range paths {
		if path == original || seen[path] {
			t.Fatalf("同名接收覆盖旧文件或覆盖并发下载 %s", path)
		}
		seen[path] = true
		body, _ := os.ReadFile(path)
		if string(body) != "新的设计方案" {
			t.Fatal("正文不一致")
		}
	}
	if len(seen) != 2 {
		t.Fatal("并发接收没有分别保存")
	}
	body, _ := os.ReadFile(original)
	if string(body) != "保留的旧文件" {
		t.Fatal("已有文件被覆盖")
	}
}
func TestDownloadRejectsWrongHashAndCleansPartial(t *testing.T) {
	ticket, _ := ticketServer(t, []byte("收到的内容"))
	ticket.ContentMD5 = "00000000000000000000000000000000"
	directory := t.TempDir()
	if _, err := downloadFile(context.Background(), ticket, directory, func() bool { return true }, nil); err == nil {
		t.Fatal("摘要不一致仍报告下载完成")
	}
	files, _ := os.ReadDir(directory)
	if len(files) != 0 {
		t.Fatal("校验失败留下了正文或半截文件")
	}
}
func TestEmptyFileAndUnsafeName(t *testing.T) {
	ticket, _ := ticketServer(t, nil)
	path, err := downloadFile(context.Background(), ticket, t.TempDir(), func() bool { return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Size() != 0 {
		t.Fatal("空文件不正确")
	}
	for _, name := range []string{"../private.txt", `..\private.txt`, ".", ""} {
		ticket.FileName = name
		if _, err := downloadFile(context.Background(), ticket, t.TempDir(), func() bool { return true }, nil); err == nil {
			t.Fatal("危险文件名被接受", name)
		}
	}
}
func TestAccountSwitchStopsPublication(t *testing.T) {
	ticket, _ := ticketServer(t, []byte("只属于旧账号的文件"))
	directory := t.TempDir()
	active := true
	_, err := downloadFile(context.Background(), ticket, directory, func() bool { return active }, func(int64, int64) { active = false })
	if err == nil {
		t.Fatal("账号切换后仍发布完成文件")
	}
	files, _ := os.ReadDir(directory)
	if len(files) != 0 {
		t.Fatal("账号切换留下了文件")
	}
}

func TestIdleDownloadCancelsBlockedBodyAndCleansPartial(t *testing.T) {
	ticket, _ := ticketServer(t, []byte("abcd"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ticket.URL = server.URL
	directory := t.TempDir()
	started := time.Now()
	_, err := downloadFileWithIdleTimeout(context.Background(), ticket, directory, func() bool { return true }, nil, 40*time.Millisecond)
	if !transientDownload(err) || time.Since(started) > 2*time.Second {
		t.Fatalf("无正文连接未及时取消：%v", err)
	}
	files, _ := os.ReadDir(directory)
	if len(files) != 0 {
		t.Fatal("网络中断留下了半截文件")
	}
}

func TestAccountSwitchCancelsBlockedBodyBeforeIdleTimeout(t *testing.T) {
	ticket, _ := ticketServer(t, []byte("abcd"))
	var active atomic.Bool
	active.Store(true)
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	ticket.URL = server.URL
	done := make(chan error, 1)
	go func() {
		_, err := downloadFileWithIdleTimeout(context.Background(), ticket, t.TempDir(), active.Load, nil, time.Minute)
		done <- err
	}()
	<-entered
	active.Store(false)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("切换账号仍继续下载")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("切换账号没有取消阻塞的下载")
	}
}
