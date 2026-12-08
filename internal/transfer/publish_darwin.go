//go:build darwin

package transfer

import "golang.org/x/sys/unix"

func publishNoReplace(source, target string) error {
	return unix.RenamexNp(source, target, unix.RENAME_EXCL)
}
