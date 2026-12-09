//go:build windows

package task

import "golang.org/x/sys/windows"

// 检查点替换要求写穿，提交检查点后才能清空日志；普通 Rename 不表达这个顺序。
func replaceHistoryFile(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
