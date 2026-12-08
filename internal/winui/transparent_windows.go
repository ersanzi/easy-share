//go:build windows

package winui

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

// DWM 全客户区玻璃与 WebView2 的透明底配合，头像之间可直接看见桌面。
func ExtendTransparentFrame(hwnd uintptr) {
	margins := struct{ Left, Right, Top, Bottom int32 }{-1, -1, -1, -1}
	windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmExtendFrameIntoClientArea").Call(hwnd, uintptr(unsafe.Pointer(&margins)))
}
