package task

import "fmt"

// 所有变更固定先取持久化锁再取状态锁，刷盘成功后才发布内存状态。
func (s *Store) mutateTask(id string, change func(Task, bool) (*Task, error)) (Task, error) {
	return s.mutateTaskWithLAN(id, change, false)
}
func (s *Store) mutateTaskWithLAN(id string, change func(Task, bool) (*Task, error), registerLAN bool) (Task, error) {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	current, exists := s.tasks[id]
	next, err := change(cloneTask(current), exists)
	if err != nil {
		return Task{}, err
	}
	if err = s.commitChangesLocked(map[string]*Task{id: next}); err != nil {
		return Task{}, err
	}
	if registerLAN {
		s.lanExecutions[id] = struct{}{}
	}
	if next == nil {
		return Task{}, nil
	}
	return s.taskViewLocked(*next), nil
}

// 调用方持有两把写锁；nil 表示删除。纯内存存储不复制全量历史。
func (s *Store) commitChangesLocked(changes map[string]*Task) error {
	if len(changes) == 0 {
		return nil
	}
	if s.persistPath != "" {
		all := make([]Task, 0, len(s.tasks)+len(changes))
		for id, v := range s.tasks {
			if _, changed := changes[id]; !changed {
				all = append(all, v)
			}
		}
		for _, v := range changes {
			if v != nil {
				all = append(all, *v)
			}
		}
		if err := writeHistory(s.persistPath, all); err != nil {
			return fmt.Errorf("持久化任务失败：%w", err)
		}
	}
	for id, v := range changes {
		if v == nil {
			delete(s.tasks, id)
			delete(s.lanExecutions, id)
		} else {
			s.tasks[id] = cloneTask(*v)
		}
	}
	return nil
}

func (s *Store) clearHistoryMatching(match func(Task) bool, protectDownloads bool) error {
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	changes := make(map[string]*Task)
	for id, v := range s.tasks {
		live := s.lanExecutingLocked(id)
		stoppedLAN := (v.Kind == KindLANSend || v.Kind == KindLANReceive) && !live && (lanActive(v) || v.Status == StatusInterrupted)
		if (terminal(v.Status) || stoppedLAN) && match(v) && !live && !executionAlive(v) {
			if protectDownloads && v.Kind == KindCloudDownload && v.LocalPath != "" {
				v.Hidden = true
				changes[id] = &v
			} else {
				changes[id] = nil
			}
		}
	}
	return s.commitChangesLocked(changes)
}
