package task

import "errors"

type ControlAction string

const (
	ControlPause  ControlAction = "pause"
	ControlCancel ControlAction = "cancel"
)

var ErrControlRequested = errors.New("已请求停止传输，正在等待执行器确认")
var ErrTaskNotQueued = errors.New("任务已暂停、取消或由其他入口接管")

func validControlAction(action ControlAction) bool {
	return action == "" || action == ControlPause || action == ControlCancel
}

func controlStatus(action ControlAction) Status {
	if action == ControlPause {
		return StatusPaused
	}
	return StatusCancelled
}

// RequestControl 只允许当前账号控制自己有完整恢复意图的云任务。
// 状态先标为暂停/取消中，但活执行器仍占有原领取权，不允许提前删任务或再次执行。
func (s *Store) RequestControl(id, owner string, action ControlAction) (Task, error) {
	if action != ControlPause && action != ControlCancel {
		return Task{}, ErrInvalidTask
	}
	return s.mutateResume(id, func(value Task, exists bool) (Task, error) {
		if !exists || owner == "" || value.OwnerID != owner || !value.VisibleTo(owner) {
			return Task{}, ErrTaskNotFound
		}
		if value.Resume == nil || value.Kind != KindCloudUpload && value.Kind != KindCloudDownload {
			return Task{}, ErrNotRetryable
		}
		if action == ControlCancel && value.Status == StatusCancelled {
			return value, nil
		}
		if action == ControlPause && value.Status == StatusPaused {
			return value, nil
		}
		if value.Status == StatusCompleted || value.Status == StatusRejected || value.Status == StatusCancelled {
			return Task{}, ErrInvalidTransition
		}
		if action == ControlPause && value.Status != StatusRunning && value.Status != StatusQueued && value.Status != StatusWaitingNetwork {
			return Task{}, ErrInvalidTransition
		}
		value.Status, value.Speed = controlStatus(action), 0
		if executionAlive(value) {
			value.ControlRequested = action
		} else {
			value.Execution, value.ControlRequested = nil, ""
		}
		value.Error, value.ErrorCode, value.SystemCode = "", "", ""
		return value, nil
	})
}
