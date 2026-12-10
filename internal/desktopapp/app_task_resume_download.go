//go:build windows || darwin

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/task"
)

func (a *App) resumeDownload(ctx context.Context, core *desktop.Client, client resumeDrive, token string, session *account.Session, lease task.AttemptLease, report drive.ProgressFunc) error {
	intent := lease.Task.Resume
	if err := checkDownloadRemote(ctx, client, token, intent); err != nil {
		return err
	}
	// 落位后回执丢失，用完整检查点恢复；没有旧检查点时仍兼容整文件 MD5 判据。
	if lease.Task.Attempt > 1 {
		committed, err := task.DownloadCommitted(ctx, lease.Task)
		if err != nil {
			return err
		}
		if !committed && intent.Remote.MD5 != "" {
			fp, fpErr := task.Fingerprint(ctx, intent.TargetPath)
			committed = fpErr == nil && fp.Exists && fp.Size == intent.Remote.Size && strings.EqualFold(fp.MD5, intent.Remote.MD5)
		}
		if committed {
			if _, err = client.PresignGet(ctx, token, intent.Space, intent.ObjectKey); err != nil {
				return err
			}
			if err = core.CheckTaskPath(ctx, intent.TargetPath); err != nil {
				return err
			}
			if !a.taskSessionCurrent(session) {
				return staleProfileError()
			}
			return nil
		}
	}
	if err := intent.CheckLocal(ctx, task.KindCloudDownload); err != nil {
		return err
	}
	partial, err := task.OpenDownloadPartial(ctx, lease.Task)
	if err != nil {
		return err
	}
	defer partial.Close()
	current := func() error {
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		return ctx.Err()
	}
	open := func(ctx context.Context, offset int64, etag string) (*http.Response, error) {
		if ranged, ok := client.(interface {
			OpenDownload(context.Context, string, string, string, int64, string) (*http.Response, error)
		}); ok {
			return ranged.OpenDownload(ctx, token, intent.Space, intent.ObjectKey, offset, etag)
		}
		// 兼容旧执行器接口，完整读取仍必须核验前缀，不能直接追加 200 正文。
		body, size, err := client.Open(ctx, token, intent.Space, intent.ObjectKey)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: size, Body: body, Header: make(http.Header)}, nil
	}
	if err = drive.DownloadToPartial(ctx, partial, intent.Remote.MD5, open, current, report); err != nil {
		if errors.Is(err, drive.ErrDownloadIntegrity) || errors.Is(err, task.ErrDownloadPartialChanged) {
			partial.Close()
			_ = task.CleanupDownloadPartial(lease.Task)
		}
		return err
	}
	// 重新读取版本和有效空间权限，避免旧预签名地址越过本次撤权或版本变化落盘。
	if err = checkDownloadRemote(ctx, client, token, intent); err != nil {
		return err
	}
	// 可列出(read)不等于可下载(download)，最终落位再次走原件授权闸。
	if _, err = client.PresignGet(ctx, token, intent.Space, intent.ObjectKey); err != nil {
		return err
	}
	if err = core.CheckTaskPath(ctx, intent.TargetPath); err != nil {
		return err
	}
	if err = intent.CheckLocal(ctx, task.KindCloudDownload); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	a.accountMu.RLock()
	defer a.accountMu.RUnlock()
	if session == nil || a.accountSession != session {
		return staleProfileError()
	}
	return partial.Commit()
}

func checkDownloadRemote(ctx context.Context, client resumeDrive, token string, intent *task.ResumeIntent) error {
	objects, err := client.Objects(ctx, token, intent.Space)
	if err != nil {
		return err
	}
	remote, err := resumeRemote(objects, intent.ObjectKey)
	if err != nil {
		return err
	}
	if remote != intent.Remote {
		return fmt.Errorf("云端文件身份或版本已变化：%w", drive.ErrDownloadChanged)
	}
	return nil
}
