//go:build windows

package cfapi

import (
	"context"
	"errors"
	"testing"
)

// 测试用共享类型别名与哨兵错误。
//
// contextContext 只在测试内部用作简写；生产代码一律写完整的 context.Context。
type contextContext = context.Context

var errFakeCloudDown = errors.New("模拟：云端不可用")

// 只有明确不支持的宿主跳过真实 CFAPI 用例；权限和未知故障必须失败。
func requireCFAPI(t *testing.T) {
	t.Helper()
	requireCFAPIAt(t, "")
}

func requireCFAPIAt(t *testing.T, path string) {
	t.Helper()
	var err error
	if path == "" {
		err = CheckAvailable()
	} else {
		err = checkAvailableAt(path)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("Cloud Files 实际能力不可用: %v", err)
	}
	if err != nil {
		t.Fatalf("Cloud Files 能力探测失败: %v", err)
	}
}

// mustList 取 ListFunc 的产物，失败即终止用例。
func mustList(t *testing.T, f ListFunc) []CloudEntry {
	t.Helper()
	e, err := f(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e
}
