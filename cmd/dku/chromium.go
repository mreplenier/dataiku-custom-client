package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// Chromium's app mode is the first choice for the window: a frame with no tabs
// and no address bar, the page's own rendering engine on all three platforms,
// and no cgo — it is a process started like any other. The WebView2 window and
// the browser tab only come after it.

// chromiumCandidates lists where a Chromium-family browser lives, best first.
// Edge comes after Chrome and Chromium only because it is the one a Windows
// machine always has: picking it first would hide the others.
func chromiumCandidates(goos string, env func(string) string) (names, paths []string) {
	switch goos {
	case "windows":
		var roots []string
		for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if r := env(v); r != "" {
				roots = append(roots, r)
			}
		}
		for _, rel := range []string{
			`Google\Chrome\Application\chrome.exe`,
			`Chromium\Application\chrome.exe`,
			`Microsoft\Edge\Application\msedge.exe`,
			`BraveSoftware\Brave-Browser\Application\brave.exe`,
		} {
			for _, r := range roots {
				paths = append(paths, r+`\`+rel)
			}
		}
	case "darwin":
		apps := []string{"/Applications"}
		if home := env("HOME"); home != "" {
			apps = append(apps, home+"/Applications")
		}
		for _, app := range []string{
			"Google Chrome.app/Contents/MacOS/Google Chrome",
			"Chromium.app/Contents/MacOS/Chromium",
			"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"Brave Browser.app/Contents/MacOS/Brave Browser",
		} {
			for _, dir := range apps {
				paths = append(paths, dir+"/"+app)
			}
		}
	default:
		names = []string{
			"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
			"microsoft-edge", "microsoft-edge-stable", "brave-browser",
		}
	}
	return names, paths
}

// findChromium returns the first candidate that exists, or "" when none does.
func findChromium(goos string, env func(string) string, lookPath func(string) (string, error), exists func(string) bool) string {
	names, paths := chromiumCandidates(goos, env)
	for _, n := range names {
		if p, err := lookPath(n); err == nil {
			return p
		}
	}
	for _, p := range paths {
		if exists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

var errNoChromium = errors.New("no Chromium-family browser found")

// chromiumArgs is the command line for an app window on url, in its own profile.
func chromiumArgs(url, profile string) []string {
	return []string{
		"--app=" + url,
		// A profile of its own, so that the window opens as a window of dku and
		// not as a new tab handed to the person's running browser, which is what
		// --app does when it lands on a profile already in use.
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--window-size=1440,900",
		// Linux window managers group windows by WM_CLASS: without it, dku's
		// window would stack under the browser's icon in the dock.
		"--class=dku",
	}
}

// chromiumProfile is where the app window keeps its profile. The cache
// directory, because nothing in it matters: the interface's state is on the
// server, and losing the profile costs a window position.
func chromiumProfile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "dku", "chromium")
}

// useSystemFrame turns off Chromium's own window frame in the profile, so that
// on Linux the window gets the desktop's title bar rather than the one Chromium
// paints itself — a globe, the page title and a lone close button, which sits
// beside GNOME's windows as a foreign object. There is no command-line switch
// for it, only the profile preference behind "Use system title bar and
// borders".
//
// The file is merged, not replaced: Chromium keeps its own state in it, and the
// window's remembered position is part of that. It is written beside the
// Preferences file and renamed over it so that a Chromium reading it at the same
// moment sees either version whole.
func useSystemFrame(profile string) error {
	dir := filepath.Join(profile, "Default")
	path := filepath.Join(dir, "Preferences")
	prefs := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &prefs); err != nil {
			// A file that does not parse is Chromium's to repair; overwriting it
			// would throw away whatever it was in the middle of writing.
			return fmt.Errorf("préférences illisibles : %w", err)
		}
	}
	browser, _ := prefs["browser"].(map[string]any)
	if browser == nil {
		browser = map[string]any{}
	}
	if v, ok := browser["custom_chrome_frame"].(bool); ok && !v {
		return nil
	}
	browser["custom_chrome_frame"] = false
	prefs["browser"] = browser

	out, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".dku"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// A Chromium launched onto a profile that another of its processes already
// holds hands the window over to that process and exits at once. Only an exit
// later than this says that the window itself has closed.
const handoffWindow = 3 * time.Second

// openChromium starts an app window on url. The returned channel closes when
// the window is known to be closed; it stays open when the process handed the
// window to another one, whose pages the server's presence count then follows.
func openChromium(url string) (<-chan struct{}, error) {
	bin := findChromium(runtime.GOOS, os.Getenv, exec.LookPath, fileExists)
	if bin == "" {
		return nil, errNoChromium
	}
	profile := chromiumProfile()
	if runtime.GOOS == "linux" {
		// A frame left as Chromium paints it is cosmetic, so a profile that
		// cannot be written to must not stop the window opening.
		if err := useSystemFrame(profile); err != nil {
			log.Printf("dku: barre de titre du système indisponible : %v", err)
		}
	}
	cmd := exec.Command(bin, chromiumArgs(url, profile)...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s : %w", bin, err)
	}
	started := time.Now()
	closed := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		if time.Since(started) >= handoffWindow {
			close(closed)
		}
	}()
	return closed, nil
}
