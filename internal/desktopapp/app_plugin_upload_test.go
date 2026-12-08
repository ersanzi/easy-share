//go:build windows || darwin

package desktopapp

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/plugin"
	"easyshare/internal/task"
)

// 测试从真实插件能力注册表出发，保留 HTTP 客户端、源指纹、持久任务、直传及重试执行器。
type pluginUploadFixture struct {
	app      *App
	registry *plugin.Registry
	store    *task.Store
	mu       sync.Mutex
	objects  []drive.Object
	key      string
	body     string
	puts     int
	failure  string
	listGate chan struct{}
	listed   chan struct{}
	listOnce sync.Once
	endGate  chan struct{}
	ending   chan struct{}
	endOnce  sync.Once
}

func newPluginUploadFixture(t *testing.T) *pluginUploadFixture {
	t.Helper()
	f := &pluginUploadFixture{store: task.NewStore()}
	dataRoot := t.TempDir()
	f.store.EnablePersistence(filepath.Join(dataRoot, "tasks.json"))
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	session := &account.Session{Token: "alice"}
	f.app = &App{ctx: context.Background(), logger: log.New(io.Discard, "", 0), accountSession: session,
		client: desktop.NewClient(server.URL, "ipc"), configPath: filepath.Join(dataRoot, "config.json")}
	f.app.config.PlatformBaseURL = server.URL
	f.registry = plugin.NewRegistry()
	f.app.registerCapabilities(f.registry, nil)
	return f
}

func (f *pluginUploadFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	failure := f.failure
	f.mu.Unlock()
	reply := func(value any) { _ = json.NewEncoder(w).Encode(value) }
	ruoyi := func(value any) { reply(map[string]any{"code": 200, "data": value}) }
	errReply := func(err error) { w.WriteHeader(http.StatusBadRequest); reply(map[string]any{"message": err.Error()}) }
	switch r.URL.Path {
	case "/easyshare/drive/capabilities":
		ruoyi(map[string]any{"uploadCommitVerification": true})
	case "/easyshare/drive/objects":
		f.listOnce.Do(func() {
			if f.listed != nil {
				close(f.listed)
				<-f.listGate
			}
		})
		if failure == "objects" {
			w.WriteHeader(http.StatusForbidden)
			ruoyi(nil)
			return
		}
		f.mu.Lock()
		objects := append([]drive.Object{}, f.objects...)
		f.mu.Unlock()
		ruoyi(objects)
	case "/easyshare/drive/presign-put":
		if failure == "upload" {
			w.WriteHeader(http.StatusForbidden)
			reply(map[string]any{"code": 403, "msg": "上传暂不可用"})
			return
		}
		var request struct{ Path string }
		_ = json.NewDecoder(r.Body).Decode(&request)
		f.mu.Lock()
		f.key = request.Path
		f.mu.Unlock()
		ruoyi(map[string]any{"url": "http://" + r.Host + "/stage", "sessionId": 9, "commitProtocol": 2})
	case "/stage":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			errReply(err)
			return
		}
		f.mu.Lock()
		f.body = string(body)
		f.puts++
		f.mu.Unlock()
	case "/easyshare/drive/upload-session/complete":
		f.mu.Lock()
		hash := md5.Sum([]byte(f.body))
		f.objects = []drive.Object{{Path: f.key, Size: int64(len(f.body)), ContentMd5: hex.EncodeToString(hash[:]), FileId: 1, VersionId: 1}}
		f.mu.Unlock()
		ruoyi(map[string]any{"fileId": 1})
	case "/easyshare/drive/upload-commit":
		f.mu.Lock()
		size := len(f.body)
		f.mu.Unlock()
		ruoyi(map[string]any{"fileId": 1, "version": 1, "size": size, "verified": true})
	case "/api/tasks/resumable":
		var request struct {
			Kind   task.Kind
			Intent task.ResumeIntent `json:"resumeIntent"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		created, err := f.store.CreateResumable(task.Task{Kind: request.Kind, OwnerID: "alice-owner", Direction: task.DirectionSend,
			FileName: request.Intent.ObjectKey, TotalBytes: request.Intent.Source.Size, Resume: &request.Intent})
		if err != nil {
			errReply(err)
			return
		}
		if failure == "create-receipt" {
			w.WriteHeader(http.StatusServiceUnavailable)
			reply(map[string]any{"message": "登记回执丢失"})
			return
		}
		reply(created)
	default:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 4 || parts[0] != "api" || parts[1] != "tasks" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch parts[3] {
		case "retry":
			var request struct{ Process task.ProcessIdentity }
			_ = json.NewDecoder(r.Body).Decode(&request)
			lease, err := f.store.BeginAttempt(parts[2], "alice-owner", request.Process)
			if err != nil {
				errReply(err)
				return
			}
			reply(lease)
		case "attempt":
			var patch task.AttemptUpdate
			_ = json.NewDecoder(r.Body).Decode(&patch)
			if patch.Status == task.StatusCompleted {
				f.endOnce.Do(func() {
					if f.ending != nil {
						close(f.ending)
						<-f.endGate
					}
				})
				if failure == "finish-receipt" {
					w.WriteHeader(http.StatusForbidden)
					reply(map[string]any{"message": "完成回执被拒绝"})
					return
				}
			}
			_, err := f.store.UpdateAttempt(parts[2], "alice-owner", patch)
			if err != nil {
				errReply(err)
			}
		case "abandon":
			var request struct {
				Token string `json:"attemptToken"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			if err := f.store.AbandonAttempt(parts[2], request.Token); err != nil {
				errReply(err)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func (f *pluginUploadFixture) invoke(content string) (any, error) {
	args, _ := json.Marshal(map[string]string{"filename": "周报/本周.md", "content": content})
	return f.registry.Invoke([]string{plugin.PermDriveUpload}, "drive.upload", args)
}

func (f *pluginUploadFixture) onlyTask(t *testing.T) task.Task {
	t.Helper()
	values := f.store.List()
	if len(values) != 1 {
		t.Fatalf("任务数=%d", len(values))
	}
	return values[0]
}

func waitPluginUpload(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("等待插件上传结果超时")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPluginUploadWaitsForSourceTransferAndCompletionReceipt(t *testing.T) {
	f := newPluginUploadFixture(t)
	f.listed, f.listGate = make(chan struct{}), make(chan struct{})
	f.ending, f.endGate = make(chan struct{}), make(chan struct{})
	var releaseList, releaseEnd sync.Once
	t.Cleanup(func() { releaseList.Do(func() { close(f.listGate) }); releaseEnd.Do(func() { close(f.endGate) }) })
	type result struct {
		value any
		err   error
	}
	finished := make(chan result, 1)
	content := "# 本周工作\n正文必须完整抵达云端"
	go func() { value, err := f.invoke(content); finished <- result{value, err} }()
	select {
	case <-f.listed:
	case <-time.After(5 * time.Second):
		t.Fatal("未进入真实 Objects 请求")
	}
	root, err := f.app.pluginUploadRoot()
	if err != nil {
		t.Fatal(err)
	}
	sources, err := filepath.Glob(filepath.Join(root, "source-*", "content"))
	if err != nil || len(sources) != 1 {
		t.Fatalf("等待网络时正文源已丢失: %v %v", sources, err)
	}
	source := sources[0]
	if body, err := os.ReadFile(source); err != nil || string(body) != content {
		t.Fatalf("正文源=%q err=%v", body, err)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(source)
		dirInfo, _ := os.Stat(filepath.Dir(source))
		if info.Mode().Perm() != 0600 || dirInfo.Mode().Perm() != 0700 {
			t.Fatal("源不是私有文件/目录")
		}
	}
	select {
	case got := <-finished:
		t.Fatalf("Objects 尚未完成已返回: %+v", got)
	default:
	}
	releaseList.Do(func() { close(f.listGate) })
	select {
	case <-f.ending:
	case <-time.After(5 * time.Second):
		t.Fatal("未进入完成回执")
	}
	select {
	case got := <-finished:
		t.Fatalf("完成回执尚未落盘已返回: %+v", got)
	default:
	}
	if _, err = os.Stat(source); err != nil {
		t.Fatal("完成回执前删除了正文", err)
	}
	releaseEnd.Do(func() { close(f.endGate) })
	select {
	case got := <-finished:
		if got.err != nil || got.value != true {
			t.Fatalf("上传结果=%+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("真实上传未结束")
	}
	if f.body != content || f.puts != 1 {
		t.Fatalf("云端正文=%q PUT=%d", f.body, f.puts)
	}
	if f.onlyTask(t).Status != task.StatusCompleted {
		t.Fatal("任务未完成")
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("成功源未释放: %v", err)
	}
}

func TestPluginUploadFailureRetainsPersistedSourceAndRetryCompletes(t *testing.T) {
	for _, failure := range []string{"upload", "finish-receipt", "create-receipt"} {
		t.Run(failure, func(t *testing.T) {
			f := newPluginUploadFixture(t)
			f.failure = failure
			content := "失败后仍可重试的周报"
			value, err := f.invoke(content)
			if err == nil || value == true {
				t.Fatalf("失败伪成功: value=%v err=%v", value, err)
			}
			created := f.onlyTask(t)
			if created.Resume == nil || !created.Retryable {
				t.Fatalf("任务未保留重试意图: %+v", created)
			}
			source := created.Resume.SourcePath
			if body, err := os.ReadFile(source); err != nil || string(body) != content {
				t.Fatalf("失败源丢失: %q %v", body, err)
			}
			persisted := task.NewStore()
			persisted.EnablePersistence(filepath.Join(filepath.Dir(f.app.configPath), "tasks.json"))
			recovered, ok := persisted.Get(created.ID)
			if !ok || recovered.Resume == nil || recovered.Resume.SourcePath != source {
				t.Fatal("重启后丢失正文意图")
			}
			f.mu.Lock()
			f.failure = ""
			f.mu.Unlock()
			// 使用新 App 模拟客户端重启，重试只从 Core 领取持久化任务 ID。
			restarted := &App{ctx: context.Background(), logger: f.app.logger, client: f.app.client, accountSession: f.app.accountSession,
				config: f.app.config, configPath: f.app.configPath}
			if err := restarted.RetryTask(created.ID); err != nil {
				t.Fatal(err)
			}
			waitPluginUpload(t, func() bool {
				current, _ := f.store.Get(created.ID)
				_, statErr := os.Stat(source)
				return current.Status == task.StatusCompleted && os.IsNotExist(statErr)
			})
			f.mu.Lock()
			body, puts := f.body, f.puts
			f.mu.Unlock()
			if body != content || puts != 1 {
				t.Fatalf("重试正文=%q PUT=%d", body, puts)
			}
		})
	}
}

func TestPluginUploadPreRegistrationFailureReleasesSource(t *testing.T) {
	f := newPluginUploadFixture(t)
	f.failure = "objects"
	if value, err := f.invoke("未登记正文"); err == nil || value == true {
		t.Fatal("列表失败伪成功")
	}
	if len(f.store.List()) != 0 {
		t.Fatal("列表失败不应登记任务")
	}
	root, err := f.app.pluginUploadRoot()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("登记前失败未清理: %v %v", entries, err)
	}
}

func TestOrdinaryUploadSourceIsNeverCleaned(t *testing.T) {
	f := newPluginUploadFixture(t)
	source := filepath.Join(t.TempDir(), "content")
	if err := os.WriteFile(source, []byte("普通用户文件"), 0600); err != nil {
		t.Fatal(err)
	}
	core, client, token, err := f.app.uploadClients()
	if err != nil {
		t.Fatal(err)
	}
	if err = f.app.uploadSingleFile(core, client, token, drive.SpacePersonal, source, "ordinary.txt"); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(source); err != nil || string(body) != "普通用户文件" {
		t.Fatalf("误删用户源: %q %v", body, err)
	}
}

func TestPluginUploadCleanupRejectsUnownedAndNestedPaths(t *testing.T) {
	f := newPluginUploadFixture(t)
	owned, err := f.app.createPluginUploadSource("owned")
	if err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(filepath.Dir(owned), "user.txt")
	if err = os.WriteFile(extra, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	f.app.cleanupPluginUploadSource(extra)
	f.app.cleanupPluginUploadSource(owned)
	if body, err := os.ReadFile(extra); err != nil || string(body) != "keep" {
		t.Fatalf("递归误删同目录文件: %q %v", body, err)
	}
	root, _ := f.app.pluginUploadRoot()
	unowned := filepath.Join(root, "user-directory", "content")
	if err := os.MkdirAll(filepath.Dir(unowned), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unowned, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	f.app.cleanupPluginUploadSource(unowned)
	if _, err := os.Stat(unowned); err != nil {
		t.Fatal("误删非随机目录文件", err)
	}
	nested := filepath.Join(filepath.Dir(owned), "nested", "content")
	if err := os.MkdirAll(filepath.Dir(nested), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nested, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	f.app.cleanupPluginUploadSource(nested)
	if _, err := os.Stat(nested); err != nil {
		t.Fatal("误删深层文件", err)
	}
}

func TestPluginUploadCleanupRejectsLinkedSource(t *testing.T) {
	f := newPluginUploadFixture(t)
	owned, err := f.app.createPluginUploadSource("owned")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(out, []byte("用户原件"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(owned); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, owned); err != nil {
		t.Skipf("本机不允许创建符号链接: %v", err)
	}
	f.app.cleanupPluginUploadSource(owned)
	if info, err := os.Lstat(owned); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("清理不应处理链接源", err)
	}
	if body, err := os.ReadFile(out); err != nil || string(body) != "用户原件" {
		t.Fatalf("链接外用户原件被修改: %q %v", body, err)
	}
}
