//go:build windows

package desktopapp

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNativeFilePathQueriesTheFileInterface(t *testing.T) {
	var unknownReleases, fileReleases, queries int
	var observedIID windows.GUID
	var file struct{ vtbl *[4]uintptr }
	text, _ := windows.UTF16FromString(`C:\private\交付清单.txt`)
	fileMethods := [4]uintptr{0, 0, windows.NewCallback(func(unsafe.Pointer) uintptr { fileReleases++; return 1 }), windows.NewCallback(func(_ unsafe.Pointer, out *unsafe.Pointer) uintptr {
		allocated, _, _ := windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemAlloc").Call(uintptr(len(text) * 2))
		copy(unsafe.Slice((*uint16)(unsafe.Pointer(allocated)), len(text)), text)
		*out = unsafe.Pointer(allocated)
		return 0
	})}
	file.vtbl = &fileMethods
	unknownMethods := [3]uintptr{windows.NewCallback(func(_ unsafe.Pointer, iid *windows.GUID, out *unsafe.Pointer) uintptr {
		queries++
		observedIID = *iid
		if observedIID != memberWebViewFileIID {
			return 0x80004002
		}
		*out = unsafe.Pointer(&file)
		return 0
	}), 0, windows.NewCallback(func(unsafe.Pointer) uintptr { unknownReleases++; return 1 })}
	unknown := struct{ vtbl *[3]uintptr }{&unknownMethods}
	path, err := memberWebViewFilePath(unsafe.Pointer(&unknown))
	runtime.KeepAlive(unknown)
	runtime.KeepAlive(file)
	if err != nil || path != `C:\private\交付清单.txt` || queries != 1 || unknownReleases != 1 || fileReleases != 1 {
		t.Fatalf("原生文件接口或引用计数错误：%s / %v (%d,%d,%d), IID=%#v", path, err, queries, unknownReleases, fileReleases, observedIID)
	}
}

func TestNativeFilePathQueryFailureReleasesUnknown(t *testing.T) {
	for _, status := range []uintptr{0x80004002, 0} {
		var releases int
		methods := [3]uintptr{windows.NewCallback(func(unsafe.Pointer, *windows.GUID, *unsafe.Pointer) uintptr {
			return status
		}), 0, windows.NewCallback(func(unsafe.Pointer) uintptr { releases++; return 1 })}
		unknown := struct{ vtbl *[3]uintptr }{&methods}
		if path, err := memberWebViewFilePath(unsafe.Pointer(&unknown)); err == nil || path != "" || releases != 1 {
			t.Fatalf("接口查询失败仍返回文件或引用未释放：%q / %v / %d", path, err, releases)
		}
	}
	if _, err := memberWebViewFilePath(nil); err == nil {
		t.Fatal("空原生文件对象未拒绝")
	}
}
