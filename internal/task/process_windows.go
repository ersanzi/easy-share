//go:build windows

package task

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

// InspectProcess 使用内核创建时间识别执行器，进程已退出时明确允许重新领取。
func InspectProcess(pid int) (ProcessIdentity, error) {
	if pid <= 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return ProcessIdentity{}, os.ErrNotExist
	}
	if err != nil {
		return ProcessIdentity{}, err
	}
	defer windows.CloseHandle(h)
	var created, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(h, &created, &exit, &kernel, &user); err != nil {
		return ProcessIdentity{}, err
	}
	if exit.LowDateTime != 0 || exit.HighDateTime != 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	return ProcessIdentity{PID: pid, Started: fmt.Sprintf("%08x%08x", created.HighDateTime, created.LowDateTime)}, nil
}
