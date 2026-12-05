//go:build windows

package shellstatus

import (
	"fmt"
	"testing"
)

func TestUnavailableRequiresTypedDisabledService(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"disabled", hresult(0x80070422, "提交同步属性"), true},
		{"wrapped", fmt.Errorf("发布: %w", hresult(0x80070422, "提交同步属性")), true},
		{"access-denied", hresult(0x80070005, "提交同步属性"), false},
		{"invalid-function", hresult(0x80070001, "提交同步属性"), false},
		{"invalid-argument", hresult(0x80070057, "提交同步属性"), false},
		{"text-only", fmt.Errorf("提交同步属性 HRESULT=0x80070422"), false},
		{"success", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := IsUnavailable(test.err); got != test.want {
				t.Fatalf("IsUnavailable=%v, want %v", got, test.want)
			}
		})
	}
}
