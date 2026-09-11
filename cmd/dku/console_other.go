//go:build !windows

package main

import (
	"fmt"
	"os"
)

// These platforms hand every process the streams its parent gave it, and there is
// no equivalent of a GUI subsystem binary that has to go looking for a console.

func attachParentConsole() bool { return true }

func reportFatal(msg string, _ bool) {
	fmt.Fprintf(os.Stderr, "dku: %s\n", msg)
}

// enableDPIAwareness is a Windows notion; macOS and Linux scale their windows
// without the process having to opt in.
func enableDPIAwareness() {}
