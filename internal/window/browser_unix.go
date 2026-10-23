//go:build !windows

package window

import (
	"os/exec"
	"runtime"
)

// OpenBrowser hands url to the default browser.
func OpenBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
