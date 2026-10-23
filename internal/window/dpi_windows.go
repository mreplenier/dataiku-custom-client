//go:build windows

package window

import (
	"math"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")

	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

const (
	smCXScreen = 0
	smCYScreen = 1
)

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
