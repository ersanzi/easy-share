//go:build windows

package transfer

import "golang.org/x/sys/windows"

// 不带 REPLACE_EXISTING，同卷 NTFS/exFAT/FAT/SMB 均不覆盖已有目标。
func publishNoReplace(source, target string) error {
	a, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_WRITE_THROUGH)
}
