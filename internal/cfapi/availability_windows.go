//go:build windows

package cfapi

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

// ErrUnavailable 表示系统明确缺少 Cloud Files 能力；权限和未知错误不归此类。
var ErrUnavailable = errors.New("cfapi: Cloud Files 能力不可用")

// 与 DLL 加载一样按进程探测一次，避免同步每个条目或状态轮询时重复查询。
var (
	availabilityOnce sync.Once
	availabilityErr  error
)

// CheckAvailable 通过现有临时目录的只读查询探测实际能力，不注册或注销同步根。
// Windows Server 可能带 cldapi.dll，但查询返回 ERROR_INVALID_FUNCTION。
// 无注册的普通目录在支持平台返回 ERROR_CLOUD_FILE_NOT_UNDER_SYNC_ROOT，
// QuerySyncRootStandardInfo 已将它转换为正常的 registered=false。
func CheckAvailable() error {
	availabilityOnce.Do(func() {
		availabilityErr = checkAvailableAt(os.TempDir())
	})
	return availabilityErr
}

func checkAvailableAt(path string) error {
	_, _, err := QuerySyncRootStandardInfo(path)
	return availabilityError(err)
}

func availabilityError(err error) error {
	var hr *hresultError
	if (errors.As(err, &hr) && hr.api == "CfGetSyncRootInfoByPath" && hr.code == 0x80070001) ||
		errors.Is(err, windows.ERROR_MOD_NOT_FOUND) || errors.Is(err, windows.ERROR_PROC_NOT_FOUND) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}

// 保留 API 与原始 HRESULT，让能力判断不依赖报错文本或宽泛的错误吞并。
type hresultError struct {
	api  string
	code uint32
}

func (e *hresultError) Error() string {
	return fmt.Sprintf("cfapi: %s 失败: 0x%08x", e.api, e.code)
}
