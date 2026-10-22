package main

import (
	"errors"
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
