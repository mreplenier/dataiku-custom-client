//go:build windows

package main

import (
	"errors"
	"log"
	"os/exec"

	"github.com/jchv/go-webview2"
)

// errNoNativeWindow signals that a native window could not be created and the
// caller should fall back to the browser.
var errNoNativeWindow = errors.New("native window unavailable")

// nativeWindowExpected is true here: falling back to the browser means the
// WebView2 runtime is missing, which is worth a line in the journal.
const nativeWindowExpected = true

// openWindow shows the UI in a WebView2 window.
//
// This path needs no C toolchain: go-webview2 reaches the Edge WebView2 runtime
// through syscalls, so the Windows build stays pure Go. The runtime ships with
// Windows 11 and with current Windows 10, but a machine without it must still
// get a working tool, hence the fallback rather than a hard failure.
//
// It blocks until the user closes the window, and must run on the goroutine
// locked to the main OS thread — Win32 message loops are thread-affine.
func openWindow(url string) error {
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
		return errNoNativeWindow
	}
	defer w.Destroy()

	hwnd := uintptr(w.Window())
	// The window is painted light to begin with — the page's default — because
	// the theme it will settle on lives in its own storage and is not knowable
	// from here. The page calls straight back on load, so a dark session corrects
	// the frame within its first paint rather than showing a light caption for
	// the session.
	applyChrome(hwnd, true)

	// Bound functions are dispatched onto the message loop, which is what makes
	// it safe to touch the window from here. A binding failure costs the title
	// bar its colours and nothing else, so it must not stop the window opening.
	if err := w.Bind("dkuSetChromeTheme", func(theme string) {
		applyChrome(hwnd, theme == "light")
	}); err != nil {
		log.Printf("dku: thème de la barre de titre indisponible : %v", err)
	}

	w.Navigate(url)
	w.Run()
	return nil
}

func openBrowser(url string) error {
	// rundll32 avoids cmd.exe, whose `start` builtin would need the URL escaped
	// against its own metacharacters.
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
