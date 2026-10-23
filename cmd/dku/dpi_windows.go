//go:build windows

package main

// A process that never declares its DPI awareness is rendered by Windows at
// 96 DPI and then bitmap-stretched up to the monitor's real scale. Everything
// goes soft together: text, borders, and the flow canvas. The canvas is the
// clearest case — the WebView reports devicePixelRatio 1, the renderer sizes its
// backing store from that and draws a perfectly sharp 1x image, and the OS
// blurs it on the way to the screen. Declaring awareness is what makes
// devicePixelRatio tell the truth; the renderer already does the right thing
// with it.
//
// go-webview2 does none of this, so it has to happen here.

import "golang.org/x/sys/windows"

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareness        = shcore.NewProc("SetProcessDpiAwareness")
)

// dpiAwarenessContextPerMonitorV2 is DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2,
// passed as the pseudo-handle -4. Per-monitor rather than system-wide so the
// window stays sharp when it is dragged onto a second screen at another scale,
// instead of only on the one it opened on.
const dpiAwarenessContextPerMonitorV2 = ^uintptr(3)

const processPerMonitorDPIAware = 2

// enableDPIAwareness tries the three generations of this API newest first. The
// older two are kept because the newest needs Windows 10 1703: on anything
// earlier, system-wide awareness is still far better than none.
//
// It must run before the process opens its first window — awareness is fixed at
// that moment and cannot be changed afterwards.
func enableDPIAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		// Returns BOOL: non-zero on success.
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorV2); r != 0 {
			return
		}
	}
	if procSetProcessDpiAwareness.Find() == nil {
		// Returns an HRESULT, so success is zero here rather than non-zero.
		if r, _, _ := procSetProcessDpiAwareness.Call(processPerMonitorDPIAware); r == 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}
