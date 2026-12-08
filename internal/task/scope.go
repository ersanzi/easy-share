package task

// VisibleTo 将设备级局域网任务与账号级任务分开；旧云任务缺少归属时拒绝展示。
func (value Task) VisibleTo(owner string) bool {
	if value.Hidden {
		return false
	}
	if value.OwnerID != "" {
		return owner != "" && value.OwnerID == owner
	}
	return value.Kind == KindLANSend || value.Kind == KindLANReceive || value.Kind == ""
}

func (s *Store) ListFor(owner string) []Task {
	result := make([]Task, 0)
	for _, value := range s.List() {
		if value.VisibleTo(owner) {
			result = append(result, value.Public())
		}
	}
	return result
}

func (s *Store) DeleteFor(id, owner string) error {
	_, err := s.mutateTask(id, func(value Task, ok bool) (*Task, error) {
		if !ok || !value.VisibleTo(owner) {
			return nil, ErrTaskNotFound
		}
		if executionAlive(value) || s.lanExecutingLocked(id) {
			return nil, ErrTaskBusy
		}
		if value.Kind == KindCloudDownload && value.LocalPath != "" {
			value.Hidden = true
			return &value, nil
		}
		return nil, nil
	})
	return err
}

func (s *Store) ClearHistoryFor(owner string) error {
	return s.clearHistoryMatching(func(v Task) bool { return v.VisibleTo(owner) }, true)
}
