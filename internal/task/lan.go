package task

import "time"

func lanActive(v Task) bool {
	return (v.Kind == KindLANSend || v.Kind == KindLANReceive) && (v.Status == StatusPending || v.Status == StatusAccepted || v.Status == StatusRunning)
}

func (s *Store) lanExecutingLocked(id string) bool { _, ok := s.lanExecutions[id]; return ok }

// 公开视图按真实执行事实显示停止，不改变最后成功持久化的原始状态。
func (s *Store) taskViewLocked(value Task) Task {
	view := taskView(value)
	if lanActive(value) && !s.lanExecutingLocked(value.ID) {
		view.Status, view.Speed = StatusInterrupted, 0
		view.ErrorCode = "TASK_INTERRUPTED"
		view.Error = "局域网传输已停止，请重新发送"
	}
	return view
}

// EndLANExecution 是瞬态执行事实，与磁盘状态无关；释放失败状态任务不需重启。
func (s *Store) EndLANExecution(id string) {
	s.mutex.Lock()
	delete(s.lanExecutions, id)
	s.mutex.Unlock()
}

// CompleteLANReceive 仅供接收执行器提交落盘结果；公共更新仍不能改路径。
func (s *Store) CompleteLANReceive(id, destination string) (Task, error) {
	return s.mutateTask(id, func(v Task, ok bool) (*Task, error) {
		if !ok {
			return nil, ErrTaskNotFound
		}
		if v.Kind != KindLANReceive || v.Status != StatusRunning || destination == "" {
			return nil, ErrInvalidTransition
		}
		v.Status, v.LocalPath, v.TransferredBytes, v.Speed = StatusCompleted, destination, v.TotalBytes, 0
		v.UpdatedAt = time.Now().UTC()
		return &v, nil
	})
}
