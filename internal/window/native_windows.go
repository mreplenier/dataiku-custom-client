//go:build windows

package window

import (
	"log"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// Open shows the UI in a WebView2 window with no title bar, and returns once
// it is closed.
//
// This path needs no C toolchain: go-webview2 reaches the Edge WebView2 runtime
// through syscalls, so the Windows build stays pure Go. The runtime ships with
// Windows 11 and with current Windows 10, but a machine without it must still
// get a working tool, hence the fallback rather than a hard failure.
//
// It must run on the goroutine locked to the main OS thread — Win32 message
// loops are thread-affine.
func Open(url string) error {
	// The size is given in logical pixels and scaled here, because the window is
	// created in physical ones and the process is now DPI-aware.
	width, height := windowSize(1440, 900)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		// Keeping the WebView focused matters more here than in a general-purpose
		// shell: every shortcut in the app is a keydown on the page.
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Dataiku",
			Width:  width,
			Height: height,
			// Center the window rather than letting Windows place it at a
			// cascade offset, which looks incidental on a wide monitor.
			Center: true,
		},
	})
	if w == nil {
		return ErrNoNativeWindow
	}
	defer w.Destroy()

	f := &win32Frame{view: w, hwnd: uintptr(w.Window())}
	// The window is painted light to begin with — the page's default — because
	// the theme it will settle on is only known once the page says.
	applyChrome(f.hwnd, true)
	f.takeCaption()

	// Bound functions are dispatched onto the message loop, which is what makes
	// it safe to touch the window from here.
	if err := w.Bind("dkuHostSend", f.onMessage); err != nil {
		log.Printf("dku: la page ne peut pas parler à la fenêtre : %v", err)
	}
	w.Init(hostScript(host{Platform: "windows", HitTest: hitTestPage, Edges: []string{"top"}},
		"m => window.dkuHostSend(m)"))
	w.Navigate(url)
	w.Run()
	return nil
}

var (
	procSetWindowLongPtrW      = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW        = user32.NewProc("CallWindowProcW")
	procSetWindowPos           = user32.NewProc("SetWindowPos")
	procIsZoomed               = user32.NewProc("IsZoomed")
	procShowWindow             = user32.NewProc("ShowWindow")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procReleaseCapture         = user32.NewProc("ReleaseCapture")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procGetDpiForWindow        = user32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi = user32.NewProc("GetSystemMetricsForDpi")
)

const (
	gwlpWndProc = ^uintptr(3) // GWLP_WNDPROC, -4

	wmSize             = 0x0005
	wmClose            = 0x0010
	wmNCCalcSize       = 0x0083
	wmNCLButtonDown    = 0x00A1
	wmPopupSystemMenu  = 0x0313
	sizeMaximized      = 2
	swMaximize         = 3
	swMinimize         = 6
	swRestore          = 9
	htCaption          = 2
	htTop              = 12
	htTopLeft          = 13
	htTopRight         = 14
	smCYFrame          = 33
	smCXPaddedBorder   = 92
	swpFrameChanged    = 0x0020
	swpNoMoveSizeOrder = 0x0001 | 0x0002 | 0x0004 | 0x0010 // NOSIZE, NOMOVE, NOZORDER, NOACTIVATE
)

// win32Frame is the one window of the process, found again by the window
// procedure, which Windows calls with nothing but the handle.
type win32Frame struct {
	view      webview2.WebView
	hwnd      uintptr
	prev      uintptr
	maximized bool
	gate      closeGate
	closing   bool
}

var frame *win32Frame

// takeCaption subclasses go-webview2's window so that its client area takes
// the whole window but for the left, right and bottom borders, which stay
// Windows' own: the edges a window is resized from, and DWM's shadow, are
// still the system's. The top border goes with the caption, so the page offers
// a strip of its top edge instead (frame.go, Edges).
//
// The page cannot answer WM_NCHITTEST — the WebView's own child window takes
// every press over it — so a press in the bar is turned into a move by the
// page asking for one, the way a caption would have started it. What is lost
// is Windows 11's snap layouts flyout over the maximise button; Win+Z still
// opens it, and a drag to the screen's edges still snaps.
func (f *win32Frame) takeCaption() {
	frame = f
	proc := windows.NewCallback(frameProc)
	f.prev, _, _ = procSetWindowLongPtrW.Call(f.hwnd, gwlpWndProc, proc)
	// The frame is only computed again when Windows is told it changed.
	_, _, _ = procSetWindowPos.Call(f.hwnd, 0, 0, 0, 0, 0, swpFrameChanged|swpNoMoveSizeOrder)
}

// frameProc takes lParam as a pointer so that the one message that carries a
// structure there can read it without a uintptr round trip.
func frameProc(hwnd, msg, wp uintptr, lp unsafe.Pointer) uintptr {
	f := frame
	switch msg {
	case wmNCCalcSize:
		if wp == 0 {
			break
		}
		// The first rectangle of NCCALCSIZE_PARAMS is the window's, which the
		// default handling shrinks to the client area. Its top is put back: no
		// caption, no top border.
		r := (*windows.Rect)(lp)
		top := r.Top
		f.callPrev(hwnd, msg, wp, lp)
		r.Top = top
		// A maximised window hangs its borders off the screen on every side;
		// the top one has to be taken back from the client area by hand.
		if f.isZoomed() {
			r.Top += f.frameThickness()
		}
		return 0
	case wmSize:
		ret := f.callPrev(hwnd, msg, wp, lp)
		if maximized := wp == sizeMaximized; maximized != f.maximized {
			f.maximized = maximized
			f.view.Eval(stateScript(maximized))
		}
		return ret
	case wmClose:
		// Alt+F4, the taskbar, the system menu: the page is asked first, since
		// it may hold unsaved work, unless it already said yes or never answered.
		if !f.closing && !f.gate.request() {
			f.view.Eval(closingScript)
			return 0
		}
	}
	return f.callPrev(hwnd, msg, wp, lp)
}

func (f *win32Frame) callPrev(hwnd, msg, wp uintptr, lp unsafe.Pointer) uintptr {
	r, _, _ := procCallWindowProcW.Call(f.prev, hwnd, msg, wp, uintptr(lp))
	return r
}

func (f *win32Frame) isZoomed() bool {
	r, _, _ := procIsZoomed.Call(f.hwnd)
	return r != 0
}

func (f *win32Frame) show(cmd uintptr) {
	_, _, _ = procShowWindow.Call(f.hwnd, cmd)
}

// frameThickness is the height of the top border the window would have had, at
// its monitor's scale.
func (f *win32Frame) frameThickness() int32 {
	if procGetDpiForWindow.Find() == nil && procGetSystemMetricsForDpi.Find() == nil {
		dpi, _, _ := procGetDpiForWindow.Call(f.hwnd)
		frameY, _, _ := procGetSystemMetricsForDpi.Call(smCYFrame, dpi)
		padding, _, _ := procGetSystemMetricsForDpi.Call(smCXPaddedBorder, dpi)
		return int32(frameY + padding)
	}
	return int32(systemMetric(smCYFrame) + systemMetric(smCXPaddedBorder))
}

// pointer is where the cursor is, packed as a message's lParam.
func pointer() uintptr {
	var p struct{ x, y int32 }
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return uintptr(uint16(p.x)) | uintptr(uint16(p.y))<<16
}

// startFrom hands the press under way to Windows as if it had landed on a
// non-client area: a caption for a move, a border for a resize. The WebView
// holds the mouse capture for its press, and gives it up first.
func (f *win32Frame) startFrom(hit uintptr) {
	_, _, _ = procReleaseCapture.Call()
	_, _, _ = procPostMessageW.Call(f.hwnd, wmNCLButtonDown, hit, pointer())
}

func (f *win32Frame) onMessage(m string) {
	kind, arg := splitMessage(m)
	switch kind {
	case "min":
		f.show(swMinimize)
	case "max":
		if f.isZoomed() {
			f.show(swRestore)
		} else {
			f.show(swMaximize)
		}
	case "close":
		f.closing = true
		_, _, _ = procPostMessageW.Call(f.hwnd, wmClose, 0, 0)
	case "stay":
		f.gate.stay()
	case "drag":
		f.startFrom(htCaption)
	case "resize":
		switch arg {
		case "top":
			f.startFrom(htTop)
		case "top-left":
			f.startFrom(htTopLeft)
		case "top-right":
			f.startFrom(htTopRight)
		}
	case "menu":
		_, _, _ = procPostMessageW.Call(f.hwnd, wmPopupSystemMenu, 0, pointer())
	case "open":
		openOutside(arg)
	case "theme":
		applyChrome(f.hwnd, arg != "dark")
	case "ready":
		f.view.Eval(stateScript(f.isZoomed()))
	}
}
