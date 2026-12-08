package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func resumeFixture(t *testing.T, s *Store) Task {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	fp, err := Fingerprint(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	intent := ResumeIntent{Schema: 1, Space: "personal", ObjectKey: "source.txt", SourcePath: source, Source: fp}
	value, err := s.CreateResumable(Task{Kind: KindCloudUpload, OwnerID: "alice", FileName: "source.txt", Direction: DirectionSend, TotalBytes: 7, Resume: &intent})
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func currentProcess(t *testing.T) ProcessIdentity {
	t.Helper()
	p, err := InspectProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResumePersistenceKeepsIntentAndInterruptsDeadProcess(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	v := resumeFixture(t, s)
	lease, err := s.BeginAttempt(v.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateAttempt(v.ID, "alice", AttemptUpdate{Token: lease.Token, Status: StatusRunning, TransferredBytes: 4, Speed: 2})
	if err != nil {
		t.Fatal(err)
	}
	s.mutex.Lock()
	dead := s.tasks[v.ID]
	dead.Execution.Process.Started = "previous-process"
	s.tasks[v.ID] = dead
	s.mutex.Unlock()
	s.persist()
	recovered := NewStore()
	recovered.EnablePersistence(name)
	got, _ := recovered.Get(v.ID)
	if got.Status != StatusInterrupted || !got.Retryable || got.Resume == nil || got.Resume.Source != v.Resume.Source || got.OwnerID != "alice" {
		t.Fatalf("恢复失败: %+v", got)
	}
	next, err := recovered.BeginAttempt(v.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	if next.Task.Attempt != 2 || next.Task.TransferredBytes != 0 || next.Token == lease.Token {
		t.Fatalf("未重置执行: %+v", next)
	}
	if _, err = recovered.UpdateAttempt(v.ID, "alice", AttemptUpdate{Token: lease.Token, Status: StatusCompleted, TransferredBytes: 7}); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("旧回调未拒绝: %v", err)
	}
}

func TestResumeCoreRestartDoesNotStealLiveExecution(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	v := resumeFixture(t, s)
	lease, err := s.BeginAttempt(v.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	recovered := NewStore()
	recovered.EnablePersistence(name)
	got, _ := recovered.Get(v.ID)
	if got.Status != StatusRunning || got.Retryable {
		t.Fatalf("活执行被中断: %+v", got)
	}
	if _, err = recovered.BeginAttempt(v.ID, "alice", currentProcess(t)); !errors.Is(err, ErrTaskBusy) {
		t.Fatal(err)
	}
	if _, err = recovered.UpdateAttempt(v.ID, "alice", AttemptUpdate{Token: lease.Token, Status: StatusCompleted, TransferredBytes: 7}); err != nil {
		t.Fatal(err)
	}
}

func TestResumeConcurrentClaimAndOwnerBoundary(t *testing.T) {
	s := NewStore()
	v := resumeFixture(t, s)
	p := currentProcess(t)
	if _, err := s.BeginAttempt(v.ID, "bob", p); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.BeginAttempt(v.ID, "alice", p)
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrTaskBusy) {
				t.Errorf("领取错误: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("并发执行数: %d", wins.Load())
	}
	if err := s.DeleteFor(v.ID, "alice"); !errors.Is(err, ErrTaskBusy) {
		t.Fatal(err)
	}
	if _, err := s.Update(v.ID, func(v *Task) error { v.Status = StatusFailed; return nil }); !errors.Is(err, ErrManagedTask) {
		t.Fatal(err)
	}
	if len(s.ListFor("bob")) != 0 || len(s.ListFor("")) != 0 {
		t.Fatal("意图跨账号泄露")
	}
	visible := s.ListFor("alice")
	if visible[0].Resume != nil || visible[0].Execution != nil {
		t.Fatal("列表泄露内部意图或领取凭据")
	}
}

func TestResumeRejectsChangesWithSameSizeAndTimestamp(t *testing.T) {
	s := NewStore()
	v := resumeFixture(t, s)
	info, _ := os.Stat(v.Resume.SourcePath)
	if err := os.WriteFile(v.Resume.SourcePath, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(v.Resume.SourcePath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := v.Resume.CheckLocal(context.Background(), KindCloudUpload); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("同长度/时间变化漏检: %v", err)
	}
}

func TestResumeCopiesAndPersistFailure(t *testing.T) {
	s := NewStore()
	v := resumeFixture(t, s)
	original := v.Resume.SourcePath
	v.Resume.SourcePath = "forged"
	got, _ := s.Get(v.ID)
	if got.Resume.SourcePath != original {
		t.Fatal("返回值共享指针")
	}
	got.Resume.ObjectKey = "forged"
	got, _ = s.Get(v.ID)
	if got.Resume.ObjectKey != "source.txt" {
		t.Fatal("读取值共享指针")
	}
	block := filepath.Join(t.TempDir(), "blocked")
	os.WriteFile(block, []byte("x"), 0600)
	s.EnablePersistence(filepath.Join(block, "history.json"))
	if _, err := s.BeginAttempt(v.ID, "alice", currentProcess(t)); err == nil {
		t.Fatal("写盘失败仍领取")
	}
	got, _ = s.Get(v.ID)
	if got.Attempt != 0 || !got.Retryable {
		t.Fatal("失败领取改变内存")
	}
}

func TestResumeLegacyExplicitlyNotRetryable(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	legacy, err := s.Create(Task{OwnerID: "alice", Kind: KindCloudDownload, Status: StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	recovered := NewStore()
	recovered.EnablePersistence(name)
	got, _ := recovered.Get(legacy.ID)
	if got.Status != StatusInterrupted || got.Retryable || !strings.Contains(got.RetryReason, "旧任务") {
		t.Fatalf("旧任务伪恢复: %+v", got)
	}
	if _, err = recovered.BeginAttempt(legacy.ID, "alice", currentProcess(t)); !errors.Is(err, ErrNotRetryable) {
		t.Fatal(err)
	}
}

func TestResumeAbandonOnlyMatchingAttemptAndAllowsNewClaim(t *testing.T) {
	s := NewStore()
	v := resumeFixture(t, s)
	lease, err := s.BeginAttempt(v.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AbandonAttempt(v.ID, "wrong"); !errors.Is(err, ErrStaleAttempt) {
		t.Fatal(err)
	}
	if err = s.AbandonAttempt(v.ID, lease.Token); err != nil {
		t.Fatal(err)
	}
	next, err := s.BeginAttempt(v.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AbandonAttempt(v.ID, lease.Token); !errors.Is(err, ErrStaleAttempt) {
		t.Fatal(err)
	}
	if _, err = s.UpdateAttempt(v.ID, "bob", AttemptUpdate{Token: next.Token, Status: StatusCompleted, TransferredBytes: 7}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal(err)
	}
}

func TestResumeDestinationSerializesDistinctTasks(t *testing.T) {
	s := NewStore()
	v := resumeFixture(t, s)
	next, err := s.CreateResumable(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginAttempt(v.ID, "alice", currentProcess(t)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginAttempt(next.ID, "alice", currentProcess(t)); !errors.Is(err, ErrTaskBusy) {
		t.Fatal(err)
	}
}

func TestResumeDownloadTargetFingerprint(t *testing.T) {
	dir := t.TempDir()
	parent, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(parent, "target.txt")
	r := ResumeIntent{TargetPath: name, TargetParent: parent}
	if err = r.CheckLocal(context.Background(), KindCloudDownload); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(name, []byte("new local content"), 0600)
	if err = r.CheckLocal(context.Background(), KindCloudDownload); !errors.Is(err, ErrTargetChanged) {
		t.Fatal(err)
	}
}

func TestResumeRetargetPreservesNewDestinationAcrossRestart(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	value := resumeFixture(t, s)
	lease, err := s.BeginAttempt(value.ID, "alice", currentProcess(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RetargetUpload(value.ID, "bob", lease.Token, "conflict.txt"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal(err)
	}
	if _, err = s.RetargetUpload(value.ID, "alice", "wrong", "conflict.txt"); !errors.Is(err, ErrStaleAttempt) {
		t.Fatal(err)
	}
	if _, err = s.RetargetUpload(value.ID, "alice", lease.Token, "../escape.txt"); !errors.Is(err, ErrInvalidTask) {
		t.Fatal(err)
	}
	changed, err := s.RetargetUpload(value.ID, "alice", lease.Token, "conflict.txt")
	if err != nil {
		t.Fatal(err)
	}
	if changed.Resume.ObjectKey != "conflict.txt" || changed.Resume.ExpectedVersion != 0 || changed.Resume.Source != value.Resume.Source {
		t.Fatal("重定向损坏意图")
	}
	recovered := NewStore()
	recovered.EnablePersistence(name)
	got, _ := recovered.Get(value.ID)
	if got.Resume.ObjectKey != "conflict.txt" {
		t.Fatal("重启丢失冲突副本目标")
	}
}
