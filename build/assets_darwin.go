//go:build darwin

package buildassets

import _ "embed"

// TrayIcon 保持 macOS 菜单栏所需的 PNG 格式。
//
//go:embed darwin/trayicon.png
var TrayIcon []byte
