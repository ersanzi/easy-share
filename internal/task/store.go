package task

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Store struct {
	mutex         sync.RWMutex
	persistMutex  sync.Mutex
	tasks         map[string]Task
	persistPath   string
	journal       journalState
	persistError  error
	lanExecutions map[string]struct{}
}

func NewStore() *Store {
	return &Store{tasks: make(map[string]Task), lanExecutions: make(map[string]struct{})}
}

func (s *Store) Create(value Task) (Task, error) {
	return s.create(value, false)
}

// CreateLANExecution 在同一事务内登记任务和实际执行占用，没有注册前删除窗口。
func (s *Store) CreateLANExecution(value Task) (Task, error) {
	if !lanActive(value) {
		return Task{}, ErrInvalidTask
	}
	return s.create(value, true)
}
func (s *Store) create(value Task, lanExecution bool) (Task, error) {
	if value.Resume != nil || value.Execution != nil || value.ControlRequested != "" {
		return Task{}, ErrManagedTask
	}
	if !validStatus(value.Status) || !validDirection(value.Direction) || !validKind(value.Kind) {
		return Task{}, ErrInvalidTask
	}
	if !validProgress(value) {
		return Task{}, ErrInvalidProgress
	}
	if value.ID == "" {
		id, err := newID()
		if err != nil {
			return Task{}, err
		}
		value.ID = id
	}
	now := time.Now().UTC()
	if value.CreatedAt.IsZero() {
		value.CreatedAt = now
	}
	if value.UpdatedAt.IsZero() {
		value.UpdatedAt = now
	}

	return s.mutateTaskWithLAN(value.ID, func(_ Task, exists bool) (*Task, error) {
		if exists {
			return nil, fmt.Errorf("task %q already exists", value.ID)
		}
		return &value, nil
	}, lanExecution)
}

func (s *Store) Get(id string) (Task, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	value, ok := s.tasks[id]
	return s.taskViewLocked(value), ok
}

func (s *Store) Delete(id string) error {
	_, err := s.mutateTask(id, func(v Task, ok bool) (*Task, error) {
		if !ok {
			return nil, ErrTaskNotFound
		}
		if executionAlive(v) || s.lanExecutingLocked(id) {
			return nil, ErrTaskBusy
		}
		return nil, nil
	})
	return err
}

func (s *Store) List() []Task {
	s.mutex.RLock()
	values := make([]Task, 0, len(s.tasks))
	for _, value := range s.tasks {
		values = append(values, s.taskViewLocked(value))
	}
	s.mutex.RUnlock()
	sort.Slice(values, func(left, right int) bool {
		if values[left].CreatedAt.Equal(values[right].CreatedAt) {
			return values[left].ID < values[right].ID
		}
		return values[left].CreatedAt.Before(values[right].CreatedAt)
	})
	return values
}

func (s *Store) Update(id string, update func(*Task) error) (Task, error) {
	return s.mutateTask(id, func(current Task, ok bool) (*Task, error) {
		if !ok {
			return nil, ErrTaskNotFound
		}
		if current.Resume != nil {
			return nil, ErrManagedTask
		}
		next := current
		if err := update(&next); err != nil {
			return nil, err
		}
		if next.ID != current.ID {
			return nil, ErrImmutableID
		}
		if next.Resume != nil || next.Execution != nil || next.Attempt != current.Attempt || next.Hidden != current.Hidden || next.OwnerID != current.OwnerID || next.CreatedAt != current.CreatedAt || next.TotalBytes != current.TotalBytes || next.Direction != current.Direction || next.FileName != current.FileName || next.LocalPath != current.LocalPath || next.Peer != current.Peer || next.Kind != current.Kind {
			return nil, ErrImmutableField
		}
		if next.ControlRequested != current.ControlRequested || next.Controllable != current.Controllable {
			return nil, ErrImmutableField
		}
		if !validTransition(current.Status, next.Status) {
			return nil, ErrInvalidTransition
		}
		if !validProgress(next) {
			return nil, ErrInvalidProgress
		}
		if next.TransferredBytes < current.TransferredBytes {
			return nil, ErrInvalidProgress
		}
		next.UpdatedAt = time.Now().UTC()
		return &next, nil
	})
}

func newID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate task ID: %w", err)
	}
	return hex.EncodeToString(value), nil
}
