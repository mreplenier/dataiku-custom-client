//go:build windows

package window

import "os/exec"

// OpenBrowser hands url to the default browser.
func OpenBrowser(url string) error {
	// rundll32 avoids cmd.exe, whose `start` builtin would need the URL escaped
	// against its own metacharacters.
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
