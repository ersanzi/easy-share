//go:build windows || darwin

package desktopapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/task"
)

func TestAppResumeFolderBatchesPreserveIntentsAndFailurePrefixes(t *testing.T) {
	for _, scenario := range []string{"128", "257", "bytes", "second-block-fails", "source-fails", "source-inside-block", "switch-after-block", "switch-before-block"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPluginUploadFixture(t)
			count := 257
			if scenario == "128" {
				count = 128
			}
			dir := t.TempDir()
			files := make([]string, count)
			for i := range files {
				files[i] = filepath.Join(dir, fmt.Sprintf("source-%03d.txt", i))
				if err := os.WriteFile(files[i], []byte("payload"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "source-fails" {
				if err := os.Remove(files[256]); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "source-inside-block" {
				if err := os.Remove(files[128]); err != nil {
					t.Fatal(err)
				}
			}
			base := "destination"
			if scenario == "bytes" {
				base = strings.Repeat("x", 6000)
			}
			firstKey := joinObjectKey(base, filepath.Base(dir)+"/"+filepath.Base(files[0]))
			f.objects = []drive.Object{{Path: firstKey, VersionId: 11}}
			var batches []int
			claims := 0
			batchID := ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/tasks/resumable/batch":
					if r.Header.Get("X-EasyShare-Account-Token") != "alice" {
						t.Error("批次借用新账号")
					}
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						w.WriteHeader(500)
						return
					}
					if len(body) > task.ResumableTaskBatchBytes {
						t.Error("未按字节切块")
					}
					var batch task.ResumableTaskBatch
					if err = json.Unmarshal(body, &batch); err != nil {
						t.Error(err)
						w.WriteHeader(500)
						return
					}
					batches = append(batches, len(batch.Tasks))
					if len(batch.Tasks) > task.ResumableTaskBatchLimit || len(batch.Tasks) == 0 {
						t.Error("批大小无界")
					}
					if scenario == "second-block-fails" && len(batches) == 2 {
						w.WriteHeader(409)
						_ = json.NewEncoder(w).Encode(map[string]string{"message": "登记失败"})
						return
					}
					values := make([]task.Task, len(batch.Tasks))
					for i, item := range batch.Tasks {
						if batchID == "" {
							batchID = item.BatchID
						}
						if item.BatchID != batchID || !strings.HasPrefix(item.BatchID, "folder-") {
							t.Error("批次身份丢失")
						}
						if err = item.Resume.CheckLocal(f.app.ctx, item.Kind); err != nil {
							t.Error("源指纹丢失", err)
						}
						if item.Resume.ObjectKey == firstKey && item.Resume.ExpectedVersion != 11 {
							t.Error("目标当前版本丢失")
						}
						values[i] = task.Task{Kind: item.Kind, OwnerID: "alice-owner", Direction: task.DirectionSend, FileName: filepath.Base(item.Resume.SourcePath), BatchID: item.BatchID, TotalBytes: item.Resume.Source.Size, Resume: &item.Resume}
					}
					created, err := f.store.CreateResumableMany(values)
					if err != nil {
						t.Error(err)
						w.WriteHeader(500)
						return
					}
					if scenario == "switch-after-block" {
						f.app.accountMu.Lock()
						f.app.accountSession = &account.Session{Token: "bob"}
						f.app.accountMu.Unlock()
					}
					_ = json.NewEncoder(w).Encode(created)
				case strings.HasSuffix(r.URL.Path, "/retry"):
					claims++
					if len(f.store.List()) != count {
						t.Error("全部登记前已经执行")
					}
					w.WriteHeader(409)
					_ = json.NewEncoder(w).Encode(map[string]string{"message": "领取失败"})
				case r.URL.Path == "/easyshare/drive/objects" && scenario == "switch-before-block":
					f.app.accountMu.Lock()
					f.app.accountSession = &account.Session{Token: "bob"}
					f.app.accountMu.Unlock()
					f.serve(w, r)
				default:
					f.serve(w, r)
				}
			}))
			defer server.Close()
			core := desktop.NewClient(server.URL, "ipc")
			err := f.app.uploadResumableFolder(core, drive.New(server.URL), "alice", "personal", dir, base, files)
			if err == nil {
				t.Fatal("失败被吞掉")
			}
			want := count
			wantClaims := count
			switch scenario {
			case "source-inside-block":
				want = 128
				wantClaims = 0
			case "second-block-fails", "source-fails", "switch-after-block":
				want = 256
				wantClaims = 0
			case "switch-before-block":
				want = 0
				wantClaims = 0
			}
			if len(f.store.List()) != want || claims != wantClaims {
				t.Fatalf("丢文件或假成功: registered=%d claims=%d want=%d/%d batches=%v", len(f.store.List()), claims, want, wantClaims, batches)
			}
			for _, value := range f.store.List() {
				if value.OwnerID != "alice-owner" || value.Status != task.StatusQueued || !value.Retryable {
					t.Fatal("失败前缀不可重试或归错账号")
				}
			}
			if len(f.store.ListFor("bob-owner")) != 0 {
				t.Fatal("批次跨账号可见")
			}
			if (scenario == "257" || scenario == "bytes") && len(batches) != 2 {
				t.Fatal("没有自动跨块", batches)
			}
		})
	}
}

func TestAppResumeFolderFirstUploadFailureStillExecutesLaterFiles(t *testing.T) {
	f := newPluginUploadFixture(t)
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "first.txt"), filepath.Join(dir, "second.txt")}
	for _, name := range files {
		if err := os.WriteFile(name, []byte("payload"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	claims := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tasks/resumable/batch" {
			var batch task.ResumableTaskBatch
			_ = json.NewDecoder(r.Body).Decode(&batch)
			values := make([]task.Task, len(batch.Tasks))
			for i, item := range batch.Tasks {
				values[i] = task.Task{Kind: item.Kind, OwnerID: "alice-owner", Direction: task.DirectionSend, TotalBytes: item.Resume.Source.Size, BatchID: item.BatchID, Resume: &item.Resume}
			}
			created, err := f.store.CreateResumableMany(values)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			_ = json.NewEncoder(w).Encode(created)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/retry") {
			claims++
			if len(f.store.List()) != 2 {
				t.Error("先执行后登记")
			}
		}
		if r.URL.Path == "/easyshare/drive/presign-put" && claims == 1 {
			w.WriteHeader(403)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 403, "msg": "第一文件无写权限"})
			return
		}
		f.serve(w, r)
	}))
	defer server.Close()
	if err := f.app.uploadResumableFolder(desktop.NewClient(server.URL, "ipc"), drive.New(server.URL), "alice", "personal", dir, "", files); err == nil {
		t.Fatal("第一文件失败被吞掉")
	}
	failed, complete := 0, 0
	for _, value := range f.store.List() {
		switch value.Status {
		case task.StatusFailed:
			failed++
		case task.StatusCompleted:
			complete++
		}
	}
	if claims != 2 || failed != 1 || complete != 1 || f.puts != 1 {
		t.Fatalf("后续文件未执行: claims=%d failed=%d complete=%d puts=%d", claims, failed, complete, f.puts)
	}
}
