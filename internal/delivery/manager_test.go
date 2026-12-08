package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func waitDelivery(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("成员收发未在期限内达到预期状态")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLocalRecordKeepsAccountAndServerOwnership(t *testing.T) {
	var current atomic.Value
	owner := Session{BaseURL: "http://127.0.0.1:1", UserID: "42", Token: "ticket"}
	current.Store(owner)
	directory := t.TempDir()
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory}, Current: func() Session { return current.Load().(Session) }})
	defer manager.Close()
	_, store, err := manager.current()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "received.txt")
	if err = store.update(func(state *localState) {
		state.Records["owned"] = Record{DeliveryID: "owned", SenderID: "7", RecipientID: owner.UserID, LocalState: "downloaded", LocalPath: path}
		state.Records["foreign"] = Record{DeliveryID: "foreign", SenderID: "7", RecipientID: "8", LocalPath: path}
	}); err != nil {
		t.Fatal(err)
	}
	if row, err := manager.LocalRecord("owned"); err != nil || row.LocalPath != path {
		t.Fatal("自己的下载文件无法从本机记录定位", err)
	}
	for _, id := range []string{"foreign", "missing", path} {
		if row, err := manager.LocalRecord(id); err == nil || row.LocalPath != "" {
			t.Fatal("未知或其它成员的记录泄露了本机路径")
		}
	}
	for _, other := range []Session{
		{BaseURL: owner.BaseURL, UserID: "43", Token: "other"},
		{BaseURL: "http://127.0.0.1:2", UserID: owner.UserID, Token: owner.Token},
	} {
		current.Store(other)
		if row, err := manager.LocalRecord("owned"); err == nil || row.LocalPath != "" {
			t.Fatal("切换账号或控制面后仍能打开旧文件")
		}
	}
}

func TestFirstReceiptWaitsForChoiceThenDownloadsAndPersists(t *testing.T) {
	content := []byte("正式交付文件")
	ticket, _ := ticketServer(t, content)
	directory := t.TempDir()
	var lock sync.Mutex
	row := Record{DeliveryID: "a6b550b4-8bc5-4f4f-846d-000000000001", SenderID: "1", RecipientID: "2", SenderName: "小李", FileName: ticket.FileName, FileSize: ticket.FileSize, ContentMD5: ticket.ContentMD5, State: "pending", CanDownload: true}
	var requests atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		var result any
		if r.Header.Get("Authorization") != "Bearer private-token" {
			t.Error("认证未透传")
		}
		switch r.URL.Path {
		case "/easyshare/delivery/pending", "/easyshare/delivery/states":
			if row.State == "pending" {
				result = []Record{row}
			} else {
				result = []Record{}
			}
		case "/easyshare/delivery/preferences":
			var value struct {
				Mode string `json:"mode"`
			}
			json.NewDecoder(r.Body).Decode(&value)
			row.ReceiveMode = value.Mode
		case "/easyshare/delivery/" + row.DeliveryID + "/download":
			requests.Add(1)
			result = ticket
		case "/easyshare/delivery/" + row.DeliveryID + "/action":
			row.State = "downloaded"
			result = row
		case "/easyshare/delivery/" + row.DeliveryID + "/seen":
			row.NotifiedAt = time.Now().UTC().Format(time.RFC3339)
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": result})
	}))
	defer control.Close()
	notifications := make(chan Record, 8)
	session := Session{BaseURL: control.URL, Token: "private-token", UserID: "2"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "ask", Shortcut: "Ctrl"}, Current: func() Session { return session }, Notify: func(row Record, _ Settings, _ bool) { notifications <- row }})
	defer manager.Close()
	if _, err := manager.Inbox(); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("首次接收未询问就自动下载")
	}
	if len(notifications) != 1 {
		t.Fatal("首次文件没有提醒")
	}
	if _, err := manager.Inbox(); err != nil {
		t.Fatal(err)
	}
	if len(notifications) != 1 {
		t.Fatal("重复轮询再次提醒同一文件")
	}
	if err := manager.SetPreference("1", "auto"); err != nil {
		t.Fatal(err)
	}
	waitDelivery(t, func() bool {
		_, store, _ := manager.current()
		return store.snapshot().Records[row.DeliveryID].LocalState == "downloaded"
	})
	_, store, _ := manager.current()
	saved := store.snapshot().Records[row.DeliveryID]
	bytes, _ := os.ReadFile(saved.LocalPath)
	if string(bytes) != string(content) || requests.Load() != 1 {
		t.Fatal("自动接收正文或下载次数不正确")
	}
	if _, err := manager.Download(row.DeliveryID); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatal("重试完成结果重复下载")
	}
}

func TestAmbiguousSendRetriesSameRequestWithoutReupload(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "说明.txt")
	os.WriteFile(file, []byte("正文"), 0o600)
	var calls atomic.Int32
	ids := make(chan string, 3)
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/easyshare/delivery" {
			var body struct {
				Request   string `json:"requestId"`
				Recipient string `json:"recipientId"`
				File      string `json:"fileId"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			ids <- body.Request
			if body.Recipient != "2" || body.File != "2110952103974817794" {
				t.Error("投递身份丢失或整数精度错误")
			}
			if calls.Add(1) == 1 {
				connection, _, _ := w.(http.Hijacker).Hijack()
				connection.Close()
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": Record{DeliveryID: "a6b550b4-8bc5-4f4f-846d-000000000002", SenderID: "1", RecipientID: "2", State: "pending"}})
			return
		}
		io.WriteString(w, `{"code":200,"data":[]}`)
	}))
	defer control.Close()
	var uploads atomic.Int32
	session := Session{BaseURL: control.URL, Token: "token", UserID: "1"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "ask"}, Current: func() Session { return session }, Upload: func(context.Context, Session, Outgoing, func(int64, int64)) (Source, error) {
		uploads.Add(1)
		return Source{FileID: "2110952103974817794", Version: 3}, nil
	}})
	defer manager.Close()
	if _, err := manager.Enqueue(Member{UserID: "2", NickName: "小陈"}, []string{file}); err != nil {
		t.Fatal(err)
	}
	waitDelivery(t, func() bool {
		_, store, _ := manager.current()
		for _, job := range store.snapshot().Outgoing {
			if job.State == "waiting_network" {
				return true
			}
		}
		return false
	})
	first := <-ids
	if err := manager.Retry(first); err != nil {
		t.Fatal(err)
	}
	waitDelivery(t, func() bool { _, store, _ := manager.current(); return store.snapshot().Outgoing[first].State == "sent" })
	second := <-ids
	if first != second || uploads.Load() != 1 {
		t.Fatal("网络重试改变请求身份或重新上传")
	}
}

func TestRequestedDownloadRetriesConnectionFailureWithoutUserClick(t *testing.T) {
	content := []byte("网络恢复后的完整正文")
	ticket, _ := ticketServer(t, content)
	var bodyRequests atomic.Int32
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bodyRequests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write(content)
	}))
	defer storage.Close()
	ticket.URL = storage.URL
	const id = "a6b550b4-8bc5-4f4f-846d-000000000003"
	row := Record{DeliveryID: id, SenderID: "1", RecipientID: "2", FileName: ticket.FileName, FileSize: ticket.FileSize, State: "pending", CanDownload: true, ReceiveMode: "manual"}
	var completed atomic.Bool
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []Record{}
		switch r.URL.Path {
		case "/easyshare/delivery/" + id + "/download":
			result = ticket
		case "/easyshare/delivery/" + id + "/action":
			copy := row
			copy.State = "downloaded"
			result = copy
			completed.Store(true)
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": result})
	}))
	defer control.Close()
	directory := t.TempDir()
	session := Session{BaseURL: control.URL, Token: "token", UserID: "2"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "ask"}, Current: func() Session { return session }})
	defer manager.Close()
	_, store, _ := manager.current()
	store.update(func(state *localState) { state.Records[id] = row })
	failed, err := manager.Download(id)
	if err == nil || failed.LocalState != "waiting_network" || bodyRequests.Load() != 1 {
		t.Fatalf("连接失败未等待自动恢复：%+v / %v", failed, err)
	}
	store.update(func(state *localState) {
		retry := state.Downloads[id]
		retry.RetryAt = time.Now().Add(-time.Second)
		state.Downloads[id] = retry
	})
	manager.Wake()
	waitDelivery(t, func() bool { return store.snapshot().Records[id].LocalState == "downloaded" })
	if !completed.Load() || bodyRequests.Load() != 2 {
		t.Fatal("恢复后未同步完成或重复下载")
	}
	body, _ := os.ReadFile(store.snapshot().Records[id].LocalPath)
	if string(body) != string(content) {
		t.Fatal("重试保存的正文不完整")
	}
}

func TestRevocationDuringDownloadRemainsTerminal(t *testing.T) {
	ticket, _ := ticketServer(t, []byte("正文"))
	entered := make(chan struct{})
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "6")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(entered)
		<-r.Context().Done()
	}))
	defer storage.Close()
	ticket.URL = storage.URL
	const id = "a6b550b4-8bc5-4f4f-846d-000000000004"
	row := Record{DeliveryID: id, SenderID: "1", RecipientID: "2", FileName: ticket.FileName, FileSize: ticket.FileSize, State: "pending", CanDownload: true, ReceiveMode: "manual"}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []Record{}
		if r.URL.Path == "/easyshare/delivery/"+id+"/download" {
			result = ticket
		}
		if r.URL.Path == "/easyshare/delivery/"+id+"/action" {
			copy := row
			copy.State = "revoked"
			copy.CanDownload = false
			result = copy
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": result})
	}))
	defer control.Close()
	directory := t.TempDir()
	session := Session{BaseURL: control.URL, Token: "token", UserID: "2"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "ask"}, Current: func() Session { return session }})
	defer manager.Close()
	_, store, _ := manager.current()
	store.update(func(state *localState) { state.Records[id] = row })
	done := make(chan error, 1)
	go func() { _, err := manager.Download(id); done <- err }()
	<-entered
	if _, err := manager.Action(id, "reject"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("撤回仍完成下载")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("撤回未取消下载")
	}
	saved := store.snapshot().Records[id]
	if saved.State != "revoked" || saved.CanDownload || saved.LocalPath != "" {
		t.Fatalf("旧下载覆盖了撤回状态：%+v", saved)
	}
	stale := mergeRemote(row, saved)
	if stale.State != "revoked" || stale.CanDownload {
		t.Fatal("旧的 pending 响应倒退了终态")
	}
}

func TestDefaultReceiveModeDoesNotOverrideExplicitBlock(t *testing.T) {
	var downloadRequests atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []Record{}
		if r.URL.Path == "/easyshare/delivery/preferences" {
			var value struct {
				OnlyIfUnset bool `json:"onlyIfUnset"`
			}
			json.NewDecoder(r.Body).Decode(&value)
			if !value.OnlyIfUnset {
				t.Error("全局默认覆盖了显式偏好")
			}
			result = "blocked"
		}
		if strings.HasSuffix(r.URL.Path, "/download") {
			downloadRequests.Add(1)
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": result})
	}))
	defer control.Close()
	directory := t.TempDir()
	session := Session{BaseURL: control.URL, Token: "token", UserID: "2"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "auto"}, Current: func() Session { return session }})
	defer manager.Close()
	_, store, _ := manager.current()
	store.update(func(state *localState) {
		state.Records["blocked"] = Record{DeliveryID: "blocked", SenderID: "1", RecipientID: "2", State: "pending", CanDownload: true}
	})
	manager.Wake()
	waitDelivery(t, func() bool { return store.snapshot().Records["blocked"].ReceiveMode == "blocked" })
	if downloadRequests.Load() != 0 || store.snapshot().Records["blocked"].CanDownload {
		t.Fatal("暂停接收仍启动了下载")
	}
}

func TestUploadConnectionFailureRetriesTheSamePersistentJob(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "断线发送.txt")
	os.WriteFile(file, []byte("完整内容"), 0o600)
	var uploads atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []Record{}
		if r.Method == http.MethodPost && r.URL.Path == "/easyshare/delivery" {
			result = Record{DeliveryID: "uploaded", State: "pending", SenderID: "1", RecipientID: "2"}
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": result})
	}))
	defer control.Close()
	session := Session{BaseURL: control.URL, Token: "token", UserID: "1"}
	manager := NewManager(context.Background(), Options{Directory: directory, Defaults: Settings{SaveDir: directory, ReceiveMode: "ask"}, Current: func() Session { return session }, Upload: func(context.Context, Session, Outgoing, func(int64, int64)) (Source, error) {
		if uploads.Add(1) == 1 {
			return Source{}, fmt.Errorf("上传连接中断：%w", &url.Error{Op: "Put", URL: "https://storage.test", Err: syscall.ECONNRESET})
		}
		return Source{FileID: "2110952103974817794", Version: 1}, nil
	}})
	defer manager.Close()
	if _, err := manager.Enqueue(Member{UserID: "2"}, []string{file}); err != nil {
		t.Fatal(err)
	}
	_, store, _ := manager.current()
	var request string
	waitDelivery(t, func() bool {
		for id, job := range store.snapshot().Outgoing {
			if job.State == "waiting_network" {
				request = id
				return true
			}
		}
		return false
	})
	store.update(func(state *localState) {
		job := state.Outgoing[request]
		job.RetryAt = time.Now().Add(-time.Second)
		state.Outgoing[request] = job
	})
	manager.Wake()
	waitDelivery(t, func() bool { return store.snapshot().Outgoing[request].State == "sent" })
	if uploads.Load() != 2 || len(store.snapshot().Outgoing) != 1 {
		t.Fatal("断线上传没有恢复同一持久任务")
	}
}

func TestOfflineHistoryKeepsCachedPagesAndOutgoingQueue(t *testing.T) {
	var denied atomic.Bool
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if denied.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"code":401,"msg":"登录已失效"}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer control.Close()
	directory := t.TempDir()
	session := Session{BaseURL: control.URL, UserID: "1", Token: "fixture"}
	m := NewManager(context.Background(), Options{Directory: directory, Current: func() Session { return session }})
	defer m.Close()
	_, store, _ := m.current()
	if err := store.update(func(state *localState) {
		for i := 0; i < 45; i++ {
			id := fmt.Sprintf("a6b550b4-8bc5-4f4f-846d-%012d", i)
			state.Records[id] = Record{DeliveryID: id, SenderID: "1", RecipientID: "2", SenderName: "我", RecipientName: "小李", FileName: "交付稿.txt", State: "pending", CreatedAt: time.Date(2026, 12, 7, 12, 0, i, 0, time.UTC).Format(time.RFC3339), CanDownload: true}
		}
		state.Records["other-account"] = Record{DeliveryID: "other-account", SenderID: "3", RecipientID: "4", FileName: "其它账号.txt"}
		state.Outgoing["waiting"] = Outgoing{RequestID: "waiting", RecipientID: "2", FileName: "尚未发送.txt", State: "failed"}
	}); err != nil {
		t.Fatal(err)
	}
	page, err := m.History("sent", "", "小李")
	if err != nil || len(page.Items) != 40 || page.NextCursor == "" || len(page.Outgoing) != 1 || page.OfflineMessage == "" {
		t.Fatalf("离线历史或队列丢失：%+v / %v", page, err)
	}
	seen := map[string]bool{}
	for _, row := range page.Items {
		seen[row.DeliveryID] = true
		if row.CanDownload {
			t.Fatal("离线缓存提前授予下载资格")
		}
	}
	more, err := m.History("sent", page.NextCursor, "小李")
	if err != nil || len(more.Items) != 5 || more.NextCursor != "" {
		t.Fatalf("离线翻页错误：%+v / %v", more, err)
	}
	for _, row := range more.Items {
		if seen[row.DeliveryID] {
			t.Fatal("离线翻页重复记录")
		}
	}
	denied.Store(true)
	if _, err = m.History("all", "", ""); err == nil {
		t.Fatal("认证失败被当作普通离线状态")
	}
}

func TestBatchArrivalOnlyPromptsOnceAcrossPolls(t *testing.T) {
	var mu sync.Mutex
	rows := []Record{{DeliveryID: "a6b550b4-8bc5-4f4f-846d-000000000001", BatchID: "one-drag", SenderID: "1", RecipientID: "2", State: "pending", CanDownload: true}}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var value any = []Record{}
		if r.URL.Path == "/easyshare/delivery/pending" {
			value = append([]Record(nil), rows...)
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": value})
	}))
	defer control.Close()
	var prompts atomic.Int32
	session := Session{BaseURL: control.URL, UserID: "2", Token: "fixture"}
	m := NewManager(context.Background(), Options{Directory: t.TempDir(), Defaults: Settings{ReceiveMode: "ask"}, Current: func() Session { return session }, Notify: func(_ Record, _ Settings, first bool) {
		if !first {
			t.Error("首次接收没有询问")
		}
		prompts.Add(1)
	}})
	defer m.Close()
	if _, err := m.Inbox(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	next := rows[0]
	next.DeliveryID = "a6b550b4-8bc5-4f4f-846d-000000000002"
	rows = append(rows, next)
	mu.Unlock()
	if _, err := m.Inbox(); err != nil {
		t.Fatal(err)
	}
	if prompts.Load() != 1 {
		t.Fatal("同一拖拽批次重复唤醒接收窗口")
	}
	mu.Lock()
	next.DeliveryID = "a6b550b4-8bc5-4f4f-846d-000000000003"
	next.BatchID = "another-drag"
	rows = append(rows, next)
	mu.Unlock()
	if _, err := m.Inbox(); err != nil {
		t.Fatal(err)
	}
	if prompts.Load() != 2 {
		t.Fatal("新的拖拽批次丢失了提醒")
	}
}
