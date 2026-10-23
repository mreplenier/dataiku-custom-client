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

// AppName is what the desktop knows the window by: the Wayland app id and X11
// class that match a launcher entry, the macOS menu and saved frame, the
// Chromium profile. Title is the name before the page sets its own. A build that
// is not the client (the demo) changes them, so that it neither groups with the
// client's icon in the dock nor shares its profile and saved position.
var (
	AppName = "dku"
	Title   = "Dataiku"
)

// ErrNoNativeWindow says that no native window could be created here, and that
// the caller should fall back to the next way of showing the interface.
var ErrNoNativeWindow = errors.New("native window unavailable")

// ErrNoChromium says that no Chromium-family browser is installed.
var ErrNoChromium = errors.New("no Chromium-family browser found")
