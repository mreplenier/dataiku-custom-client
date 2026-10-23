//go:build !windows

package window

import (
	"fmt"
	"os"
)

// These platforms hand every process the streams its parent gave it, and there is
// no equivalent of a GUI subsystem binary that has to go looking for a console.

// AttachConsole has nothing to do here: the streams are already the parent's.
func AttachConsole() bool { return true }

// ReportFatal says why the program stops, on the terminal that started it.
func ReportFatal(prog, msg string, _ bool) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", prog, msg)
}

// EnableDPIAwareness is a Windows notion; macOS and Linux scale their windows
// without the process having to opt in.
func EnableDPIAwareness() {}
