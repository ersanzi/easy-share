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
	mutex        sync.RWMutex
	persistMutex sync.Mutex
	tasks        map[string]Task
	persistPath  string
}

func NewStore() *Store {
	return &Store{tasks: make(map[string]Task)}
}

func (s *Store) Create(value Task) (Task, error) {
	if value.Resume != nil || value.Execution != nil {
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

	s.mutex.Lock()
	if _, exists := s.tasks[value.ID]; exists {
		s.mutex.Unlock()
		return Task{}, fmt.Errorf("task %q already exists", value.ID)
	}
	s.tasks[value.ID] = value
	s.mutex.Unlock()
	s.persist()
	return value, nil
}

func (s *Store) Get(id string) (Task, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	value, ok := s.tasks[id]
	return taskView(value), ok
}

func (s *Store) Delete(id string) error {
	s.mutex.Lock()
	if _, ok := s.tasks[id]; !ok {
		s.mutex.Unlock()
		return ErrTaskNotFound
	}
	if executionAlive(s.tasks[id]) {
		s.mutex.Unlock()
		return ErrTaskBusy
	}
	delete(s.tasks, id)
	s.mutex.Unlock()
	s.persist()
	return nil
}

func (s *Store) List() []Task {
	s.mutex.RLock()
	values := make([]Task, 0, len(s.tasks))
	for _, value := range s.tasks {
		values = append(values, taskView(value))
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
	s.mutex.Lock()

	current, ok := s.tasks[id]
	if !ok {
		s.mutex.Unlock()
		return Task{}, ErrTaskNotFound
	}
	if current.Resume != nil {
		s.mutex.Unlock()
		return Task{}, ErrManagedTask
	}
	next := current
	if err := update(&next); err != nil {
		s.mutex.Unlock()
		return Task{}, err
	}
	if next.ID != current.ID {
		s.mutex.Unlock()
		return Task{}, ErrImmutableID
	}
	if next.Resume != nil || next.Execution != nil || next.Attempt != current.Attempt || next.Hidden != current.Hidden || next.OwnerID != current.OwnerID || next.CreatedAt != current.CreatedAt || next.TotalBytes != current.TotalBytes || next.Direction != current.Direction || next.FileName != current.FileName || next.LocalPath != current.LocalPath || next.Peer != current.Peer || next.Kind != current.Kind {
		s.mutex.Unlock()
		return Task{}, ErrImmutableField
	}
	if !validTransition(current.Status, next.Status) {
		s.mutex.Unlock()
		return Task{}, ErrInvalidTransition
	}
	if !validProgress(next) {
		s.mutex.Unlock()
		return Task{}, ErrInvalidProgress
	}
	if next.TransferredBytes < current.TransferredBytes {
		s.mutex.Unlock()
		return Task{}, ErrInvalidProgress
	}
	next.UpdatedAt = time.Now().UTC()
	s.tasks[id] = next
	s.mutex.Unlock()
	s.persist()
	return next, nil
}

func newID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate task ID: %w", err)
	}
	return hex.EncodeToString(value), nil
}
