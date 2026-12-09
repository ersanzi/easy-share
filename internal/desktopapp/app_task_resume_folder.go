//go:build windows || darwin

package desktopapp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	batch := a.newResumableBatch(core.WithAccountToken(token), session, "folder")
	byPath := make(map[string]drive.Object, len(objects))
	for _, object := range objects {
		byPath[object.Path] = object
	}
	var failures []error
	folderName := filepath.Base(dir)
	for _, source := range files {
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		rel, relErr := filepath.Rel(dir, source)
		if relErr != nil {
			failures = append(failures, relErr)
			continue
		}
		key := joinObjectKey(baseDir, folderName+"/"+filepath.ToSlash(rel))
		var current []drive.Object
		if object, exists := byPath[key]; exists {
			current = []drive.Object{object}
		}
		intent, createErr := a.prepareResumableUploadIntent(token, space, source, key, session, current)
		if createErr != nil {
			failures = append(failures, fmt.Errorf("%s：%w", filepath.Base(source), createErr))
			continue
		}
		if err := batch.add(task.KindCloudUpload, intent); err != nil {
			failures = append(failures, err)
			break
		}
	}
	if err := batch.flush(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(append(failures, batch.run(client, token))...)
}
