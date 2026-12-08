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

func (a *App) prepareResumableUpload(core *desktop.Client, token, space, source, key, batchID string, session *account.Session, objects []drive.Object) (task.Task, error) {
	intent, err := a.prepareResumableUploadIntent(token, space, source, key, session, objects)
	if err != nil {
		return task.Task{}, err
	}
	return core.WithAccountToken(token).CreateResumableTask(a.ctx, task.KindCloudUpload, batchID, intent)
}

// prepareResumableUploadIntent 单条与文件夹共用真实指纹、目标版本和会话校验。
func (a *App) prepareResumableUploadIntent(token, space, source, key string, session *account.Session, objects []drive.Object) (task.ResumeIntent, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return task.ResumeIntent{}, err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return task.ResumeIntent{}, err
	}
	fingerprint, err := task.Fingerprint(a.ctx, source)
	if err != nil {
		return task.ResumeIntent{}, err
	}
	if !fingerprint.Exists {
		return task.ResumeIntent{}, os.ErrNotExist
	}
	version := int64(0)
	for _, object := range objects {
		if object.Path == key {
			if object.Directory {
				return task.ResumeIntent{}, fmt.Errorf("目标是目录")
			}
			version = object.VersionId.Int64()
			break
		}
	}
	intent := task.ResumeIntent{Schema: 1, Space: space, ObjectKey: key, SourcePath: source, Source: fingerprint, ExpectedVersion: version}
	if err := intent.Validate(task.KindCloudUpload, fingerprint.Size); err != nil {
		return task.ResumeIntent{}, err
	}
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return task.ResumeIntent{}, staleProfileError()
	}
	return intent, nil
}

// uploadResumableFolder 先登记整批文件再执行；第一个文件失败不会吞掉后面的待传意图。
func (a *App) uploadResumableFolder(core *desktop.Client, client *drive.Client, token, space, dir, baseDir string, files []string) error {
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
	batchID := fmt.Sprintf("folder-%d", time.Now().UnixNano())
	queued := make([]task.Task, 0, len(files))
	pending := make([]task.ResumableTaskInput, 0, task.ResumableTaskBatchLimit)
	// 包装体和逗号也计入 1MiB，长路径无需让用户选择批大小。
	const envelopeBytes = len(`{"tasks":[]}`)
	pendingBytes := envelopeBytes
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		created, err := core.WithAccountToken(token).CreateResumableTasks(a.ctx, pending)
		if err != nil {
			return err
		}
		queued = append(queued, created...)
		pending = pending[:0]
		pendingBytes = envelopeBytes
		return nil
	}
	// 当前文件准备失败也登记此前已准备的有效前缀，保持逐条登记的可重试语义。
	failPreparation := func(err error) error { return errors.Join(err, flush()) }
	folderName := filepath.Base(dir)
	for _, source := range files {
		rel, relErr := filepath.Rel(dir, source)
		if relErr != nil {
			return failPreparation(relErr)
		}
		key := joinObjectKey(baseDir, folderName+"/"+filepath.ToSlash(rel))
		intent, createErr := a.prepareResumableUploadIntent(token, space, source, key, session, objects)
		if createErr != nil {
			return failPreparation(createErr)
		}
		input := task.ResumableTaskInput{Kind: task.KindCloudUpload, BatchID: batchID, Resume: intent}
		encoded, encodeErr := json.Marshal(input)
		if encodeErr != nil {
			return failPreparation(encodeErr)
		}
		if envelopeBytes+len(encoded) > task.ResumableTaskBatchBytes {
			return failPreparation(fmt.Errorf("文件任务参数超过登记上限"))
		}
		comma := 0
		if len(pending) > 0 {
			comma = 1
		}
		if len(pending) == task.ResumableTaskBatchLimit || pendingBytes+comma+len(encoded) > task.ResumableTaskBatchBytes {
			if err := flush(); err != nil {
				return err
			}
			comma = 0
		}
		pending = append(pending, input)
		pendingBytes += comma + len(encoded)
		if len(pending) == task.ResumableTaskBatchLimit {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	var failures []error
	for _, created := range queued {
		if !a.taskSessionCurrent(session) {
			return errors.Join(append(failures, staleProfileError())...)
		}
		lease, claimErr := claimResume(a.ctx, core.WithAccountToken(token), created.ID)
		if claimErr != nil {
			failures = append(failures, claimErr)
			continue
		}
		if runErr := a.runResumableTask(core.WithAccountToken(token), client, token, session, lease); runErr != nil {
			failures = append(failures, runErr)
		}
	}
	return errors.Join(failures...)
}
