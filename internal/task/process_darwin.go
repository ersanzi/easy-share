//go:build darwin

package task

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
)

// InspectProcess 使用系统进程创建时间，避免 PID 复用误认旧执行器。
func InspectProcess(pid int) (ProcessIdentity, error) {
	if pid <= 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
		return ProcessIdentity{}, os.ErrNotExist
	}
	if err != nil {
		return ProcessIdentity{}, err
	}
	if info == nil || info.Proc.P_pid == 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	return ProcessIdentity{PID: pid, Started: fmt.Sprintf("%d:%d", info.Proc.P_starttime.Sec, info.Proc.P_starttime.Usec)}, nil
}
