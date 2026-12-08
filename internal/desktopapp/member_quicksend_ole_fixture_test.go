//go:build windows

package desktopapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"easyshare/internal/winui"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// 同一验收窗口内提供真实 Shell IDataObject，绕开桌面工具禁止跨窗口输入的限制。
// 鼠标仍由桌面工具操作；此源控件不模拟 drop 或伪造 JavaScript File。
func nativeDropFixture(h *memberQuickHost, path string) (uintptr, error) {
	user := windows.NewLazySystemDLL("user32.dll")
	hwnd := h.hwnd.Load()
	startDrag, err := nativeShellSourceThread(h, path)
	if err != nil {
		return 0, err
	}
	dpi := winui.DpiForWindow(hwnd)
	scale := func(value int32) int32 { return value * dpi / 96 }
	resize := func() {
		_ = h.chromium.GetController().PutBounds(edge.Rect{Left: scale(180), Top: 0, Right: scale(560), Bottom: scale(380)})
		h.layoutNativeDropTargets()
	}
	// 验收窗口使用普通应用窗口标记，桌面工具才能独立选择它；产品圆环仍保留工具窗样式。
	extended, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(19))
	user.NewProc("SetWindowLongPtrW").Call(hwnd, ^uintptr(19), (extended&^uintptr(0x80))|0x40000)
	title, _ := windows.UTF16PtrFromString("EasyShare 原生投递验收")
	user.NewProc("SetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(title)))
	previous, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(3))
	user.NewProc("SetWindowLongPtrW").Call(hwnd, ^uintptr(3), windows.NewCallback(func(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
		if message == winui.WMSize {
			resize()
			return 0
		}
		// 来源窗口需要正常激活，产品接收圆环的非激活行为由原窗口过程独立保持。
		if message == 0x0021 {
			return 1
		}
		if message == 0x0007 {
			h.chromium.Focus()
		}
		result, _, _ := user.NewProc("CallWindowProcW").Call(previous, window, uintptr(message), wParam, lParam)
		return result
	}))
	// 来源与产品 WebView 共用一个顶层窗口；原生按钮放在 WebView 边界之外，
	// 直接在真实鼠标按下时开始 OLE，避免浏览器异步消息错过拖动时机。
	button, err := winui.CreateWindow(0, "BUTTON", "拖动验收文件", 0x50000000, scale(12), scale(145), scale(150), scale(90), hwnd)
	if err != nil {
		return 0, err
	}
	buttonPrevious, _, _ := user.NewProc("GetWindowLongPtrW").Call(button, ^uintptr(3))
	user.NewProc("SetWindowLongPtrW").Call(button, ^uintptr(3), windows.NewCallback(func(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
		if message == winui.WMLButtonDown {
			select {
			case startDrag <- struct{}{}:
			default:
			}
			return 0
		}
		result, _, _ := user.NewProc("CallWindowProcW").Call(buttonPrevious, window, uintptr(message), wParam, lParam)
		return result
	}))
	dispatch := func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if strings.HasPrefix(message, "native-fixture-event:") {
			fmt.Println("原生验收浏览器事件：", strings.TrimPrefix(message, "native-fixture-event:"))
			return
		}
		h.message(message, sender, args)
	}
	// 新版 WebView2 对普通消息也返回空的 AdditionalObjects 集合，两个入口共用分发。
	h.chromium.MessageCallback = dispatch
	h.chromium.MessageWithAdditionalObjectsCallback = dispatch
	h.chromium.Eval(`(() => {
		const seen = new Set();
		for (const type of ['dragenter','dragover','drop']) document.addEventListener(type, event => {
			const target = event.target.closest?.('[data-member-id]')?.dataset.memberId || '';
			const key = type + ':' + target;
			if (!seen.has(key)) { seen.add(key); chrome.webview.postMessage('native-fixture-event:' + JSON.stringify({type,target,types:Array.from(event.dataTransfer?.types || []),files:event.dataTransfer?.files.length || 0,effect:event.dataTransfer?.dropEffect})); }
		});
	})()`)
	// 保留产品的顶层 WebView2，不在 Embed 后改父窗，避免 DirectComposition 表面消失。
	h.show(winui.Point{X: 600, Y: 310}, h.activeMembers)
	winui.MoveWindowTopMost(hwnd, 320, 120, scale(560), scale(380))
	resize()
	return hwnd, nil
}

// 来源先完成 COM、Shell 与输入队列准备，实际鼠标按下时不再承担冷启动；
// 来源的 OLE 嵌套消息循环与产品 WebView 分属不同线程，接收事件可以及时处理。
func nativeShellSourceThread(h *memberQuickHost, path string) (chan struct{}, error) {
	start := make(chan struct{}, 1)
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := winui.InitCOMForUIThread(); err != nil {
			ready <- err
			return
		}
		defer windows.CoUninitialize()
		ole := windows.NewLazySystemDLL("ole32.dll")
		status, _, _ := ole.NewProc("OleInitialize").Call(0)
		if int32(status) < 0 {
			ready <- fmt.Errorf("原生验收来源 OLE 初始化失败：0x%x", status)
			return
		}
		defer ole.NewProc("OleUninitialize").Call()
		object, err := nativeShellDataObject(path)
		if err != nil {
			ready <- err
			return
		}
		defer releaseNativeShellData(object)
		user := windows.NewLazySystemDLL("user32.dll")
		var message winui.Msg
		user.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
		owner, _ := winui.GetWindowThreadProcessId(h.hwnd.Load())
		thread := windows.GetCurrentThreadId()
		attached, _, attachErr := user.NewProc("AttachThreadInput").Call(uintptr(thread), uintptr(owner), 1)
		if attached == 0 {
			ready <- attachErr
			return
		}
		defer user.NewProc("AttachThreadInput").Call(uintptr(thread), uintptr(owner), 0)
		ready <- nil
		for {
			select {
			case <-h.ctx.Done():
				return
			case <-start:
				if !memberKeyDown(1) {
					fmt.Println("原生验收来源：收到鼠标消息时左键已松开")
					continue
				}
				if err := nativeShellDrag(h.ctx, object); err != nil {
					h.a.reportError("原生验收拖动", err)
				}
			}
		}
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return start, nil
}

var nativeSourceContexts sync.Map

type nativeDropSourceVtbl struct{ query, add, release, continueDrag, feedback uintptr }

var nativeDropIID = windows.GUID{Data1: 0x121, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var nativeUnknownIID = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var nativeDataIID = windows.GUID{Data1: 0x10e, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var nativeDropVtbl = nativeDropSourceVtbl{
	query: windows.NewCallback(func(this, iid, output uintptr) uintptr {
		id := *(*windows.GUID)(unsafe.Pointer(iid))
		if id != nativeDropIID && id != nativeUnknownIID {
			*(*uintptr)(unsafe.Pointer(output)) = 0
			return 0x80004002
		}
		*(*uintptr)(unsafe.Pointer(output)) = this
		return 0
	}),
	add:     windows.NewCallback(func(uintptr) uintptr { return 2 }),
	release: windows.NewCallback(func(uintptr) uintptr { return 1 }),
	continueDrag: windows.NewCallback(func(this uintptr, escape, keys uintptr) uintptr {
		value, _ := nativeSourceContexts.Load(this)
		ctx, _ := value.(context.Context)
		if escape != 0 || ctx == nil || ctx.Err() != nil {
			return 0x40101
		}
		if keys&1 == 0 {
			return 0x40100
		}
		return 0
	}),
	feedback: windows.NewCallback(func(uintptr, uintptr) uintptr { return 0x40102 }),
}

func nativeShellDataObject(path string) (uintptr, error) {
	shell := windows.NewLazySystemDLL("shell32.dll")
	parse := shell.NewProc("SHParseDisplayName")
	var folder, absolute uintptr
	for index, value := range []string{filepath.Dir(path), path} {
		name, err := windows.UTF16PtrFromString(value)
		if err != nil {
			return 0, err
		}
		output := &folder
		if index == 1 {
			output = &absolute
		}
		status, _, _ := parse.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(output)), 0, 0)
		if int32(status) < 0 {
			return 0, fmt.Errorf("读取 Shell 文件身份失败：0x%x", status)
		}
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(folder))
	defer windows.CoTaskMemFree(unsafe.Pointer(absolute))
	child, _, _ := shell.NewProc("ILFindLastID").Call(absolute)
	var object uintptr
	status, _, _ := shell.NewProc("SHCreateDataObject").Call(folder, 1, uintptr(unsafe.Pointer(&child)), 0, uintptr(unsafe.Pointer(&nativeDataIID)), uintptr(unsafe.Pointer(&object)))
	if int32(status) < 0 || object == 0 {
		return 0, fmt.Errorf("创建 Shell 文件拖放数据失败：0x%x", status)
	}
	return object, nil
}

func releaseNativeShellData(object uintptr) {
	vtbl := *(*uintptr)(unsafe.Pointer(object))
	release := edge.ComProc(*(*uintptr)(unsafe.Pointer(vtbl + 2*unsafe.Sizeof(uintptr(0)))))
	release.Call(object)
}

// 同一文件的长路径与 8.3 别名都走真实 Shell；未提供短别名的文件系统仍验证原路径。
func nativeShellSourcePaths(t *testing.T, path string) []string {
	t.Helper()
	paths := []string{path}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, 1024)
	length, err := windows.GetShortPathName(name, &buffer[0], uint32(len(buffer)))
	if err != nil || length == 0 || length >= uint32(len(buffer)) {
		t.Fatalf("读取原生文件短路径失败：%v", err)
	}
	if short := windows.UTF16ToString(buffer); short != path {
		paths = append(paths, short)
	}
	return paths
}

func nativeShellDrag(ctx context.Context, object uintptr) error {
	// 来源同样使用原生头，避免在嵌套 COM 回调期间把 Go 栈地址长期交给系统。
	ole := windows.NewLazySystemDLL("ole32.dll")
	address, _, _ := ole.NewProc("CoTaskMemAlloc").Call(unsafe.Sizeof(uintptr(0)))
	if address == 0 {
		return fmt.Errorf("分配原生验收来源失败")
	}
	defer ole.NewProc("CoTaskMemFree").Call(address)
	*(*uintptr)(unsafe.Pointer(address)) = uintptr(unsafe.Pointer(&nativeDropVtbl))
	nativeSourceContexts.Store(address, ctx)
	defer nativeSourceContexts.Delete(address)
	var effect uint32
	fmt.Println("原生验收来源：进入 DoDragDrop，真实左键状态：", memberKeyDown(1))
	status, _, _ := ole.NewProc("DoDragDrop").Call(object, address, 1, uintptr(unsafe.Pointer(&effect)))
	fmt.Printf("原生验收夹具：OLE 拖放返回 0x%x，效果 %d\n", status, effect)
	if int32(status) < 0 {
		return fmt.Errorf("原生文件拖放失败：0x%x", status)
	}
	return nil
}

// 来源夹具必须提供 WebView2 能识别的标准 CF_HDROP，不以显示路径冒充文件拖放。
func TestNativeShellSourceProvidesFileDrop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := winui.InitCOMForUIThread(); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	path := filepath.Join(t.TempDir(), "native-source.txt")
	if err := os.WriteFile(path, []byte("native source proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sourcePath := range nativeShellSourcePaths(t, path) {
		func() {
			object, err := nativeShellDataObject(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			defer releaseNativeShellData(object)
			format := struct {
				Format uint16
				Device uintptr
				Aspect uint32
				Index  int32
				Medium uint32
			}{Format: 15, Aspect: 1, Index: -1, Medium: 1}
			vtbl := *(*uintptr)(unsafe.Pointer(object))
			query := edge.ComProc(*(*uintptr)(unsafe.Pointer(vtbl + 5*unsafe.Sizeof(uintptr(0)))))
			status, _, _ := query.Call(object, uintptr(unsafe.Pointer(&format)))
			if int32(status) < 0 {
				t.Fatalf("Shell 来源没有标准 CF_HDROP：0x%x", status)
			}
			medium := struct {
				Type    uint32
				Handle  uintptr
				Unknown uintptr
			}{}
			get := edge.ComProc(*(*uintptr)(unsafe.Pointer(vtbl + 3*unsafe.Sizeof(uintptr(0)))))
			status, _, _ = get.Call(object, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
			if int32(status) < 0 || medium.Type != 1 || medium.Handle == 0 {
				t.Fatalf("Shell 来源无法提供文件路径：0x%x", status)
			}
			defer windows.NewLazySystemDLL("ole32.dll").NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&medium)))
			queryFile := windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
			count, _, _ := queryFile.Call(medium.Handle, 0xffffffff, 0, 0)
			if count != 1 {
				t.Fatalf("Shell 来源文件数=%d，期望 1", count)
			}
			length, _, _ := queryFile.Call(medium.Handle, 0, 0, 0)
			buffer := make([]uint16, length+1)
			queryFile.Call(medium.Handle, 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
			got := windows.UTF16ToString(buffer)
			wantFile, wantErr := os.Stat(sourcePath)
			gotFile, gotErr := os.Stat(got)
			if wantErr != nil || gotErr != nil || !os.SameFile(wantFile, gotFile) {
				t.Fatalf("Shell 文件身份不一致：来源=%q，实际=%q，错误=%v/%v", sourcePath, got, wantErr, gotErr)
			}
		}()
	}
}
