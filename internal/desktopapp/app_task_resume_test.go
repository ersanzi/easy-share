//go:build windows || darwin

package desktopapp

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/task"
)

type resumeFakeDrive struct {
	objects        []drive.Object
	body           string
	opens, uploads int
	openErr        error
	presignErr     error
	listCalls      int
	listHook       func(int) error
	uploadHook     func() error
	bodyFactory    func() io.ReadCloser
}

func (f *resumeFakeDrive) PresignGet(context.Context, string, string, string) (string, error) {
	return "unused", f.presignErr
}

func (f *resumeFakeDrive) Objects(context.Context, string, string) ([]drive.Object, error) {
	f.listCalls++
	if f.listHook != nil {
		if err := f.listHook(f.listCalls); err != nil {
			return nil, err
		}
	}
	return f.objects, nil
}
func (f *resumeFakeDrive) Open(context.Context, string, string, string) (io.ReadCloser, int64, error) {
	f.opens++
	if f.openErr != nil {
		return nil, 0, f.openErr
	}
	if f.bodyFactory != nil {
		return f.bodyFactory(), -1, nil
	}
	return io.NopCloser(strings.NewReader(f.body)), int64(len(f.body)), nil
}
func (f *resumeFakeDrive) UploadFileIfVersion(ctx context.Context, token, space, key, source string, version *int64, report drive.ProgressFunc) error {
	f.uploads++
	if f.uploadHook != nil {
		if err := f.uploadHook(); err != nil {
			return err
		}
	}
	report(int64(len(f.body)), int64(len(f.body)))
	return nil
}

func resumeAppFixture(t *testing.T) (*App, *desktop.Client, *account.Session, *task.AttemptUpdate, *int) {
	t.Helper()
	var mu sync.Mutex
	last := &task.AttemptUpdate{}
	abandoned := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-EasyShare-Account-Token") != "alice" {
			t.Error("借用其他账号")
		}
		if strings.HasSuffix(r.URL.Path, "/attempt") {
			var patch task.AttemptUpdate
			json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			*last = patch
			mu.Unlock()
		}
		if strings.HasSuffix(r.URL.Path, "/abandon") {
			*abandoned++
			w.WriteHeader(204)
			return
		}
		io.WriteString(w, `{}`)
	}))
	t.Cleanup(server.Close)
	session := &account.Session{Token: "alice"}
	core := desktop.NewClient(server.URL, "ipc").WithAccountToken("alice")
	app := &App{ctx: context.Background(), logger: log.New(io.Discard, "", 0), accountSession: session, client: core, configPath: filepath.Join(t.TempDir(), "config.json")}
	return app, core, session, last, abandoned
}
func resumeDownloadLease(t *testing.T, payload string) (task.AttemptLease, *resumeFakeDrive, string) {
	t.Helper()
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	hash := md5.Sum([]byte(payload))
	object := drive.Object{Path: "download.txt", Size: int64(len(payload)), FileId: 1, VersionId: 2, ContentMd5: hex.EncodeToString(hash[:])}
	remote, err := resumeRemote([]drive.Object{object}, object.Path)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "download.txt")
	r := task.ResumeIntent{Schema: 1, Space: "personal", ObjectKey: object.Path, Remote: remote, TargetPath: target, TargetParent: dir}
	return task.AttemptLease{Task: task.Task{ID: "resume", OwnerID: "alice-owner", Kind: task.KindCloudDownload, TotalBytes: int64(len(payload)), Attempt: 1, Resume: &r}, Token: "nonce"}, &resumeFakeDrive{objects: []drive.Object{object}, body: payload}, target
}

func TestAppResumeDownloadCompleteAndFailureBoundaries(t *testing.T) {
	for _, scenario := range []string{"success", "empty", "short", "long", "hash", "changed-remote", "changed-target", "switch-read", "revoked-final", "download-revoked", "changed-final-version"} {
		t.Run(scenario, func(t *testing.T) {
			app, core, session, last, _ := resumeAppFixture(t)
			payload := "payload"
			if scenario == "empty" {
				payload = ""
			}
			lease, client, target := resumeDownloadLease(t, payload)
			switch scenario {
			case "short":
				client.body = "pay"
			case "download-revoked":
				client.presignErr = fmt.Errorf("原件下载权限已撤销")
			case "long":
				client.body = "payload-too-long"
			case "hash":
				client.body = "changed"
			case "changed-remote":
				client.objects[0].VersionId++
			case "changed-target":
				os.WriteFile(target, []byte("keep-local"), 0600)
			case "switch-read":
				client.bodyFactory = func() io.ReadCloser {
					return &taskReviewBody{Reader: strings.NewReader(payload), before: func() {
						app.accountMu.Lock()
						app.accountSession = &account.Session{Token: "bob"}
						app.accountMu.Unlock()
					}}
				}
			case "revoked-final":
				client.listHook = func(n int) error {
					if n > 1 {
						return fmt.Errorf("forbidden")
					}
					return nil
				}
			case "changed-final-version":
				client.listHook = func(n int) error {
					if n > 1 {
						client.objects[0].VersionId++
					}
					return nil
				}
			}
			err := app.runResumableTask(core, client, "alice", session, lease)
			wantSuccess := scenario == "success" || scenario == "empty"
			if (err == nil) != wantSuccess {
				t.Fatalf("err=%v", err)
			}
			bytes, readErr := os.ReadFile(target)
			if wantSuccess {
				if readErr != nil || string(bytes) != payload || last.Status != task.StatusCompleted || last.TransferredBytes != int64(len(payload)) {
					t.Fatalf("完成结果不完整: %s %+v %v", bytes, last, readErr)
				}
			} else {
				if scenario == "changed-target" {
					if string(bytes) != "keep-local" {
						t.Fatal("覆盖本地修改")
					}
				} else if !os.IsNotExist(readErr) {
					t.Fatal("失败文件落位")
				}
				if last.Status != task.StatusFailed {
					t.Fatalf("失败未登记: %+v", last)
				}
			}
			matches, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".easyshare-download-*.part"))
			// 第三轮保留已登记任务的检查点；校验失败、未开始和已落位的正文不留 partial。
			wantPartial := scenario == "short" || scenario == "long" || scenario == "switch-read" || scenario == "revoked-final" || scenario == "download-revoked" || scenario == "changed-final-version"
			if (len(matches) == 1) != wantPartial || len(matches) > 1 {
				t.Fatalf("检查点保留边界不符: %v", matches)
			}
		})
	}
}

func TestAppResumeDownloadRestartsAndRecoversLostCompletion(t *testing.T) {
	for _, done := range []bool{false, true} {
		t.Run(fmt.Sprint(done), func(t *testing.T) {
			app, core, session, last, _ := resumeAppFixture(t)
			lease, client, target := resumeDownloadLease(t, "payload")
			lease.Task.Attempt = 2
			partial := filepath.Join(filepath.Dir(target), ".easyshare-download-old.part")
			os.WriteFile(partial, []byte("wrong-prefix"), 0600)
			if done {
				os.WriteFile(target, []byte("payload"), 0600)
			}
			if err := app.runResumableTask(core, client, "alice", session, lease); err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(target)
			if string(data) != "payload" || last.Status != task.StatusCompleted {
				t.Fatal("未恢复完整文件")
			}
			expected := 1
			if done {
				expected = 0
			}
			if client.opens != expected {
				t.Fatalf("网络重复下载: %d", client.opens)
			}
			data, _ = os.ReadFile(partial)
			if string(data) != "wrong-prefix" {
				t.Fatal("错误复用旧partial")
			}
		})
	}
}

func resumeUploadLease(t *testing.T) (task.AttemptLease, *resumeFakeDrive) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.txt")
	os.WriteFile(source, []byte("payload"), 0600)
	fp, err := task.Fingerprint(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	r := task.ResumeIntent{Schema: 1, Space: "personal", ObjectKey: "source.txt", SourcePath: source, Source: fp, ExpectedVersion: 4}
	value := task.Task{ID: "upload", Kind: task.KindCloudUpload, OwnerID: "alice-owner", TotalBytes: 7, Resume: &r, Attempt: 1}
	return task.AttemptLease{Task: value, Token: "nonce"}, &resumeFakeDrive{objects: []drive.Object{{Path: "source.txt", Size: 7, ContentMd5: fp.MD5, VersionId: 5}}, body: "payload"}
}

func TestAppResumeUploadChecksSourceBeforeNetworkAndAfterTransfer(t *testing.T) {
	for _, scenario := range []string{"success", "before", "during", "remote-bad-hash", "lost-completion", "stale-session"} {
		t.Run(scenario, func(t *testing.T) {
			app, core, session, last, _ := resumeAppFixture(t)
			lease, client := resumeUploadLease(t)
			switch scenario {
			case "before":
				os.WriteFile(lease.Task.Resume.SourcePath, []byte("changed"), 0600)
			case "during":
				client.uploadHook = func() error { return os.WriteFile(lease.Task.Resume.SourcePath, []byte("changed"), 0600) }
			case "remote-bad-hash":
				client.objects[0].ContentMd5 = strings.Repeat("0", 32)
			case "lost-completion":
				lease.Task.Attempt = 2
			case "stale-session":
				app.accountSession = &account.Session{Token: "bob"}
			}
			err := app.runResumableTask(core, client, "alice", session, lease)
			success := scenario == "success" || scenario == "lost-completion"
			if (err == nil) != success {
				t.Fatalf("err=%v", err)
			}
			if (scenario == "before" || scenario == "stale-session" || scenario == "lost-completion") && client.uploads != 0 {
				t.Fatal("不应启动上传")
			}
			if scenario == "before" || scenario == "during" {
				if !errors.Is(err, task.ErrSourceChanged) || last.ErrorCode != "TASK_SOURCE_CHANGED" {
					t.Fatal("源变化未分类")
				}
			}
			if success && last.Status != task.StatusCompleted {
				t.Fatal("上传未完成")
			}
		})
	}
}

func TestAppResumeReleasesClaimWhenFinalIdentityRejected(t *testing.T) {
	var releases int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/abandon") {
			releases++
			w.WriteHeader(204)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/attempt") {
			w.WriteHeader(403)
			io.WriteString(w, `{"message":"revoked"}`)
			return
		}
		io.WriteString(w, `{}`)
	}))
	defer server.Close()
	app, _, session, _, _ := resumeAppFixture(t)
	core := desktop.NewClient(server.URL, "ipc").WithAccountToken("alice")
	lease, client := resumeUploadLease(t)
	if err := app.runResumableTask(core, client, "alice", session, lease); err == nil {
		t.Fatal("失效回执伪成功")
	}
	if releases != 1 {
		t.Fatalf("未释放占用: %d", releases)
	}
}
