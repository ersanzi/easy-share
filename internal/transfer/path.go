package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func safeName(value string) (string, error) {
	name := filepath.Base(strings.TrimSpace(value))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:*?"<>|`) {
		return "", errors.New("invalid file name")
	}
	return name, nil
}
func availablePath(directory, name string) (string, error) {
	clean, err := safeName(name)
	if err != nil {
		return "", err
	}
	extension := filepath.Ext(clean)
	base := strings.TrimSuffix(clean, extension)
	for index := 0; index < 10000; index++ {
		candidate := clean
		if index > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", base, index, extension)
		}
		path := filepath.Join(directory, candidate)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		}
	}
	return "", errors.New("no available destination name")
}

// 使用原子排他创建提交路径，外部文件和并发任务不能被覆盖。
func commitFile(temp, directory, name string) (string, error) {
	return commitFileContext(context.Background(), temp, directory, name)
}
func commitFileContext(ctx context.Context, temp, directory, name string) (string, error) {
	for i := 0; i < 10000; i++ {
		dest, err := availablePath(directory, name)
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = publishNoReplace(temp, dest); err == nil {
			return dest, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("no available destination name")
}
