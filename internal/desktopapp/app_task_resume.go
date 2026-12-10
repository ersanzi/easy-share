//go:build windows || darwin

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/driveerr"
	"easyshare/internal/task"
)

// RetryTask 只接收任务 ID，账号、路径和版本全部取服务端持久化意图。
func (a *App) RetryTask(id string) error {
	core, session, err := a.taskClient()
	if err != nil {
		return err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	lease, err := claimResume(a.ctx, core, id)
	if err != nil {
		return err
	}
	go func() { _ = a.runResumableTask(core, client, token, session, lease) }()
	return nil
}

// PauseTask/CancelTask 只传任务身份与用户意图，路径和账号始终由 Core 确认。
func (a *App) PauseTask(id string) error  { return a.controlCloudTask(id, task.ControlPause) }
func (a *App) CancelTask(id string) error { return a.controlCloudTask(id, task.ControlCancel) }

func (a *App) controlCloudTask(id string, action task.ControlAction) error {
	core, session, err := a.taskClient()
	if err != nil {
		return err
	}
	if session == nil || !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	return core.ControlTask(a.ctx, id, action)
}

func claimResume(ctx context.Context, core *desktop.Client, id string) (task.AttemptLease, error) {
	process, err := task.InspectProcess(os.Getpid())
	if err != nil {
		return task.AttemptLease{}, err
	}
	return core.ClaimTaskRetry(ctx, id, process)
}

// uploadResumableFile 由现有单文件/目录遍历调用，每个真实文件保存独立字节任务。
func (a *App) uploadResumableFile(core *desktop.Client, client *drive.Client, token, space, source, key, batchID string) error {
	_, err := a.uploadResumableFileTracked(core, client, token, space, source, key, batchID)
	return err
}

// 返回值说明是否进入登记阶段；回执丢失时也要保留插件源，避免删掉已登记任务的正文。
func (a *App) uploadResumableFileTracked(core *desktop.Client, client *drive.Client, token, space, source, key, batchID string) (bool, error) {
	a.accountMu.RLock()
	session := a.accountSession
	a.accountMu.RUnlock()
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return false, staleProfileError()
	}
	objects, err := client.Objects(a.ctx, token, space)
	if err != nil {
		return false, err
	}
	created, err := a.prepareResumableUpload(core, token, space, source, key, batchID, session, objects)
	if err != nil {
		return true, err
	}
	lease, err := claimResume(a.ctx, core.WithAccountToken(token), created.ID)
	if err != nil {
		return true, err
	}
	return true, a.runResumableTask(core.WithAccountToken(token), client, token, session, lease)
}

// startResumableDownload 创建稳定任务，之后只复用同一意图下已核验的下载片段。
func (a *App) startResumableDownload(space, key, dir, name string) error {
	return a.startResumableDownloadWithOpen(space, key, dir, name, false)
}

// 搜索的“打开”动作先完成同一持久下载，再按当前账号归属打开本地文件。
func (a *App) startResumableDownloadWithOpen(space, key, dir, name string, openWhenReady bool) error {
	core, session, err := a.taskClient()
	if err != nil {
		return err
	}
	client, token, err := a.driveClient()
	if err != nil {
		return err
	}
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	objects, err := client.Objects(a.ctx, token, space)
	if err != nil {
		return err
	}
	remote, err := resumeRemote(objects, key)
	if err != nil {
		return err
	}
	explicit := name != ""
	if dir == "" {
		dir, err = a.downloadDirectory()
		if err != nil {
			return err
		}
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if name == "" {
		name, err = safeCloudDownloadName(key)
		if err != nil {
			return err
		}
	}
	if name != filepath.Base(name) || name == "." || name == ".." {
		return fmt.Errorf("下载文件名无效")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, name)
	if !explicit {
		target = uniqueDownloadPath(target)
	}
	if info, statErr := os.Lstat(target); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("下载目标不能是符号链接")
	}
	fingerprint, err := task.Fingerprint(a.ctx, target)
	if err != nil {
		return err
	}
	intent := task.ResumeIntent{Schema: 1, Space: space, ObjectKey: key, Remote: remote, TargetPath: target, TargetParent: dir, Target: fingerprint}
	if !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	created, err := core.CreateResumableTask(a.ctx, task.KindCloudDownload, "", intent)
	if err != nil {
		return err
	}
	lease, err := claimResume(a.ctx, core, created.ID)
	if err != nil {
		return err
	}
	go func() {
		finished, err := a.runResumableTaskResult(core, client, token, session, lease)
		if err != nil {
			return
		}
		if openWhenReady && finished.Status == task.StatusCompleted && a.taskSessionCurrent(session) && a.ctx.Err() == nil && !a.isQuitting() {
			_ = a.OpenFile(target)
		}
	}()
	return nil
}

func resumeRemote(objects []drive.Object, key string) (task.RemoteFingerprint, error) {
	for _, object := range objects {
		if object.Path == key && !object.Directory {
			return task.RemoteFingerprint{FileID: object.FileId.Int64(), Version: object.VersionId.Int64(), Size: object.Size, MD5: strings.ToLower(object.ContentMd5), Modified: object.LastModified.UTC().Format(time.RFC3339Nano)}, nil
		}
	}
	return task.RemoteFingerprint{}, fmt.Errorf("云端文件不存在或已无访问权限")
}

// resumeDrive 只抽取现有 drive.Client 的接口，便于故障回归，不拥有另一套传输实现。
type resumeDrive interface {
	Objects(context.Context, string, string) ([]drive.Object, error)
	PresignGet(context.Context, string, string, string) (string, error)
	UploadFileIfVersion(context.Context, string, string, string, string, *int64, drive.ProgressFunc) error
	Open(context.Context, string, string, string) (io.ReadCloser, int64, error)
}

func (a *App) runResumableTask(core *desktop.Client, client resumeDrive, token string, session *account.Session, lease task.AttemptLease) error {
	_, err := a.runResumableTaskResult(core, client, token, session, lease)
	return err
}

func (a *App) runResumableTaskResult(core *desktop.Client, client resumeDrive, token string, session *account.Session, lease task.AttemptLease) (task.Task, error) {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	var progressMu sync.Mutex
	var sent int64
	var restored int64
	var reported bool
	var progressErr error
	done := make(chan struct{})
	stopped := make(chan struct{})
	started := time.Now()
	// 身份切换及时取消阻塞中的网络流，后台任务不能借用新账号。
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if !a.taskSessionCurrent(session) {
					cancel()
					return
				}
			}
		}
	}()
	// 心跳也经过实时账号校验；没有字节进度时，失去功能权限同样停止执行。
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				progressMu.Lock()
				amount := sent
				base := restored
				progressMu.Unlock()
				err := core.UpdateTaskAttempt(ctx, lease.Task.ID, task.AttemptUpdate{Token: lease.Token, Status: task.StatusRunning, TransferredBytes: amount, Speed: float64(amount-base) / time.Since(started).Seconds()})
				if err != nil {
					progressMu.Lock()
					progressErr = err
					progressMu.Unlock()
					cancel()
					return
				}
			}
		}
	}()
	report := func(n, total int64) {
		progressMu.Lock()
		defer progressMu.Unlock()
		if !reported && lease.Task.Kind == task.KindCloudDownload && n >= 0 && n <= lease.Task.TotalBytes {
			// 第一条进度是本地已核验的前缀，不能把复用字节当成这轮网络速度。
			restored, reported = n, true
		}
		if n > sent && n <= lease.Task.TotalBytes {
			sent = n
		}
	}
	var err error
	if session == nil || session.Token != token || !a.taskSessionCurrent(session) {
		err = staleProfileError()
	} else if lease.Task.Resume == nil {
		err = task.ErrNotRetryable
	} else {
		// 分片会话目录按服务端稳定 OwnerID 隔离，同路径文件不能跨账号共用 session。
		if concrete, ok := client.(*drive.Client); ok {
			isolated := *concrete
			isolated.Sessions = drive.NewSessionStore(filepath.Join(filepath.Dir(a.configPath), "upload-sessions", lease.Task.OwnerID))
			client = &isolated
		}
		if lease.Task.Kind == task.KindCloudUpload {
			err = lease.Task.Resume.CheckLocal(ctx, lease.Task.Kind)
		}
		if err == nil {
			switch lease.Task.Kind {
			case task.KindCloudUpload:
				err = a.resumeUpload(ctx, core, client, token, session, lease, report)
			case task.KindCloudDownload:
				err = a.resumeDownload(ctx, core, client, token, session, lease, report)
			default:
				err = task.ErrNotRetryable
			}
		}
	}
	close(done)
	<-stopped
	progressMu.Lock()
	amount, pErr := sent, progressErr
	progressMu.Unlock()
	if pErr != nil && err == nil {
		err = pErr
	}
	if !a.taskSessionCurrent(session) && err == nil {
		err = staleProfileError()
	}
	update := task.AttemptUpdate{Token: lease.Token, Status: task.StatusCompleted, TransferredBytes: lease.Task.TotalBytes}
	if err != nil {
		update.Status = task.StatusFailed
		update.TransferredBytes = amount
		triple := driveerr.Classify(err)
		update.Error, update.ErrorCode, update.SystemCode = triple.Format()
		if errors.Is(err, task.ErrSourceChanged) {
			update.ErrorCode = "TASK_SOURCE_CHANGED"
		}
		if errors.Is(err, task.ErrTargetChanged) {
			update.ErrorCode = "TASK_TARGET_CHANGED"
		}
		if errors.Is(err, drive.ErrDownloadChanged) {
			update.ErrorCode = "TASK_REMOTE_CHANGED"
		}
		if errors.Is(err, drive.ErrDownloadIntegrity) || errors.Is(err, task.ErrDownloadPartialChanged) {
			update.ErrorCode = "TASK_DOWNLOAD_INTEGRITY"
		}
	}
	// 完成信息与进度协程串行，避免较晚到达的进度覆盖终态。
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(a.ctx), 10*time.Second)
	defer finishCancel()
	finished, finishErr := core.UpdateTaskAttemptResult(finishCtx, lease.Task.ID, update)
	if finishErr != nil {
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(a.ctx), 10*time.Second)
		_ = core.AbandonTaskAttempt(releaseCtx, lease.Task.ID, lease.Token)
		releaseCancel()
	}
	if finishErr == nil && (finished.Status == task.StatusPaused || finished.Status == task.StatusCancelled) {
		if finished.Status == task.StatusCancelled && lease.Task.Kind == task.KindCloudDownload {
			if cleanupErr := task.CleanupDownloadPartial(lease.Task); cleanupErr != nil {
				log.Printf("清理已取消下载的片段失败（任务 %s）：%v", lease.Task.ID, cleanupErr)
			}
		}
		return finished, nil
	}
	if err != nil {
		return finished, err
	}
	if finishErr == nil && lease.Task.Kind == task.KindCloudUpload && lease.Task.Resume != nil {
		// 只有完成回执已落盘才释放宿主管理的正文，普通用户文件不会匹配这个目录。
		a.cleanupPluginUploadSource(lease.Task.Resume.SourcePath)
	}
	if finishErr == nil && finished.Status == task.StatusCompleted && lease.Task.Kind == task.KindCloudDownload {
		if cleanupErr := task.CleanupDownloadPartial(lease.Task); cleanupErr != nil {
			log.Printf("清理已完成下载的检查点失败（任务 %s）：%v", lease.Task.ID, cleanupErr)
		}
	}
	return finished, finishErr
}

func (a *App) resumeUpload(ctx context.Context, core *desktop.Client, client resumeDrive, token string, session *account.Session, lease task.AttemptLease, report drive.ProgressFunc) error {
	intent := lease.Task.Resume
	if !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	// 上轮对象已提交、但完成回执丢失时，以远端完整摘要确认幂等成功。
	if lease.Task.Attempt > 1 {
		objects, listErr := client.Objects(ctx, token, intent.Space)
		if listErr != nil {
			return listErr
		}
		remote, findErr := resumeRemote(objects, intent.ObjectKey)
		if findErr == nil && remote.Size == intent.Source.Size && strings.EqualFold(remote.MD5, intent.Source.MD5) {
			return nil
		}
	}
	err := client.UploadFileIfVersion(ctx, token, intent.Space, intent.ObjectKey, intent.SourcePath, &intent.ExpectedVersion, report)
	if isVersionConflict(err) {
		fresh, listErr := client.Objects(ctx, token, intent.Space)
		if listErr != nil {
			return listErr
		}
		if localErr := intent.CheckLocal(ctx, task.KindCloudUpload); localErr != nil {
			return localErr
		}
		if remote, findErr := resumeRemote(fresh, intent.ObjectKey); findErr == nil && remote.Size == intent.Source.Size && strings.EqualFold(remote.MD5, intent.Source.MD5) {
			return nil
		}
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		key := conflictObjectKey(objectVersionMap(fresh), intent.ObjectKey)
		retargeted, retargetErr := core.RetargetTaskUpload(ctx, lease.Task.ID, lease.Token, key)
		if retargetErr != nil {
			return retargetErr
		}
		if retargeted.Resume == nil {
			return task.ErrNotRetryable
		}
		intent = retargeted.Resume
		err = client.UploadFileIfVersion(ctx, token, intent.Space, intent.ObjectKey, intent.SourcePath, &intent.ExpectedVersion, report)
	}
	if err != nil {
		return err
	}
	if err = intent.CheckLocal(ctx, task.KindCloudUpload); err != nil {
		return err
	}
	if !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	objects, err := client.Objects(ctx, token, intent.Space)
	if err != nil {
		return err
	}
	remote, err := resumeRemote(objects, intent.ObjectKey)
	if err != nil {
		return err
	}
	if remote.Size != intent.Source.Size || remote.MD5 == "" || !strings.EqualFold(remote.MD5, intent.Source.MD5) {
		return fmt.Errorf("上传完成校验失败：远端内容与源文件不一致")
	}
	return nil
}
