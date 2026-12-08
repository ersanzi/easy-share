//go:build linux

package transfer

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func publishNoReplace(source, target string) error {
	err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
	// 老内核/文件系统仅对普通文件回退到排他硬链接，不能回退覆盖 rename。
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return os.Link(source, target)
	}
	return err
}
