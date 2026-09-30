//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"runtime"
)

// errNoNativeWindow signals that a native window could not be created and the
// caller should fall back to the browser.
var errNoNativeWindow = errors.New("native window unavailable")

// nativeWindowExpected is false here: the browser is these platforms' window.
const nativeWindowExpected = false

// openWindow always reports that no native window is available on these
// platforms.
//
// A macOS or Linux WebView binding needs cgo (Objective-C and GTK respectively),
// and the workstation this is developed on has no C toolchain, so those builds
// are produced on their own platform's CI runner. Until that is wired up, the
// browser path is the supported one here — and it runs the same frontend, so
// nothing but the window frame differs.
func openWindow(string) error {
	return errNoNativeWindow
}

func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
