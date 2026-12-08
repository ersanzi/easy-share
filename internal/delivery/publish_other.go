//go:build !windows

package delivery

import "os"

// POSIX 硬链接以独占方式发布完整正文；目标存在时交给调用方生成新名字。
func publishDownload(source, target string) error { return os.Link(source, target) }
