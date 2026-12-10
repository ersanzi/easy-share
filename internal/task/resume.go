package task

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

var (
	ErrManagedTask   = errors.New("恢复任务必须通过领取接口更新")
	ErrTaskBusy      = errors.New("任务仍在执行，请等待当前执行结束")
	ErrNotRetryable  = errors.New("任务没有可恢复信息，请重新选择文件发起传输")
	ErrStaleAttempt  = errors.New("任务执行轮次已失效")
	ErrSourceChanged = errors.New("源文件已变化，请重新选择文件上传")
	ErrTargetChanged = errors.New("目标文件已变化，请重新选择下载位置")
)

// FileFingerprint 使用整文件摘要；仅比较长度和修改时间会漏掉原位替换。
type FileFingerprint struct {
	Exists     bool   `json:"exists"`
	Size       int64  `json:"size"`
	ModifiedNS int64  `json:"modifiedNs"`
	SHA256     string `json:"sha256,omitempty"`
	MD5        string `json:"md5,omitempty"`
}

type RemoteFingerprint struct {
	FileID   int64  `json:"fileId"`
	Version  int64  `json:"version"`
	Size     int64  `json:"size"`
	MD5      string `json:"md5,omitempty"`
	Modified string `json:"modified,omitempty"`
}

// ResumeIntent 是原有 drive 执行器的输入，不能携带账号声明、令牌或对象存储地址。
type ResumeIntent struct {
	Schema          int               `json:"schema"`
	Space           string            `json:"space"`
	ObjectKey       string            `json:"objectKey"`
	SourcePath      string            `json:"sourcePath,omitempty"`
	Source          FileFingerprint   `json:"source"`
	ExpectedVersion int64             `json:"expectedVersion"`
	Remote          RemoteFingerprint `json:"remote"`
	TargetPath      string            `json:"targetPath,omitempty"`
	TargetParent    string            `json:"targetParent,omitempty"`
	Target          FileFingerprint   `json:"target"`
}

// ResumableTaskInput 只含执行意图，账号归属必须由 Core 实时鉴权派生。
type ResumableTaskInput struct {
	Kind    Kind         `json:"kind"`
	BatchID string       `json:"batchId"`
	Resume  ResumeIntent `json:"resumeIntent"`
}

type ResumableTaskBatch struct {
	Tasks []ResumableTaskInput `json:"tasks"`
}

const ResumableTaskBatchLimit = 256
const ResumableTaskBatchBytes = 1 << 20

// ProcessIdentity 同时绑定 PID 和进程创建时刻，PID 复用不会阻止旧任务恢复。
type ProcessIdentity struct {
	PID     int    `json:"pid"`
	Started string `json:"started"`
}

type Execution struct {
	Token   string          `json:"token"`
	Process ProcessIdentity `json:"process"`
}

type AttemptLease struct {
	Task  Task   `json:"task"`
	Token string `json:"attemptToken"`
}

type AttemptUpdate struct {
	Token            string  `json:"attemptToken"`
	TransferredBytes int64   `json:"transferredBytes"`
	Speed            float64 `json:"speed"`
	Status           Status  `json:"status"`
	Error            string  `json:"error,omitempty"`
	ErrorCode        string  `json:"errorCode,omitempty"`
	SystemCode       string  `json:"systemCode,omitempty"`
}

func Fingerprint(ctx context.Context, name string) (FileFingerprint, error) {
	f, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return FileFingerprint{}, nil
	}
	if err != nil {
		return FileFingerprint{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return FileFingerprint{}, err
	}
	if !before.Mode().IsRegular() {
		return FileFingerprint{}, fmt.Errorf("不是普通文件：%s", name)
	}
	sha, md := sha256.New(), md5.New()
	reader := &contextReader{ctx: ctx, reader: f}
	n, err := io.Copy(io.MultiWriter(sha, md), reader)
	if err != nil {
		return FileFingerprint{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return FileFingerprint{}, err
	}
	current, err := os.Stat(name)
	if err != nil {
		return FileFingerprint{}, err
	}
	if n != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(after, current) {
		return FileFingerprint{}, ErrSourceChanged
	}
	return FileFingerprint{Exists: true, Size: n, ModifiedNS: before.ModTime().UnixNano(), SHA256: hex.EncodeToString(sha.Sum(nil)), MD5: hex.EncodeToString(md.Sum(nil))}, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (r ResumeIntent) Validate(kind Kind, total int64) error {
	if r.Schema != 1 || r.Space == "" || strings.TrimSpace(r.Space) != r.Space || strings.ContainsAny(r.Space, "/\\\x00") || r.ObjectKey == "" || strings.ContainsAny(r.ObjectKey, "\\\x00") || path.IsAbs(r.ObjectKey) || path.Clean(r.ObjectKey) != r.ObjectKey || r.ObjectKey == ".." || strings.HasPrefix(r.ObjectKey, "../") || strings.HasSuffix(r.ObjectKey, "/") {
		return ErrInvalidTask
	}
	switch kind {
	case KindCloudUpload:
		if !filepath.IsAbs(r.SourcePath) || !r.Source.Exists || r.Source.Size != total || !validDigest(r.Source.SHA256, 32) || !validDigest(r.Source.MD5, 16) || r.ExpectedVersion < 0 || r.TargetPath != "" {
			return ErrInvalidTask
		}
	case KindCloudDownload:
		if !filepath.IsAbs(r.TargetPath) || !filepath.IsAbs(r.TargetParent) || r.SourcePath != "" || r.Remote.Size != total || total < 0 || r.Remote.Version < 0 || (r.Remote.MD5 != "" && !validDigest(r.Remote.MD5, 16)) || (r.Target.Exists && !validDigest(r.Target.SHA256, 32)) {
			return ErrInvalidTask
		}
	default:
		return ErrInvalidTask
	}
	return nil
}
func validDigest(v string, size int) bool {
	b, err := hex.DecodeString(v)
	return err == nil && len(b) == size
}

func (r ResumeIntent) CheckLocal(ctx context.Context, kind Kind) error {
	if kind == KindCloudUpload {
		fp, err := Fingerprint(ctx, r.SourcePath)
		if err != nil {
			return fmt.Errorf("检查上传源文件：%w", err)
		}
		if fp != r.Source {
			return ErrSourceChanged
		}
		return nil
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(r.TargetPath))
	if err != nil {
		return err
	}
	if parent != r.TargetParent {
		return ErrTargetChanged
	}
	fp, err := Fingerprint(ctx, r.TargetPath)
	if err != nil {
		return fmt.Errorf("检查下载目标：%w", err)
	}
	if fp != r.Target {
		return ErrTargetChanged
	}
	return nil
}

func executionAlive(value Task) bool {
	if value.Execution == nil {
		return false
	}
	current, err := InspectProcess(value.Execution.Process.PID)
	// 读取失败可能是进程权限不足；除确定不存在外，不能冒险让两个执行者并发。
	return (err != nil && !errors.Is(err, os.ErrNotExist)) || (err == nil && current == value.Execution.Process)
}

func cloneTask(value Task) Task {
	if value.Resume != nil {
		r := *value.Resume
		value.Resume = &r
	}
	if value.Execution != nil {
		e := *value.Execution
		value.Execution = &e
	}
	return value
}
func taskView(value Task) Task {
	value = cloneTask(value)
	alive := executionAlive(value)
	if !alive && value.ControlRequested != "" {
		value.Status, value.ControlRequested = controlStatus(value.ControlRequested), ""
	}
	value.Controllable = !value.Hidden && value.Resume != nil && value.OwnerID != "" &&
		(value.Kind == KindCloudUpload || value.Kind == KindCloudDownload) &&
		(value.Status == StatusRunning || value.Status == StatusQueued || value.Status == StatusPaused ||
			value.Status == StatusWaitingNetwork || value.Status == StatusInterrupted || value.Status == StatusFailed)
	if value.Resume != nil && value.Status == StatusRunning && !alive {
		value.Status = StatusInterrupted
		value.Speed = 0
		value.ErrorCode = "TASK_INTERRUPTED"
		value.Error = "传输已中断，可以重试"
	}
	value.Execution = nil
	value.Retryable = false
	value.RetryMode = ""
	value.RetryReason = ""
	if value.Resume == nil {
		if value.Kind == KindCloudUpload || value.Kind == KindCloudDownload {
			value.RetryReason = "旧任务没有恢复信息，请重新发起传输"
		}
		return value
	}
	value.RetryMode = "resume_or_restart"
	value.Retryable = !value.Hidden && !alive && (value.Status == StatusInterrupted || value.Status == StatusFailed || value.Status == StatusQueued || value.Status == StatusWaitingNetwork || value.Status == StatusPaused)
	if value.Kind == KindCloudDownload && value.ErrorCode == "TASK_REMOTE_CHANGED" {
		value.Retryable = false
		value.RetryReason = "云端文件身份或版本已变化，请重新发起下载"
	}
	if !value.Retryable && alive {
		value.RetryReason = "正在传输"
	}
	return value
}

// Public 隐藏仅执行器需要的源路径和输入详情；事件及任务列表不暴露领取凭据。
func (value Task) Public() Task {
	value = cloneTask(value)
	value.Resume = nil
	value.Execution = nil
	return value
}

// mutateResume 串行持久化后再提交内存状态。写盘失败不得声称已登记或已领取。
func (s *Store) mutateResume(id string, change func(Task, bool) (Task, error)) (Task, error) {
	value, err := s.mutateTask(id, func(current Task, exists bool) (*Task, error) {
		next, err := change(current, exists)
		if err != nil {
			return nil, err
		}
		next.UpdatedAt = time.Now().UTC()
		return &next, nil
	})
	if err != nil {
		return Task{}, err
	}
	return taskView(value), nil
}

func (s *Store) CreateResumable(value Task) (Task, error) {
	values, err := s.CreateResumableMany([]Task{value})
	if err != nil {
		return Task{}, err
	}
	return values[0], nil
}

// CreateResumableMany 全量验证、复制后只写一条事务日志；刷盘成功前没有部分任务可见。
func (s *Store) CreateResumableMany(input []Task) ([]Task, error) {
	if len(input) == 0 || len(input) > ResumableTaskBatchLimit {
		return nil, ErrInvalidTask
	}
	values := make([]Task, len(input))
	ids := make(map[string]struct{}, len(input))
	now := time.Now().UTC()
	for i, original := range input {
		value := cloneTask(original)
		if value.OwnerID == "" || value.OwnerID != input[0].OwnerID || value.Resume == nil || value.TotalBytes < 0 {
			return nil, ErrInvalidTask
		}
		if err := value.Resume.Validate(value.Kind, value.TotalBytes); err != nil {
			return nil, err
		}
		if value.Kind == KindCloudDownload && value.LocalPath != value.Resume.TargetPath {
			return nil, ErrInvalidTask
		}
		id, err := newID()
		if err != nil {
			return nil, err
		}
		if _, duplicate := ids[id]; duplicate {
			return nil, ErrInvalidTask
		}
		ids[id] = struct{}{}
		value.ID, value.CreatedAt, value.UpdatedAt = id, now, now
		value.Status, value.TransferredBytes, value.Speed = StatusQueued, 0, 0
		value.Execution, value.Attempt, value.Hidden = nil, 0, false
		value.ControlRequested, value.Controllable = "", false
		values[i] = value
	}
	s.persistMutex.Lock()
	defer s.persistMutex.Unlock()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	changes := make(map[string]*Task, len(values))
	for i := range values {
		if _, exists := s.tasks[values[i].ID]; exists {
			return nil, ErrInvalidTask
		}
		changes[values[i].ID] = &values[i]
	}
	if err := s.commitChangesLocked(changes); err != nil {
		return nil, err
	}
	for i, value := range values {
		values[i] = taskView(value)
	}
	return values, nil
}

func (s *Store) BeginAttempt(id, owner string, process ProcessIdentity) (AttemptLease, error) {
	return s.beginAttempt(id, owner, process, false)
}

// BeginQueuedAttempt 给自动批次使用，绝不自动恢复用户已暂停的任务。
func (s *Store) BeginQueuedAttempt(id, owner string, process ProcessIdentity) (AttemptLease, error) {
	return s.beginAttempt(id, owner, process, true)
}

func (s *Store) beginAttempt(id, owner string, process ProcessIdentity, automatic bool) (AttemptLease, error) {
	actual, err := InspectProcess(process.PID)
	if err != nil || actual != process {
		return AttemptLease{}, ErrInvalidTask
	}
	nonce, err := newID()
	if err != nil {
		return AttemptLease{}, err
	}
	value, err := s.mutateResume(id, func(v Task, ok bool) (Task, error) {
		if !ok || owner == "" || !v.VisibleTo(owner) || v.OwnerID != owner {
			return Task{}, ErrTaskNotFound
		}
		if executionAlive(v) {
			return Task{}, ErrTaskBusy
		}
		if automatic && (v.Status != StatusQueued || v.ControlRequested != "") {
			return Task{}, ErrTaskNotQueued
		}
		if !taskView(v).Retryable {
			return Task{}, ErrNotRetryable
		}
		// 同一路径的上传、同一下载目标也只能有一个任务执行，避免两次独立点击互相覆盖。
		for key, other := range s.tasks {
			if key != id && executionAlive(other) && sameDestination(v, other) {
				return Task{}, ErrTaskBusy
			}
		}
		v.Attempt++
		v.Status = StatusRunning
		v.Speed = 0
		v.TransferredBytes = 0
		v.Error = ""
		v.ErrorCode = ""
		v.SystemCode = ""
		v.ControlRequested = ""
		v.Execution = &Execution{Token: nonce, Process: process}
		return v, nil
	})
	if err != nil {
		return AttemptLease{}, err
	}
	return AttemptLease{Task: value, Token: nonce}, nil
}
func sameDestination(a, b Task) bool {
	if a.Resume == nil || b.Resume == nil || a.Kind != b.Kind {
		return false
	}
	if a.Kind == KindCloudDownload {
		return strings.EqualFold(norm.NFC.String(a.Resume.TargetPath), norm.NFC.String(b.Resume.TargetPath))
	}
	return a.OwnerID == b.OwnerID && a.Resume.Space == b.Resume.Space && a.Resume.ObjectKey == b.Resume.ObjectKey
}

func (s *Store) UpdateAttempt(id, owner string, input AttemptUpdate) (Task, error) {
	return s.mutateResume(id, func(v Task, ok bool) (Task, error) {
		if !ok || owner == "" || !v.VisibleTo(owner) || v.OwnerID != owner {
			return Task{}, ErrTaskNotFound
		}
		if v.Resume == nil || v.Execution == nil || v.Execution.Token != input.Token || input.Token == "" || v.Status != StatusRunning && v.ControlRequested == "" {
			return Task{}, ErrStaleAttempt
		}
		if input.Status != StatusRunning && input.Status != StatusCompleted && input.Status != StatusFailed && input.Status != StatusInterrupted {
			return Task{}, ErrInvalidTransition
		}
		if input.Status == StatusRunning && v.ControlRequested != "" {
			return Task{}, ErrControlRequested
		}
		if input.TransferredBytes < v.TransferredBytes {
			return Task{}, ErrInvalidProgress
		}
		v.TransferredBytes = input.TransferredBytes
		v.Speed = input.Speed
		v.Status = input.Status
		v.Error = input.Error
		v.ErrorCode = input.ErrorCode
		v.SystemCode = input.SystemCode
		// 已完整提交并核验的完成回执优先；停止造成的失败按用户请求确认，不伪装网络故障。
		if v.ControlRequested != "" && input.Status != StatusCompleted {
			v.Status = controlStatus(v.ControlRequested)
			v.Error, v.ErrorCode, v.SystemCode = "", "", ""
		}
		if !validProgress(v) {
			return Task{}, ErrInvalidProgress
		}
		if input.Status != StatusRunning {
			v.Execution = nil
			v.ControlRequested = ""
			v.Speed = 0
		}
		return v, nil
	})
}

// AbandonAttempt 领取凭据只能放弃自己这轮执行，不能读取任务或改变账号/字节/路径。
// 撤权或登出后不能再鉴权写进度，仍允许执行器用一次性凭据释放占用。
func (s *Store) AbandonAttempt(id, token string) error {
	_, err := s.mutateResume(id, func(v Task, ok bool) (Task, error) {
		if !ok || v.Execution == nil || token == "" || v.Execution.Token != token {
			return Task{}, ErrStaleAttempt
		}
		v.Execution = nil
		v.Status = StatusInterrupted
		if v.ControlRequested != "" {
			v.Status = controlStatus(v.ControlRequested)
			v.ControlRequested = ""
			v.Error, v.ErrorCode, v.SystemCode = "", "", ""
			v.Speed = 0
			return v, nil
		}
		v.Speed = 0
		v.ErrorCode = "TASK_INTERRUPTED"
		v.Error = "传输已中断，请确认账号和网络后重试"
		return v, nil
	})
	return err
}

// RetargetUpload 只允许当前执行轮次把冲突上传改为新建副本；先持久化再签发上传。
func (s *Store) RetargetUpload(id, owner, token, key string) (Task, error) {
	return s.mutateResume(id, func(v Task, ok bool) (Task, error) {
		if !ok || owner == "" || v.OwnerID != owner || !v.VisibleTo(owner) {
			return Task{}, ErrTaskNotFound
		}
		if v.Kind != KindCloudUpload || v.Resume == nil || v.Execution == nil || v.Execution.Token != token || token == "" || v.Status != StatusRunning {
			return Task{}, ErrStaleAttempt
		}
		v.Resume.ObjectKey = key
		v.Resume.ExpectedVersion = 0
		if err := v.Resume.Validate(v.Kind, v.TotalBytes); err != nil {
			return Task{}, err
		}
		for otherID, other := range s.tasks {
			if otherID != id && executionAlive(other) && sameDestination(v, other) {
				return Task{}, ErrTaskBusy
			}
		}
		return v, nil
	})
}
