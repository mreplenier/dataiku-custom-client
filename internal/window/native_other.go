//go:build !windows

package window

// Open always reports that no native window is available on these platforms.
//
// A macOS or Linux WebView binding needs cgo (Objective-C and GTK respectively),
// and the workstation this is developed on has no C toolchain, so those builds
// are produced on their own platform's CI runner. Until that is wired up, the
// browser path is the supported one here — and it runs the same frontend, so
// nothing but the window frame differs.
func Open(string) error {
	return ErrNoNativeWindow
}
