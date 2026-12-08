//go:build windows

// Package buildassets 在打包资源原位置嵌入平台托盘图标。
package buildassets

import _ "embed"

// TrayIcon 与 Windows 安装包共用同一个 ICO 文件。
//
//go:embed windows/icon.ico
var TrayIcon []byte
