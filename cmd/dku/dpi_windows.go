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

import (
	"math"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiAwareness        = shcore.NewProc("SetProcessDpiAwareness")
)

// dpiAwarenessContextPerMonitorV2 is DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2,
// passed as the pseudo-handle -4. Per-monitor rather than system-wide so the
// window stays sharp when it is dragged onto a second screen at another scale,
// instead of only on the one it opened on.
const dpiAwarenessContextPerMonitorV2 = ^uintptr(3)

const processPerMonitorDPIAware = 2

const (
	smCXScreen = 0
	smCYScreen = 1
)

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

// systemScale reports the primary monitor's scale factor, 1 meaning 96 DPI.
func systemScale() float64 {
	if procGetDpiForSystem.Find() != nil {
		return 1
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		return 1
	}
	return float64(dpi) / 96
}

// windowSize scales an intended window size onto the actual display. The values
// go-webview2 hands to CreateWindowExW are physical pixels, and now that the
// process is DPI-aware they are no longer virtualised — so a flat 1440x900 would
// open a third too small on a 150% screen. The clamp keeps the result inside a
// small laptop panel.
func windowSize(logicalW, logicalH int) (uint, uint) {
	scale := systemScale()
	w := float64(logicalW) * scale
	h := float64(logicalH) * scale
	if sw := systemMetric(smCXScreen); sw > 0 {
		w = math.Min(w, float64(sw)*0.92)
	}
	if sh := systemMetric(smCYScreen); sh > 0 {
		h = math.Min(h, float64(sh)*0.90)
	}
	return uint(w), uint(h)
}

func systemMetric(index int) int {
	if procGetSystemMetrics.Find() != nil {
		return 0
	}
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}
