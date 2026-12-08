//go:build windows || darwin

package desktopapp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"easyshare/internal/desktop"
	"easyshare/internal/drive"
)

const pluginUploadDirectory = "plugin-upload-sources"

// 插件正文保存到当前数据目录的宿主私有源，不受系统临时目录清理影响。
func (a *App) pluginUploadRoot() (string, error) {
	if strings.TrimSpace(a.configPath) == "" {
		return "", fmt.Errorf("插件上传数据目录未就绪")
	}
	dataRoot, err := filepath.Abs(filepath.Dir(a.configPath))
	if err != nil {
		return "", err
	}
	dataRoot, err = filepath.EvalSymlinks(dataRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(dataRoot, pluginUploadDirectory), nil
}

func (a *App) createPluginUploadSource(content string) (string, error) {
	root, err := a.pluginUploadRoot()
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", fmt.Errorf("创建插件上传目录: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("插件上传目录必须是普通目录")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("创建插件上传源标识: %w", err)
	}
	dir := filepath.Join(root, "source-"+hex.EncodeToString(nonce[:]))
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", fmt.Errorf("创建插件上传源目录: %w", err)
	}
	source := filepath.Join(dir, "content")
	file, err := os.OpenFile(source, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = file.WriteString(content)
		if err == nil {
			err = file.Sync()
		}
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		a.cleanupPluginUploadSource(source)
		// 写入前就失败时没有源文件，仅移除本次创建的空目录。
		_ = os.Remove(dir)
		return "", fmt.Errorf("写插件上传正文: %w", err)
	}
	return source, nil
}

// 保持 SDK 的 true 成功契约，但必须等云端校验与任务完成回执；失败正文由任务持有以便重试。
func (a *App) uploadPluginContent(core *desktop.Client, client *drive.Client, token, filename, content string) error {
	source, err := a.createPluginUploadSource(content)
	if err != nil {
		return err
	}
	requested, err := a.uploadResumableFileTracked(core, client, token, drive.SpacePersonal, source, filename, "")
	if !requested {
		a.cleanupPluginUploadSource(source)
	}
	return err
}

// 仅允许删除专用目录下固定层级的随机源文件；拒绝链接、不递归删除，不碰普通上传文件。
func (a *App) cleanupPluginUploadSource(source string) {
	root, err := a.pluginUploadRoot()
	if err != nil {
		return
	}
	abs, err := filepath.Abs(source)
	if err != nil || abs != filepath.Clean(source) || filepath.Base(abs) != "content" {
		return
	}
	dir := filepath.Dir(abs)
	if filepath.Dir(dir) != root {
		return
	}
	name := filepath.Base(dir)
	if !strings.HasPrefix(name, "source-") || len(name) != len("source-")+32 {
		return
	}
	if _, err = hex.DecodeString(strings.TrimPrefix(name, "source-")); err != nil {
		return
	}
	for _, path := range []string{root, dir} {
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return
		}
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if os.Remove(abs) == nil {
		_ = os.Remove(dir)
	}
}
