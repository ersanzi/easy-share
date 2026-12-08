//go:build windows

package desktopapp

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"

	"easyshare/internal/delivery"
	"easyshare/internal/winui"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// 头像只由 WebView 绘制，文件交接由同步 IDropTarget 完成。每个命中区是同一
// 窗口的透明子控件，避免快速松手时等待浏览器 dragover 的异步确认。
type memberOleTarget struct {
	raw     uintptr
	refs    atomic.Uint32
	host    *memberQuickHost
	hwnd    uintptr
	member  delivery.Member
	nonce   uint64
	allowed bool
}

type memberOleTargetVtbl struct{ query, add, release, enter, over, leave, drop uintptr }

var memberOleTargetIID = windows.GUID{Data1: 0x122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var memberOleUnknownIID = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var memberOle = windows.NewLazySystemDLL("ole32.dll")
var memberDropUser = windows.NewLazySystemDLL("user32.dll")
var memberOleTargets sync.Map // 原生地址只作查找键，不从 uintptr 还原 Go 堆指针。

var memberOleVtbl = makeMemberOleVtbl()

func makeMemberOleVtbl() memberOleTargetVtbl {
	v := memberOleTargetVtbl{
		query: windows.NewCallback(func(this, iid, output uintptr) uintptr {
			if iid == 0 || output == 0 {
				return 0x80004003
			}
			*(*uintptr)(unsafe.Pointer(output)) = 0
			id := *(*windows.GUID)(unsafe.Pointer(iid))
			if id != memberOleTargetIID && id != memberOleUnknownIID {
				return 0x80004002
			}
			target := lookupMemberOleTarget(this)
			if target == nil {
				return 0x80004003
			}
			*(*uintptr)(unsafe.Pointer(output)) = this
			target.refs.Add(1)
			return 0
		}),
		add: windows.NewCallback(func(this uintptr) uintptr {
			if target := lookupMemberOleTarget(this); target != nil {
				return uintptr(target.refs.Add(1))
			}
			return 0
		}),
		release: windows.NewCallback(func(this uintptr) uintptr {
			return releaseMemberOleTarget(this)
		}),
		leave: windows.NewCallback(func(this uintptr) uintptr {
			if target := lookupMemberOleTarget(this); target != nil {
				target.allowed = false
				target.host.highlightMember("")
			}
			return 0
		}),
	}
	// POINTL 在 64 位 ABI 中占一个参数，在 32 位 stdcall 中占两个；目标控件
	// 本身已确定接收成员，坐标只由系统命中判断，不从外部消息推导成员身份。
	if unsafe.Sizeof(uintptr(0)) == 8 {
		v.enter = windows.NewCallback(func(this, object, keys, point, effect uintptr) uintptr { return memberOleEnter(this, object, effect) })
		v.over = windows.NewCallback(func(this, keys, point, effect uintptr) uintptr { return memberOleOver(this, effect) })
		v.drop = windows.NewCallback(func(this, object, keys, point, effect uintptr) uintptr { return memberOleDrop(this, object, effect) })
	} else {
		v.enter = windows.NewCallback(func(this, object, keys, x, y, effect uintptr) uintptr { return memberOleEnter(this, object, effect) })
		v.over = windows.NewCallback(func(this, keys, x, y, effect uintptr) uintptr { return memberOleOver(this, effect) })
		v.drop = windows.NewCallback(func(this, object, keys, x, y, effect uintptr) uintptr { return memberOleDrop(this, object, effect) })
	}
	return v
}

func lookupMemberOleTarget(address uintptr) *memberOleTarget {
	value, _ := memberOleTargets.Load(address)
	target, _ := value.(*memberOleTarget)
	return target
}

func releaseMemberOleTarget(address uintptr) uintptr {
	target := lookupMemberOleTarget(address)
	if target == nil {
		return 0
	}
	count := target.refs.Add(^uint32(0))
	if count == 0 {
		memberOleTargets.Delete(address)
		memberOle.NewProc("CoTaskMemFree").Call(address)
	}
	return uintptr(count)
}

func (t *memberOleTarget) current() bool {
	return t.host.nativeTargetsReady() && t.nonce == t.host.nonce && t.member.UserID != "" && t.host.a.memberSession().Same(t.host.activeSession)
}

func (h *memberQuickHost) nativeTargetsReady() bool {
	return h.visible && h.renderedNonce == h.nonce && h.renderedPage == memberTargetPage(len(h.activeMembers), h.page)
}

func memberOleEffect(pointer uintptr, copy bool) {
	if pointer != 0 {
		*(*uint32)(unsafe.Pointer(pointer)) = 0
		if copy {
			*(*uint32)(unsafe.Pointer(pointer)) = 1
		}
	}
}

func memberOleEnter(this, object, effect uintptr) uintptr {
	t := lookupMemberOleTarget(this)
	if t == nil {
		memberOleEffect(effect, false)
		return 0
	}
	canCopy := effect != 0 && *(*uint32)(unsafe.Pointer(effect))&1 != 0
	t.allowed = canCopy && t.current() && memberOleHasFiles(object)
	memberOleEffect(effect, t.allowed)
	if t.allowed {
		t.host.highlightMember(t.member.UserID)
	}
	return 0
}

func memberOleOver(this, effect uintptr) uintptr {
	t := lookupMemberOleTarget(this)
	memberOleEffect(effect, t != nil && t.allowed && t.current())
	return 0
}

func memberOleDrop(this, object, effect uintptr) uintptr {
	t := lookupMemberOleTarget(this)
	memberOleEffect(effect, false)
	if t == nil || !t.allowed || !t.current() {
		return 0
	}
	t.allowed = false
	paths, err := memberOleFilePaths(object)
	if err != nil {
		t.host.a.reportError("读取拖入的成员文件", err)
		return 0
	}
	memberOleEffect(effect, true)
	t.host.enqueueNativeDrop(t.member, paths)
	return 0
}

type memberOleFormat struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}

func memberFileFormat() memberOleFormat {
	return memberOleFormat{format: 15, aspect: 1, index: -1, medium: 1}
}

func memberOleHasFiles(object uintptr) bool {
	if object == 0 {
		return false
	}
	format := memberFileFormat()
	vtbl := *(*[9]uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(object)))
	status, _, _ := edge.ComProc(vtbl[5]).Call(object, uintptr(unsafe.Pointer(&format)))
	return status == 0
}

// 仅接受系统 IDataObject 的 CF_HDROP；文本、网页 URL 与任意 JavaScript 路径
// 都不能成为本机发送文件。ReleaseStgMedium 按 COM 契约归还 HGLOBAL。
func memberOleFilePaths(object uintptr) ([]string, error) {
	if !memberOleHasFiles(object) {
		return nil, fmt.Errorf("请拖入本机文件")
	}
	format := memberFileFormat()
	medium := struct {
		typeID  uint32
		data    uintptr
		release uintptr
	}{}
	vtbl := *(*[9]uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(object)))
	status, _, _ := edge.ComProc(vtbl[3]).Call(object, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
	if int32(status) < 0 {
		return nil, fmt.Errorf("读取原生文件列表：0x%x", status)
	}
	defer memberOle.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&medium)))
	if medium.typeID != 1 || medium.data == 0 {
		return nil, fmt.Errorf("原生文件列表格式无效")
	}
	query := windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
	count, _, _ := query.Call(medium.data, uintptr(^uint32(0)), 0, 0)
	if count == 0 || count > 100 {
		return nil, fmt.Errorf("一次可发送 1 到 100 个文件")
	}
	paths := make([]string, 0, count)
	for index := uintptr(0); index < count; index++ {
		length, _, _ := query.Call(medium.data, index, 0, 0)
		if length == 0 || length > 32767 {
			return nil, fmt.Errorf("拖入文件的路径无效")
		}
		buffer := make([]uint16, length+1)
		copied, _, _ := query.Call(medium.data, index, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		path := windows.UTF16ToString(buffer)
		if copied != length || !filepath.IsAbs(path) {
			return nil, fmt.Errorf("拖入文件缺少完整的本机路径")
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func (h *memberQuickHost) createNativeDropTargets() error {
	for index := 0; index < 6; index++ {
		// 极低非零 alpha 保留系统命中区；alpha=0 会被 Windows 从拖放命中排除。
		hwnd, err := winui.CreateWindow(0x00080000, "STATIC", "", 0x40000000, 0, 0, 1, 1, h.hwnd.Load())
		if err != nil {
			return err
		}
		// COM 只持有原生分配的一字头（vtable）；Go 状态由地址表保管，最后一次
		// Release 才释放原生内存，避免回调把外部整数地址转换为 Go 堆指针。
		raw, _, _ := memberOle.NewProc("CoTaskMemAlloc").Call(unsafe.Sizeof(uintptr(0)))
		if raw == 0 {
			winui.DestroyWindow(hwnd)
			return fmt.Errorf("分配原生文件接收对象失败")
		}
		*(*uintptr)(unsafe.Pointer(raw)) = uintptr(unsafe.Pointer(&memberOleVtbl))
		target := &memberOleTarget{raw: raw, host: h, hwnd: hwnd}
		target.refs.Store(1)
		memberOleTargets.Store(raw, target)
		ok, _, err := memberDropUser.NewProc("SetLayeredWindowAttributes").Call(hwnd, 0, 1, 2)
		if ok == 0 {
			releaseMemberOleTarget(raw)
			winui.DestroyWindow(hwnd)
			return fmt.Errorf("创建原生文件命中区：%w", err)
		}
		status, _, _ := memberOle.NewProc("RegisterDragDrop").Call(hwnd, raw)
		if int32(status) < 0 {
			releaseMemberOleTarget(raw)
			winui.DestroyWindow(hwnd)
			return fmt.Errorf("登记成员文件接收入口：0x%x", status)
		}
		h.nativeTargets = append(h.nativeTargets, target)
	}
	return nil
}

func (h *memberQuickHost) closeNativeDropTargets() {
	h.visible = false
	for _, target := range h.nativeTargets {
		memberOle.NewProc("RevokeDragDrop").Call(target.hwnd)
		winui.DestroyWindow(target.hwnd)
		releaseMemberOleTarget(target.raw)
	}
	h.nativeTargets = nil
}

type memberTargetLayout struct {
	member                   delivery.Member
	left, top, width, height int32
}

func memberTargetLayouts(members []delivery.Member, page int, bounds winui.Rect) []memberTargetLayout {
	page = memberTargetPage(len(members), page)
	start := page * 6
	items := members[start:min(start+6, len(members))]
	layouts := make([]memberTargetLayout, 0, len(items))
	scaleX, scaleY := float64(bounds.Width())/380, float64(bounds.Height())/380
	for index, member := range items {
		angle := -math.Pi/2 + float64(index)*2*math.Pi/float64(len(items))
		x, y := math.Round(math.Cos(angle)*119), math.Round(math.Sin(angle)*113)
		layouts = append(layouts, memberTargetLayout{member: member,
			left: bounds.Left + int32(math.Round((190+x-42)*scaleX)), top: bounds.Top + int32(math.Round((190+y-40)*scaleY)),
			width: int32(math.Round(84 * scaleX)), height: int32(math.Round(80 * scaleY)),
		})
	}
	return layouts
}

func memberTargetPage(count, page int) int {
	pages := max(1, (count+5)/6)
	return ((page % pages) + pages) % pages
}

func (h *memberQuickHost) layoutNativeDropTargets() {
	if h.chromium == nil || h.chromium.GetController() == nil {
		return
	}
	bounds, err := h.chromium.GetController().GetBounds()
	if err != nil || bounds == nil {
		return
	}
	layouts := memberTargetLayouts(h.activeMembers, h.page, winui.Rect{Left: bounds.Left, Top: bounds.Top, Right: bounds.Right, Bottom: bounds.Bottom})
	for index, target := range h.nativeTargets {
		if !h.nativeTargetsReady() || index >= len(layouts) {
			winui.HideWindow(target.hwnd)
			target.member = delivery.Member{}
			target.allowed = false
			continue
		}
		layout := layouts[index]
		target.member, target.nonce, target.allowed = layout.member, h.nonce, false
		memberDropUser.NewProc("SetWindowPos").Call(target.hwnd, 0, uintptr(layout.left), uintptr(layout.top), uintptr(layout.width), uintptr(layout.height), 0x0010|0x0040)
	}
}

func (h *memberQuickHost) highlightMember(id string) {
	if h.chromium != nil {
		value, _ := json.Marshal(id)
		h.chromium.Eval("window.memberNativeHover&&window.memberNativeHover(" + string(value) + ")")
	}
}
