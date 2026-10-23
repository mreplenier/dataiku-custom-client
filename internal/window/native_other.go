//go:build !windows && !linux && !darwin

package window

// Open reports that no native window is available: the BSDs have the Chromium
// window and the browser.
func Open(string) error {
	return ErrNoNativeWindow
}
