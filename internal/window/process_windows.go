//go:build windows

package window

// The binary is linked with -H=windowsgui so that double-clicking it opens the
// window and nothing else. Without that flag Windows hands the process a console
// and a black rectangle appears next to the window for as long as it runs.
//
// The flag costs the process its standard streams: they are bound at startup to
// handles that do not exist, so everything `dku instances` prints would go
// nowhere. AttachConsole buys back both behaviours. Started from a
// terminal, the process borrows that terminal's console and rebinds its streams
// onto it. Started by a double-click there is no parent console, the call fails,
// and the GUI path takes over — which is exactly the distinction we want, drawn
// by the OS rather than guessed at from the arguments.

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procMessageBoxW   = user32.NewProc("MessageBoxW")
)

// attachParentProcess is ATTACH_PARENT_PROCESS, (DWORD)-1.
const attachParentProcess = ^uintptr(0)

// AttachConsole rebinds the standard streams onto the terminal that started the
// process, and reports whether there was one.
func AttachConsole() bool {
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		return false
	}
	// Only a stream that has nowhere to go is rebound. A stream Windows already
	// gave us is a redirection the user asked for — `dku projects > list.txt`
	// hands the process a real file handle even with no console of its own, and
	// pointing that at CONOUT$ would send the output to the terminal and leave
	// the file empty.
	if !stdHandleUsable(windows.STD_OUTPUT_HANDLE) {
		if f, err := openConsoleFile(windows.STD_OUTPUT_HANDLE); err == nil {
			os.Stdout = f
		}
	}
	if !stdHandleUsable(windows.STD_ERROR_HANDLE) {
		if f, err := openConsoleFile(windows.STD_ERROR_HANDLE); err == nil {
			os.Stderr = f
		}
	}
	return true
}

// stdHandleUsable reports whether Windows handed the process a working handle for
// one of the standard streams. A GUI-subsystem binary started from Explorer gets
// nothing; one whose output was redirected gets a real handle.
func stdHandleUsable(std uint32) bool {
	h, err := windows.GetStdHandle(std)
	return err == nil && h != 0 && h != windows.InvalidHandle
}

// openConsoleFile opens the console's output pseudo-file and installs it as the
// given standard handle, so that code writing to os.Stderr and code asking
// Windows for the error handle land in the same place.
func openConsoleFile(std uint32) (*os.File, error) {
	name, err := windows.UTF16PtrFromString("CONOUT$")
	if err != nil {
		return nil, err
	}
	// CONOUT$ insists on read-write access even when it will only be written to.
	h, err := windows.CreateFile(name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	if err := windows.SetStdHandle(std, h); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), "CONOUT$"), nil
}

// ReportFatal puts an error somewhere the user can actually see it. With a
// console that is stderr as usual; without one, stderr goes nowhere and a dialog
// is the only honest option — a GUI process that fails in silence looks broken
// rather than misconfigured.
func ReportFatal(prog, msg string, hasConsole bool) {
	if hasConsole {
		fmt.Fprintf(os.Stderr, "%s: %s\n", prog, msg)
		return
	}
	const mbIconError = 0x10
	text, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	title, err := windows.UTF16PtrFromString(prog)
	if err != nil {
		return
	}
	_, _, _ = procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError)
}
