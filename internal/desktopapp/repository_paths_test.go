//go:build windows || darwin

package desktopapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 从测试源码定位仓库，避免依赖进程工作目录或修改并行测试的工作目录。
func testRepositoryRoot(t *testing.T) string {
	t.Helper()
	for directory := testPackageDir(t); ; directory = filepath.Dir(directory) {
		data, err := os.ReadFile(filepath.Join(directory, "go.mod"))
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && fields[0] == "module" && fields[1] == "easyshare" {
					return directory
				}
			}
		}
		if filepath.Dir(directory) == directory {
			t.Fatal("无法定位 easyshare 仓库根目录")
		}
	}
}

// 绝对路径保持原值；相对路径始终从仓库根目录解析。
func testRepositoryPath(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(parts...)
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(testRepositoryRoot(t), path)
}
