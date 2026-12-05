package task

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// EnablePersistence 恢复完整任务意图；仅还活着的执行进程能够保留领取权。
func (s *Store) EnablePersistence(path string) {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	s.persistPath = path
	s.mutex.Unlock()
	s.loadHistory()
}

func (s *Store) ClearHistory() {
	s.mutex.Lock()
	for id, value := range s.tasks {
		if terminal(value.Status) {
			delete(s.tasks, id)
		}
	}
	s.mutex.Unlock()
	s.persist()
}

func (s *Store) loadHistory() {
	s.mutex.RLock()
	name := s.persistPath
	s.mutex.RUnlock()
	if name == "" {
		return
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return
	}
	var history []Task
	if json.Unmarshal(data, &history) != nil {
		return
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for _, value := range history {
		if value.ID == "" {
			continue
		}
		if _, exists := s.tasks[value.ID]; exists {
			continue
		}
		// 不迁移猜测旧任务的账号或目标；缺失恢复信息的旧记录只供历史展示。
		if !terminal(value.Status) && value.Status != StatusPending {
			if value.Kind == KindCloudUpload || value.Kind == KindCloudDownload {
				if !executionAlive(value) {
					value.Status = StatusInterrupted
					value.Execution = nil
					value.Speed = 0
					value.ErrorCode = "TASK_INTERRUPTED"
					value.Error = "传输已中断"
				}
			} else {
				value.Status = StatusWaitingNetwork
			}
		}
		if value.Resume != nil && value.Resume.Validate(value.Kind, value.TotalBytes) != nil {
			value.Resume = nil
			value.Execution = nil
		}
		s.tasks[value.ID] = value
	}
}

func (s *Store) persist() {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.RLock()
	name := s.persistPath
	all := make([]Task, 0, len(s.tasks))
	for _, value := range s.tasks {
		all = append(all, value)
	}
	s.mutex.RUnlock()
	_ = writeHistory(name, all)
}

// writeHistory 先刷盘再原子替换；恢复任务调用方必须处理错误，不能丢失意图后仍传输。
func writeHistory(name string, all []Task) error {
	if name == "" {
		return nil
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(name)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "activities-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), name)
}
