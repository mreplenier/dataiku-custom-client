//go:build windows

package window

// The window has no caption (native_windows.go), but DWM still draws its
// border, its rounded corners and the colours of the system menu, and the
// default ones are light grey around whatever the page shows. Painting them in
// the app's own colours makes the frame stop announcing itself.
//
// The colours follow the page's theme, which is why this is called again when
// the page says it changed: a light interface inside a near-black border looks
// like two applications stacked on top of each other.

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

// DWM attribute ids. Each is set independently because an id the running build
// of Windows does not recognise fails on its own without taking the others with
// it — the colour attributes are Windows 11 21H2 and up, dark mode is older.
const (
	dwmUseImmersiveDarkMode   = 20
	dwmWindowCornerPreference = 33
	dwmBorderColor            = 34
	dwmCaptionColor           = 35
	dwmTextColor              = 36
)

const dwmCornerRound = 2

// COLORREF packs a colour as 0x00BBGGRR, so these are the CSS tokens with their
// bytes reversed: --bg for the caption and the border it shares with the page,
// --text-dim for the title, which should sit back rather than compete with the
// content.
const (
	darkCaptionColorRef = 0x00110F0E // --bg         #0e0f11
	darkTitleColorRef   = 0x00A89F9B // --text-dim   #9b9fa8

	lightCaptionColorRef = 0x00FAFAFA // --bg         #fafafa
	lightTitleColorRef   = 0x006B635F // --text-dim   #5f636b
)

// applyChrome recolours a window's non-client area for the given theme. It is
// called after the window exists, since every one of these attributes is set on
// an HWND, and again whenever the page switches theme.
//
// It must run on the thread that owns the window. The frontend reaches it
// through a webview binding, whose callbacks are dispatched onto the message
// loop, so that holds.
func applyChrome(hwnd uintptr, light bool) {
	if hwnd == 0 || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	set := func(attr uintptr, value uint32) {
		_, _, _ = procDwmSetWindowAttribute.Call(
			hwnd, attr, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	}

	caption, title := uint32(darkCaptionColorRef), uint32(darkTitleColorRef)
	dark := uint32(1)
	if light {
		caption, title = lightCaptionColorRef, lightTitleColorRef
		dark = 0
	}

	// Dark mode goes first: it decides how the minimise, maximise and close
	// glyphs are drawn, which the colour attributes below cannot reach.
	set(dwmUseImmersiveDarkMode, dark)
	set(dwmCaptionColor, caption)
	set(dwmBorderColor, caption)
	set(dwmTextColor, title)
	set(dwmWindowCornerPreference, dwmCornerRound)
}
