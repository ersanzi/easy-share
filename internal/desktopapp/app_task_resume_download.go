//go:build windows || darwin

package desktopapp

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"easyshare/internal/account"
	"easyshare/internal/desktop"
	"easyshare/internal/drive"
	"easyshare/internal/task"
)

func (a *App) resumeDownload(ctx context.Context, core *desktop.Client, client resumeDrive, token string, session *account.Session, lease task.AttemptLease, report drive.ProgressFunc) error {
	intent := lease.Task.Resume
	objects, err := client.Objects(ctx, token, intent.Space)
	if err != nil {
		return err
	}
	remote, err := resumeRemote(objects, intent.ObjectKey)
	if err != nil {
		return err
	}
	if remote != intent.Remote {
		return fmt.Errorf("云端文件已变化，请重新发起下载")
	}
	// 上轮落位后回执丢失，只在目标整文件摘要与原意图相同时认作完成。
	if lease.Task.Attempt > 1 && intent.Remote.MD5 != "" {
		fp, fpErr := task.Fingerprint(ctx, intent.TargetPath)
		if fpErr == nil && fp.Exists && fp.Size == intent.Remote.Size && strings.EqualFold(fp.MD5, intent.Remote.MD5) {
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
	if err = intent.CheckLocal(ctx, task.KindCloudDownload); err != nil {
		return err
	}
	body, size, err := client.Open(ctx, token, intent.Space, intent.ObjectKey)
	if err != nil {
		return err
	}
	defer body.Close()
	if size >= 0 && size != intent.Remote.Size {
		return fmt.Errorf("下载内容长度与云端记录不一致")
	}
	if !a.taskSessionCurrent(session) {
		return staleProfileError()
	}
	temp, err := os.CreateTemp(filepath.Dir(intent.TargetPath), ".easyshare-download-*.part")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	// 不保留可被误用的 partial；进程崩溃留下的旧文件不会被读取，新尝试明确从零开始。
	defer func() { temp.Close(); os.Remove(tempPath) }()
	hash := md5.New()
	written := int64(0)
	buffer := make([]byte, 256*1024)
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, readErr := body.Read(buffer)
		if !a.taskSessionCurrent(session) {
			return staleProfileError()
		}
		if n > 0 {
			if written+int64(n) > intent.Remote.Size {
				return fmt.Errorf("下载内容超过预期长度")
			}
			count, writeErr := temp.Write(buffer[:n])
			if writeErr != nil {
				return writeErr
			}
			if count != n {
				return io.ErrShortWrite
			}
			hash.Write(buffer[:n])
			written += int64(n)
			report(written, intent.Remote.Size)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("下载中断：%w", readErr)
		}
	}
	if written != intent.Remote.Size {
		return fmt.Errorf("下载内容不完整：收到 %d，预期 %d", written, intent.Remote.Size)
	}
	if intent.Remote.MD5 != "" && !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), intent.Remote.MD5) {
		return fmt.Errorf("下载内容校验失败")
	}
	if err = temp.Sync(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	// 重新读取版本和有效空间权限，避免旧预签名地址越过本次撤权或版本变化落盘。
	objects, err = client.Objects(ctx, token, intent.Space)
	if err != nil {
		return err
	}
	remote, err = resumeRemote(objects, intent.ObjectKey)
	if err != nil {
		return err
	}
	if remote != intent.Remote {
		return fmt.Errorf("下载期间云端文件已变化")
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
	// 同目录原子替换，不先删除原件；替换失败时原文件仍完整保留。
	return os.Rename(tempPath, intent.TargetPath)
}
