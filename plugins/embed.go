// Package plugins 仅嵌入首发插件种子；安装后的生命周期由插件管理器负责。
package plugins

import "embed"

// Clipboard 直接读取插件源目录，避免为桌面构建维护另一份副本。
//
//go:embed all:clipboard
var Clipboard embed.FS
