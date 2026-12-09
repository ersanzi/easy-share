package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// EnablePersistence 先恢复旧检查点和完整日志，再按真实进程状态重建执行占用。
// 损坏的历史不能被下一次任务更新静默覆盖；错误同时阻止后续持久变更。
func (s *Store) EnablePersistence(name string) error {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.persistPath, s.persistError, s.journal = name, nil, journalState{}
	if name == "" {
		return nil
	}
	if err := s.loadHistoryLocked(); err != nil {
		s.persistError = fmt.Errorf("恢复任务历史失败：%w", err)
		return s.persistError
	}
	return nil
}

func (s *Store) ClearHistory() error {
	return s.clearHistoryMatching(func(Task) bool { return true }, false)
}

func (s *Store) loadHistoryLocked() error {
	data, err := os.ReadFile(s.persistPath)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	recovered := make(map[string]Task)
	if !missing {
		var history []Task
		if err := json.Unmarshal(data, &history); err != nil {
			return fmt.Errorf("检查点格式损坏：%w", err)
		}
		for _, value := range history {
			if value.ID == "" || !validStatus(value.Status) || !validKind(value.Kind) || !validDirection(value.Direction) || !validProgress(value) || !validControlAction(value.ControlRequested) {
				return fmt.Errorf("任务检查点含无效记录，保留原件")
			}
			if _, duplicate := recovered[value.ID]; duplicate {
				return fmt.Errorf("任务检查点含重复身份，保留原件")
			}
			recovered[value.ID] = value
		}
	}
	if err := s.replayJournalLocked(recovered); err != nil {
		return err
	}
	if missing && s.journal.records > 0 {
		return fmt.Errorf("任务检查点缺失，请先恢复检查点，保留现有日志")
	}
	for id, value := range recovered {
		if _, exists := s.tasks[id]; exists {
			continue
		}
		if !validControlAction(value.ControlRequested) {
			return fmt.Errorf("任务控制请求无效，保留历史原件")
		}
		if value.ControlRequested != "" && !executionAlive(value) {
			value.Status, value.Execution, value.ControlRequested = controlStatus(value.ControlRequested), nil, ""
		}
		// LAN 连接不跨 Core 重启存活，旧待确认记录也不能保留执行占用。
		if (value.Kind == KindLANSend || value.Kind == KindLANReceive) && !terminal(value.Status) {
			value.Execution = nil
			value.Status, value.Speed = StatusInterrupted, 0
			value.Error = "局域网连接已中断，请重新发送"
		} else if !terminal(value.Status) && value.Status != StatusPending && value.Status != StatusPaused {
			// 不猜测旧任务的账号或目标，缺失恢复信息的旧记录只供历史展示。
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
		s.tasks[id] = value
	}
	// 恢复后的合并状态和中断确认也要持久化；先提交旧格式基线，再清理已重放日志。
	return s.checkpointLocked()
}

// PersistenceError 让 API 明确报告恢复失败，不能把不可读的历史伪装为空列表。
func (s *Store) PersistenceError() error {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.persistError
}

// Checkpoint 供 Core 有序退出和回滚准备调用，检查点仍是旧版 []Task JSON。
func (s *Store) Checkpoint() error {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.persistError != nil {
		return s.persistError
	}
	return s.checkpointLocked()
}

func (s *Store) persist() error { return s.Checkpoint() }

func (s *Store) checkpointLocked() error {
	if s.persistPath == "" {
		return nil
	}
	all := make([]Task, 0, len(s.tasks))
	for _, value := range s.tasks {
		all = append(all, value)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	if err := writeHistory(s.persistPath, all); err != nil {
		return err
	}
	// 先提交检查点再换空日志；中途崩溃重放旧日志也会得到同一最终状态。
	if err := writeAtomic(s.persistPath+".journal", "activities-journal-*.tmp", nil); err != nil {
		return err
	}
	s.journal = journalState{}
	return nil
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
	return writeAtomic(name, "activities-*.tmp", append(data, '\n'))
}

func writeAtomic(name, pattern string, data []byte) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, pattern)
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
	return replaceHistoryFile(temp.Name(), name)
}
