//go:build windows || darwin

package desktopapp

import (
	_ "embed"
	"net/http"

	frontendassets "easyshare/frontend"
)

// 原生快捷圆环复用前端 token；独立表面仅接收 OS 文件拖放，不暴露账号 API。
//
//go:embed member_quick_page.html
var memberQuickHTML []byte

// 主窗口与 macOS 原生圆环都从同一份样式读取 token。
var memberQuickCSS = frontendassets.StyleCSS

func (a *App) serveMemberQuickPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(memberQuickHTML)
}
func (a *App) serveMemberQuickStyle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write(memberQuickCSS)
}
