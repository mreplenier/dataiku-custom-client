// Package window puts dku's interface on screen: a native window of the
// platform's own WebView, a Chromium app window, or a tab in the default
// browser, in that order of preference.
//
// Open must be called from the main goroutine, locked to the main OS thread
// (runtime.LockOSThread in an init): GTK, AppKit and Win32 all drive their
// windows from the thread that created them, and AppKit only from the process's
// first thread.
package window

import "errors"

// ErrNoNativeWindow says that no native window could be created here, and that
// the caller should fall back to the next way of showing the interface.
var ErrNoNativeWindow = errors.New("native window unavailable")

// ErrNoChromium says that no Chromium-family browser is installed.
var ErrNoChromium = errors.New("no Chromium-family browser found")
