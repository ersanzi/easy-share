//go:build windows

package cfmount

import (
	"errors"
	"testing"

	"easyshare/internal/cfapi"
)

// 真实挂载用例只在系统明确缺少 Cloud Files 能力时跳过；权限和未知故障仍失败。
func requireCFAPI(t *testing.T) {
	t.Helper()
	if err := cfapi.CheckAvailable(); err != nil {
		if errors.Is(err, cfapi.ErrUnavailable) {
			t.Skipf("Cloud Files 实际能力不可用: %v", err)
		}
		t.Fatalf("Cloud Files 能力探测失败: %v", err)
	}
}
