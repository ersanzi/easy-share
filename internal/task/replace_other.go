//go:build !windows

package task

import (
	"errors"
	"os"
	"path/filepath"
)

// 先持久化文件替换的目录项，避免日志已清空而检查点重命名尚未持久化。
func replaceHistoryFile(source, target string) error {
	if err := os.Rename(source, target); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}
