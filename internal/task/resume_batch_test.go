package task

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResumeBatchAtomicValidationAndRecovery(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	previous := resumeFixture(t, s)
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"bad-item", "mixed-owner", "empty", "oversize"} {
		t.Run(scenario, func(t *testing.T) {
			input := []Task{cloneTask(previous), cloneTask(previous)}
			switch scenario {
			case "bad-item":
				input[1].Resume.ObjectKey = "../escape"
			case "mixed-owner":
				input[1].OwnerID = "bob"
			case "empty":
				input = nil
			case "oversize":
				input = make([]Task, ResumableTaskBatchLimit+1)
			}
			if values, err := s.CreateResumableMany(input); !errors.Is(err, ErrInvalidTask) || len(values) != 0 {
				t.Fatalf("拒绝失败: %v %+v", err, values)
			}
			after, err := os.ReadFile(name)
			if err != nil || string(before) != string(after) || len(s.List()) != 1 {
				t.Fatal("坏项提交了部分任务")
			}
		})
	}
	input := make([]Task, ResumableTaskBatchLimit)
	for i := range input {
		input[i] = cloneTask(previous)
	}
	created, err := s.CreateResumableMany(input)
	if err != nil {
		t.Fatal(err)
	}
	input[0].Resume.ObjectKey = "mutated-input"
	firstID := created[0].ID
	created[0].Resume.ObjectKey = "mutated-return"
	first, _ := s.Get(firstID)
	if first.Resume.ObjectKey != previous.Resume.ObjectKey {
		t.Fatal("批次共享意图指针")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var stored []Task
	if err = json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) != len(created)+1 {
		t.Fatal("未持久完整批次")
	}
	recovered := NewStore()
	recovered.EnablePersistence(name)
	ids := map[string]bool{previous.ID: true}
	for _, value := range created {
		if ids[value.ID] {
			t.Fatal("覆盖旧任务或ID重复")
		}
		ids[value.ID] = true
		got, found := recovered.Get(value.ID)
		if !found || got.OwnerID != "alice" || !reflect.DeepEqual(got.Resume, previous.Resume) || got.Attempt != 0 || !got.Retryable || got.Status != StatusInterrupted {
			t.Fatalf("重载丢失意图: %+v", got)
		}
	}
	for _, value := range stored {
		if value.Status != StatusQueued || value.Execution != nil {
			t.Fatal("磁盘任务不是待执行意图")
		}
	}
	if len(recovered.ListFor("bob")) != 0 {
		t.Fatal("跨账号可见")
	}
}

func TestResumeBatchPersistFailureKeepsMemoryAndOldHistory(t *testing.T) {
	s := NewStore()
	name := filepath.Join(t.TempDir(), "history.json")
	s.EnablePersistence(name)
	previous := resumeFixture(t, s)
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	// 目录占据目标文件名，保证原子替换失败；旧历史和已提交任务均保留。
	blocked := filepath.Join(t.TempDir(), "history.json")
	if err = os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	s.EnablePersistence(blocked)
	if values, err := s.CreateResumableMany([]Task{previous, previous}); err == nil || len(values) != 0 {
		t.Fatal("刷盘失败仍回报登记成功")
	}
	if len(s.List()) != 1 {
		t.Fatal("刷盘失败存在半批内存")
	}
	after, err := os.ReadFile(name)
	if err != nil || string(after) != string(before) {
		t.Fatal("覆盖旧历史")
	}
}
