//go:build linux

package task

import (
	"fmt"
	"os"
	"strings"
)

// InspectProcess 同时记录本次开机和进程创建 tick，兼容 PID 及跨重启复用。
func InspectProcess(pid int) (ProcessIdentity, error) {
	if pid <= 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ProcessIdentity{}, err
	}
	end := strings.LastIndex(string(stat), ")")
	if end < 0 {
		return ProcessIdentity{}, fmt.Errorf("无效进程信息")
	}
	fields := strings.Fields(string(stat)[end+1:])
	if len(fields) < 20 {
		return ProcessIdentity{}, fmt.Errorf("无效进程信息")
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return ProcessIdentity{}, os.ErrNotExist
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ProcessIdentity{}, err
	}
	return ProcessIdentity{PID: pid, Started: strings.TrimSpace(string(boot)) + ":" + fields[19]}, nil
}
