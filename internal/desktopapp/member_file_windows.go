//go:build windows

package desktopapp

import (
	"fmt"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// ICoreWebView2File 的 IID 来自 Microsoft.Web.WebView2 1.0.3296.44 的 WebView2.h。
var memberWebViewFileIID = windows.GUID{Data1: 0xf2c19559, Data2: 0x6bc1, Data3: 0x4583, Data4: [8]byte{0xa7, 0x57, 0x90, 0x02, 0x1b, 0xe9, 0xaf, 0xec}}

// AdditionalObjects 给的是 IUnknown；先 QueryInterface，不能假定它和文件接口同址。
func memberWebViewFilePath(raw unsafe.Pointer) (string, error) {
	if raw == nil {
		return "", fmt.Errorf("拖入文件对象为空")
	}
	vtbl := *(*unsafe.Pointer)(raw)
	methods := (*[3]uintptr)(vtbl)
	defer edge.ComProc(methods[2]).Call(uintptr(raw))
	var typed *edge.ICoreWebView2File
	// ComProc.Call 的 uintptrescapes 保证输出地址不会随 Go 栈扩容而失效。
	status, _, _ := edge.ComProc(methods[0]).Call(uintptr(raw), uintptr(unsafe.Pointer(&memberWebViewFileIID)), uintptr(unsafe.Pointer(&typed)))
	if int32(status) < 0 || typed == nil {
		return "", fmt.Errorf("无法读取拖入文件的原生路径")
	}
	defer typed.Release()
	return typed.GetPath()
}
