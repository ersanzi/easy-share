// Package assets 从 SDK 的源目录嵌入资源，供桌面宿主分发。
package assets

import "embed"

// SDK 保留 sdk/ 前缀，与插件静态服务的现有路径一致。
//
//go:embed all:sdk
var SDK embed.FS
