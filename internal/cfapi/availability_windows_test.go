//go:build windows

package cfapi

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

// 能力探测只接受明确的不支持错误，不能把权限或未知故障变成 SKIP。
func TestAvailabilityErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name        string
		err         error
		unavailable bool
	}{
		{"supported", nil, false},
		{"hosted-server-no-cloud-files", checkHResult(0x80070001, "CfGetSyncRootInfoByPath"), true},
		{"wrapped-unsupported", fmt.Errorf("probe: %w", checkHResult(0x80070001, "CfGetSyncRootInfoByPath")), true},
		{"missing-dll", fmt.Errorf("load: %w", windows.ERROR_MOD_NOT_FOUND), true},
		{"missing-export", fmt.Errorf("resolve: %w", windows.ERROR_PROC_NOT_FOUND), true},
		{"access-denied", checkHResult(0x80070005, "CfGetSyncRootInfoByPath"), false},
		{"missing-path", checkHResult(0x80070003, "CfGetSyncRootInfoByPath"), false},
		{"invalid-parameter", checkHResult(0x80070057, "CfGetSyncRootInfoByPath"), false},
		{"unknown-hresult", checkHResult(0x80004005, "CfGetSyncRootInfoByPath"), false},
		{"different-operation", checkHResult(0x80070001, "CfRegisterSyncRoot"), false},
		{"error-text-is-not-evidence", errors.New("CfGetSyncRootInfoByPath 0x80070001"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := availabilityError(tc.err)
			if errors.Is(got, ErrUnavailable) != tc.unavailable {
				t.Fatalf("classification: %v, unavailable=%t", got, tc.unavailable)
			}
			if tc.err != nil && !errors.Is(got, tc.err) {
				t.Fatalf("probe lost original error: %v", got)
			}
			if tc.err == nil && got != nil {
				t.Fatalf("successful probe failed: %v", got)
			}
		})
	}
}

// 普通目录应返回 NOT_UNDER_SYNC_ROOT，而不是把「没注册」当成「不支持」。
func TestAvailabilityOrdinaryDirectory(t *testing.T) {
	root := t.TempDir()
	if err := checkAvailableAt(root); err != nil {
		if errors.Is(err, ErrUnavailable) {
			t.Skipf("Cloud Files 实际能力不可用: %v", err)
		}
		t.Fatal(err)
	}
	_, registered, err := QuerySyncRootStandardInfo(root)
	if err != nil || registered {
		t.Fatalf("ordinary directory query: registered=%t err=%v", registered, err)
	}
	t.Log("普通临时目录返回 ERROR_CLOUD_FILE_NOT_UNDER_SYNC_ROOT (0x80070186)，系统支持且目录未注册")
}
