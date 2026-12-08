//go:build windows

package desktopapp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"easyshare/internal/delivery"
	"easyshare/internal/winui"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var memberMessageBeep = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBeep")

func playMemberDeliverySound() { memberMessageBeep.Call(0x40) }

const memberQuickClass = "EasyShareMemberRing"
const memberQuickClose = winui.WMApp + 314

var memberQuickClassOnce sync.Once
var memberQuickClassErr error
var memberQuickMu sync.Mutex
var memberQuickHosts = map[*App]*memberQuickHost{}
var memberQuickWindows = map[uintptr]*memberQuickHost{}
var memberKeyState = windows.NewLazySystemDLL("user32.dll").NewProc("GetAsyncKeyState")

type memberQuickHost struct {
	a             *App
	ctx           context.Context
	cancel        context.CancelFunc
	done          chan struct{}
	hwnd          atomic.Uintptr
	chromium      *edge.Chromium
	nativeTargets []*memberOleTarget
	cacheMu       sync.RWMutex
	members       []delivery.Member
	cacheSession  delivery.Session
	settings      delivery.Settings
	activeSession delivery.Session
	activeMembers []delivery.Member
	gesture       delivery.DragGesture
	visible       bool
	nonce         uint64
	page          int
	renderedNonce uint64
	renderedPage  int
	lastTab       bool
	releaseAt     time.Time
}

func startMemberQuickSend(a *App) {
	memberQuickMu.Lock()
	defer memberQuickMu.Unlock()
	if memberQuickHosts[a] != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.knowledgeContext())
	host := &memberQuickHost{a: a, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	memberQuickHosts[a] = host
	ensurePanelServer(a)
	go host.refreshMembers()
	go host.run()
}
func stopMemberQuickSend(a *App) {
	memberQuickMu.Lock()
	host := memberQuickHosts[a]
	delete(memberQuickHosts, a)
	memberQuickMu.Unlock()
	if host == nil {
		return
	}
	host.cancel()
	if hwnd := host.hwnd.Load(); hwnd != 0 {
		winui.PostMessage(hwnd, memberQuickClose, 0, 0)
	}
	select {
	case <-host.done:
	case <-time.After(3 * time.Second):
		a.logger.Printf("成员圆环窗口等待关闭")
	}
}
func syncMemberQuickSettings(a *App, settings delivery.Settings) {
	memberQuickMu.Lock()
	host := memberQuickHosts[a]
	memberQuickMu.Unlock()
	if host != nil {
		host.cacheMu.Lock()
		host.settings = settings
		host.cacheMu.Unlock()
	}
}
func (h *memberQuickHost) refreshMembers() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		session := h.a.memberSession()
		if session.Token != "" {
			settings, settingsErr := h.a.MemberSettings()
			if settingsErr == nil {
				h.cacheMu.Lock()
				h.settings = settings
				h.cacheMu.Unlock()
				if settings.QuickSend {
					members, err := h.a.MemberList("")
					if err == nil && h.a.memberSession().Same(session) {
						h.cacheMu.Lock()
						h.members = members
						h.cacheSession = session
						h.cacheMu.Unlock()
					}
				}
			}
		}
		select {
		case <-h.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (h *memberQuickHost) run() {
	h.runWithReady(nil)
}

// ready 在 UI 线程导航完成后调用，供原生表面验收复用同一窗口实现。
func (h *memberQuickHost) runWithReady(ready func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.done)
	if err := winui.InitCOMForUIThread(); err != nil {
		h.a.reportError("成员圆环 COM", err)
		return
	}
	defer windows.CoUninitialize()
	status, _, _ := memberOle.NewProc("OleInitialize").Call(0)
	if int32(status) < 0 {
		h.a.reportError("成员圆环 OLE", fmt.Errorf("OleInitialize：0x%x", status))
		return
	}
	defer memberOle.NewProc("OleUninitialize").Call()
	memberQuickClassOnce.Do(func() {
		name, _ := windows.UTF16PtrFromString(memberQuickClass)
		memberQuickClassErr = winui.RegisterClass(&winui.WndClassEx{
			WndProc: windows.NewCallback(memberQuickWndProc), Instance: winui.GetModuleHandle(), ClassName: name,
		})
	})
	if memberQuickClassErr != nil {
		h.a.reportError("成员圆环窗口类", memberQuickClassErr)
		return
	}
	hwnd, err := winui.CreateWindow(winui.WSExToolWindow|winui.WSExTopMost, memberQuickClass, "发送给成员", winui.WSPopup|winui.WSClipChildren, -32000, -32000, 380, 380, 0)
	if err != nil {
		h.a.reportError("成员圆环窗口", err)
		return
	}
	h.hwnd.Store(hwnd)
	memberQuickMu.Lock()
	memberQuickWindows[hwnd] = h
	memberQuickMu.Unlock()
	defer func() {
		winui.KillTimer(hwnd, 1)
		h.closeNativeDropTargets()
		if h.chromium != nil {
			_ = winui.CloseWebViewController(h.chromium.GetController())
			h.chromium.ShuttingDown()
			h.chromium = nil
		}
		memberQuickMu.Lock()
		delete(memberQuickWindows, hwnd)
		memberQuickMu.Unlock()
		winui.DestroyWindow(hwnd)
		h.hwnd.Store(0)
	}()
	chromium := edge.NewChromium()
	chromium.DataPath = filepath.Join(filepath.Dir(h.a.configPath), "webview2-member-ring")
	if err = os.MkdirAll(chromium.DataPath, 0o700); err != nil {
		h.a.reportError("成员圆环缓存", err)
		return
	}
	var embedErr error
	chromium.SetErrorCallback(func(err error) {
		if embedErr == nil {
			embedErr = err
		}
	})
	chromium.MessageCallback = h.message
	chromium.MessageWithAdditionalObjectsCallback = h.message
	if ready != nil {
		chromium.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) { ready() }
	}
	chromium.Embed(hwnd)
	if embedErr != nil || chromium.GetController() == nil {
		if embedErr == nil {
			embedErr = fmt.Errorf("WebView2 控制器未就绪")
		}
		h.a.reportError("成员圆环 WebView2", embedErr)
		return
	}
	h.chromium = chromium
	if err = h.createNativeDropTargets(); err != nil {
		h.a.reportError("成员原生接收入口", err)
		return
	}
	chromium.SetBackgroundColour(0, 0, 0, 0)
	winui.ExtendTransparentFrame(hwnd)
	chromium.Resize()
	_ = chromium.Show()
	_ = chromium.AllowExternalDrag(true)
	chromium.Navigate(h.a.panelBase + "/member-quick")
	winui.SetTimer(hwnd, 1, 20)
	if h.ctx.Err() != nil {
		return
	}
	winui.RunMessageLoop()
}
func memberKeyDown(key uintptr) bool {
	value, _, _ := memberKeyState.Call(key)
	return uint16(value)&0x8000 != 0
}
func memberModifier(key string) bool {
	switch key {
	case "Alt":
		return memberKeyDown(0x12)
	case "Shift":
		return memberKeyDown(0x10)
	case "Command":
		return memberKeyDown(0x5b) || memberKeyDown(0x5c)
	default:
		return memberKeyDown(0x11)
	}
}
func (h *memberQuickHost) tick() {
	if h.ctx.Err() != nil {
		winui.PostQuitMessage(0)
		return
	}
	h.cacheMu.RLock()
	session := h.cacheSession
	settings := h.settings
	members := append([]delivery.Member(nil), h.members...)
	h.cacheMu.RUnlock()
	if !settings.QuickSend || !h.a.memberSession().Same(session) {
		if h.visible {
			h.hide(true)
		}
		return
	}
	point := winui.GetCursorPos()
	left := memberKeyDown(1)
	escape := memberKeyDown(0x1b)
	show, hide := h.gesture.Step(left, memberModifier(settings.Shortcut), escape, point.X, point.Y, 8)
	if show {
		h.activeSession = session
		h.show(point, members)
	}
	if hide && h.visible {
		if escape {
			h.hide(true)
		} else {
			h.releaseAt = time.Now().Add(350 * time.Millisecond)
		}
	}
	if h.visible && !h.releaseAt.IsZero() && time.Now().After(h.releaseAt) {
		h.hide(false)
	}
	tab := memberKeyDown(9)
	if h.visible && tab && !h.lastTab {
		h.page++
		h.chromium.Eval(fmt.Sprintf("window.memberNativePage&&window.memberNativePage(%d)", h.page))
		h.layoutNativeDropTargets()
	}
	h.lastTab = tab
}
func (h *memberQuickHost) show(point winui.Point, members []delivery.Member) {
	h.activeMembers = append([]delivery.Member(nil), members...)
	h.nonce++
	h.page = 0
	h.releaseAt = time.Time{}
	data, _ := json.Marshal(map[string]any{"members": members, "nonce": h.nonce})
	h.chromium.Eval("window.memberNativeConfig&&window.memberNativeConfig(" + string(data) + ")")
	dpi := winui.DpiForWindow(h.hwnd.Load())
	size := int32(380) * dpi / 96
	work := winui.WorkAreaForRect(winui.Rect{Left: point.X, Top: point.Y, Right: point.X + 1, Bottom: point.Y + 1})
	x, y := clampToWork(point.X-size/2, point.Y-size/2, size, size, work)
	winui.MoveWindowTopMost(h.hwnd.Load(), x, y, size, size)
	h.chromium.Resize()
	winui.ShowWindowNoActivate(h.hwnd.Load())
	h.visible = true
	h.layoutNativeDropTargets()
}
func (h *memberQuickHost) hide(invalidate bool) {
	if invalidate {
		h.nonce++
	}
	h.visible = false
	h.layoutNativeDropTargets()
	h.releaseAt = time.Time{}
	winui.HideWindow(h.hwnd.Load())
}
func (h *memberQuickHost) drop(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
	source, sourceErr := args.GetSource()
	if sourceErr != nil || source != h.a.panelBase+"/member-quick" {
		return
	}
	var unquoted string
	if json.Unmarshal([]byte(message), &unquoted) == nil {
		message = unquoted
	}
	var event struct {
		Type      string `json:"type"`
		Recipient string `json:"recipient"`
		Nonce     uint64 `json:"nonce"`
	}
	if json.Unmarshal([]byte(message), &event) != nil || event.Type != "member-drop" || event.Nonce != h.nonce || !h.a.memberSession().Same(h.activeSession) {
		return
	}
	var member delivery.Member
	for _, candidate := range h.activeMembers {
		if candidate.UserID == event.Recipient {
			member = candidate
			break
		}
	}
	if member.UserID == "" {
		return
	}
	objects, err := args.GetAdditionalObjects()
	if err != nil || objects == nil {
		return
	}
	defer objects.Release()
	count, err := objects.GetCount()
	if err != nil || count == 0 || count > 100 {
		return
	}
	paths := make([]string, 0, count)
	for index := uint32(0); index < count; index++ {
		raw, err := objects.GetValueAtIndex(index)
		if err != nil || raw == nil {
			continue
		}
		path, pathErr := memberWebViewFilePath(unsafe.Pointer(raw))
		if pathErr == nil && path != "" {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return
	}
	h.enqueueNativeDrop(member, paths)
}

// 只有本页确认头像完成渲染后才启用对应原生命中区，防止成员换序时旧头像
// 与新接收目标在一帧内不一致。消息只确认世代/页码，不能写入成员或文件身份。
func (h *memberQuickHost) message(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
	source, err := args.GetSource()
	if err != nil || source != h.a.panelBase+"/member-quick" {
		return
	}
	var unquoted string
	if json.Unmarshal([]byte(message), &unquoted) == nil {
		message = unquoted
	}
	var rendered struct {
		Type  string `json:"type"`
		Nonce uint64 `json:"nonce"`
		Page  int    `json:"page"`
	}
	if json.Unmarshal([]byte(message), &rendered) == nil && rendered.Type == "member-rendered" {
		if rendered.Nonce == h.nonce && rendered.Page == memberTargetPage(len(h.activeMembers), h.page) {
			h.renderedNonce, h.renderedPage = rendered.Nonce, rendered.Page
			h.layoutNativeDropTargets()
		}
		return
	}
	h.drop(message, sender, args)
}

func (h *memberQuickHost) enqueueNativeDrop(member delivery.Member, paths []string) {
	if !h.visible || !h.a.memberSession().Same(h.activeSession) {
		return
	}
	h.hide(true)
	session := h.activeSession
	go func() {
		if !h.a.memberSession().Same(session) {
			return
		}
		if _, err := h.a.memberSendExpected(session, member, paths); err != nil {
			h.a.reportError("快捷发送", err)
			h.a.showWindow()
			h.a.emitKnowledgeEvent("delivery:open-picker", map[string]any{"ownerId": session.UserID, "paths": paths})
		}
	}()
}
func memberQuickWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	memberQuickMu.Lock()
	host := memberQuickWindows[hwnd]
	memberQuickMu.Unlock()
	if host != nil {
		switch msg {
		case 0x0113:
			host.tick()
			return 0
		case memberQuickClose:
			winui.PostQuitMessage(0)
			return 0
		case winui.WMDPIChanged:
			if lParam != 0 {
				suggested := (*winui.Rect)(unsafe.Pointer(lParam))
				work := winui.WorkAreaForRect(*suggested)
				x, y := clampToWork(suggested.Left, suggested.Top, suggested.Width(), suggested.Height(), work)
				winui.MoveWindowTopMost(hwnd, x, y, suggested.Width(), suggested.Height())
			}
			if host.chromium != nil {
				host.chromium.Resize()
				host.layoutNativeDropTargets()
			}
			return 0
		case winui.WMSize:
			if host.chromium != nil {
				host.chromium.Resize()
				host.layoutNativeDropTargets()
			}
			return 0
		case 0x0021: // WM_MOUSEACTIVATE：圆环不抢走源应用的拖动焦点。
			return 3
		}
	}
	return winui.DefWindowProc(hwnd, msg, wParam, lParam)
}
