package window

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestChromeIsPreferredToEdgeOnWindows(t *testing.T) {
	env := func(k string) string {
		return map[string]string{"ProgramFiles": `C:\PF`, "LocalAppData": `C:\L`}[k]
	}
	installed := map[string]bool{
		`C:\PF\Microsoft\Edge\Application\msedge.exe`: true,
		`C:\L\Google\Chrome\Application\chrome.exe`:   true,
	}
	noPath := func(string) (string, error) { return "", errors.New("absent") }
	got := findChromium("windows", env, noPath, func(p string) bool { return installed[p] })
	if want := `C:\L\Google\Chrome\Application\chrome.exe`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNoChromiumGivesNothing(t *testing.T) {
	noPath := func(string) (string, error) { return "", errors.New("absent") }
	for _, goos := range []string{"linux", "darwin", "windows"} {
		if got := findChromium(goos, func(string) string { return "" }, noPath, func(string) bool { return false }); got != "" {
			t.Errorf("%s: got %q", goos, got)
		}
	}
}

func TestLinuxFindsChromiumOnThePath(t *testing.T) {
	lookPath := func(n string) (string, error) {
		if n == "chromium-browser" {
			return "/usr/bin/chromium-browser", nil
		}
		return "", errors.New("absent")
	}
	if got := findChromium("linux", func(string) string { return "" }, lookPath, func(string) bool { return false }); got != "/usr/bin/chromium-browser" {
		t.Fatalf("got %q", got)
	}
}

func readPrefs(t *testing.T, profile string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(profile, "Default", "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestASystemFrameIsAskedOfAFreshProfile(t *testing.T) {
	profile := t.TempDir()
	if err := useSystemFrame(profile); err != nil {
		t.Fatal(err)
	}
	browser, _ := readPrefs(t, profile)["browser"].(map[string]any)
	if browser["custom_chrome_frame"] != false {
		t.Fatalf("browser = %v", browser)
	}
}

func TestASystemFrameKeepsWhatChromiumAlreadyStored(t *testing.T) {
	profile := t.TempDir()
	dir := filepath.Join(profile, "Default")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"browser":{"window_placement":{"left":10},"custom_chrome_frame":true},"intl":{"x":1}}`
	if err := os.WriteFile(filepath.Join(dir, "Preferences"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := useSystemFrame(profile); err != nil {
		t.Fatal(err)
	}
	prefs := readPrefs(t, profile)
	browser := prefs["browser"].(map[string]any)
	if browser["custom_chrome_frame"] != false {
		t.Fatalf("browser = %v", browser)
	}
	if _, ok := browser["window_placement"]; !ok {
		t.Fatal("the stored window placement was lost")
	}
	if _, ok := prefs["intl"]; !ok {
		t.Fatal("a section Chromium wrote was lost")
	}
}

func TestAnUnreadablePreferencesFileIsLeftAlone(t *testing.T) {
	profile := t.TempDir()
	dir := filepath.Join(profile, "Default")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Preferences")
	if err := os.WriteFile(path, []byte(`{"browser":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := useSystemFrame(profile); err == nil {
		t.Fatal("a file that does not parse was accepted")
	}
	if b, _ := os.ReadFile(path); string(b) != `{"browser":` {
		t.Fatalf("the file was rewritten: %s", b)
	}
}
