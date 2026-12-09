//go:build windows || darwin

package desktopapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/task"
)

// resumableBatchWriter 共用上传和下载的有界登记，不持有新的任务真相源。
// 已刷盘的前缀即使后续登记失败也可重试，所有真实字节仍由原执行器处理。
type resumableBatchWriter struct {
	app          *App
	core         *desktop.Client
	session      *account.Session
	batchID      string
	queued       []task.Task
	pending      []task.ResumableTaskInput
	pendingBytes int
	writeError   error
}

const batchEnvelopeBytes = len(`{"tasks":[]}`)

func (a *App) newResumableBatch(core *desktop.Client, session *account.Session, prefix string) *resumableBatchWriter {
	return &resumableBatchWriter{app: a, core: core, session: session,
		batchID: fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()), pendingBytes: batchEnvelopeBytes}
}

func (batch *resumableBatchWriter) add(kind task.Kind, intent task.ResumeIntent) error {
	if batch.writeError != nil {
		return batch.writeError
	}
	input := task.ResumableTaskInput{Kind: kind, BatchID: batch.batchID, Resume: intent}
	encoded, err := json.Marshal(input)
	if err != nil {
		return err
	}
	if batchEnvelopeBytes+len(encoded) > task.ResumableTaskBatchBytes {
		return fmt.Errorf("文件任务参数超过登记上限")
	}
	comma := 0
	if len(batch.pending) > 0 {
		comma = 1
	}
	if len(batch.pending) == task.ResumableTaskBatchLimit || batch.pendingBytes+comma+len(encoded) > task.ResumableTaskBatchBytes {
		if err := batch.flush(); err != nil {
			return err
		}
		comma = 0
	}
	batch.pending = append(batch.pending, input)
	batch.pendingBytes += comma + len(encoded)
	return nil
}

func (batch *resumableBatchWriter) flush() error {
	if batch.writeError != nil {
		return batch.writeError
	}
	if len(batch.pending) == 0 {
		return nil
	}
	if !batch.app.taskSessionCurrent(batch.session) {
		return staleProfileError()
	}
	created, err := batch.core.CreateResumableTasks(batch.app.ctx, batch.pending)
	if err != nil {
		// 回执丢失不能重复 POST 同一批任务；已经落盘但未获回执的记录仍在任务中心。
		batch.writeError = fmt.Errorf("登记传输任务失败，请到传输中心核对已登记的文件：%w", err)
		return batch.writeError
	}
	if len(created) != len(batch.pending) {
		batch.writeError = fmt.Errorf("任务登记回执不完整，请到传输中心核对")
		return batch.writeError
	}
	batch.queued = append(batch.queued, created...)
	batch.pending = batch.pending[:0]
	batch.pendingBytes = batchEnvelopeBytes
	return nil
}

// run 按批次顺序领取任务；每次都重查真实账号和任务状态，单条失败不吞后续任务。
func (batch *resumableBatchWriter) run(client *drive.Client, token string) error {
	var failures []error
	for _, created := range batch.queued {
		if !batch.app.taskSessionCurrent(batch.session) {
			return errors.Join(append(failures, staleProfileError())...)
		}
		process, err := task.InspectProcess(os.Getpid())
		if err != nil {
			return err
		}
		lease, err := batch.core.ClaimQueuedTask(batch.app.ctx, created.ID, process)
		if err != nil {
			var response *desktop.HTTPError
			if errors.As(err, &response) && (response.Code == "task_not_queued" || response.Code == "task_busy" || response.Code == "task_not_found") {
				continue
			}
			if errors.As(err, &response) && (response.Status == 401 || response.Status == 403) {
				return errors.Join(append(failures, err)...)
			}
			failures = append(failures, fmt.Errorf("%s：%w", created.FileName, err))
			continue
		}
		if err := batch.app.runResumableTask(batch.core, client, token, batch.session, lease); err != nil {
			failures = append(failures, fmt.Errorf("%s：%w", created.FileName, err))
		}
	}
	return errors.Join(failures...)
}

// uploadResumableSelection 多选文件只列举一次远端，准备失败逐项记录，其余文件照常登记。
func (a *App) uploadResumableSelection(core *desktop.Client, client *drive.Client, token, space, targetDir string, sources []string) error {
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	objects, err := client.Objects(a.ctx, token, space)
	if err != nil {
		return err
	}
	byPath := make(map[string]drive.Object, len(objects))
	versions := objectVersionMap(objects)
	for _, object := range objects {
		byPath[object.Path] = object
	}
	planned := make(map[string]bool, len(sources))
	seenSources := make(map[string]bool, len(sources))
	batch := a.newResumableBatch(core.WithAccountToken(token), session, "upload")
	var failures []error
	for _, source := range sources {
		identity := filepath.Clean(source)
		if seenSources[identity] {
			continue
		}
		seenSources[identity] = true
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		key := joinObjectKey(targetDir, filepath.Base(source))
		if planned[key] {
			key = conflictObjectKey(versions, key)
		}
		var current []drive.Object
		if object, exists := byPath[key]; exists {
			current = []drive.Object{object}
		}
		intent, err := a.prepareResumableUploadIntent(token, space, source, key, session, current)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s：%w", filepath.Base(source), err))
			continue
		}
		if err := batch.add(task.KindCloudUpload, intent); err != nil {
			failures = append(failures, err)
			break
		}
		planned[key], versions[key] = true, intent.ExpectedVersion
	}
	if err := batch.flush(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(append(failures, batch.run(client, token))...)
}
