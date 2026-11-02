package ui

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnExportWritesTheFlowIntoTheProjectsFolder(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 9, nil).URL)
	dir := t.TempDir()
	s.ExportTo(dir)

	rec := post(t, s, "/api/doc/export", `{"project":"SALES","format":"svg"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	var resp ExportResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Dir != filepath.Join(dir, "SALES") {
		t.Errorf("written into %s", resp.Dir)
	}
	svg, err := os.ReadFile(resp.Main)
	if err != nil || !strings.Contains(string(svg), "obj0004") {
		t.Errorf("the main file %s does not show the flow: %v", resp.Main, err)
	}
	// No zones, so no map: the flow is what a reader starts from.
	if filepath.Base(resp.Main) != "flow.svg" {
		t.Errorf("a project without zones opens on %s", resp.Main)
	}
	if resp.CanOpen {
		t.Error("a server given no way to open files says it can")
	}
}

// A second export replaces what the first wrote, and only that: a file the
// user put in the folder stays.
func TestAnExportReplacesOnlyWhatTheLastOneWrote(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeExport(dir, map[string][]byte{"carte.svg": []byte("a"), "flow.svg": []byte("a")}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644)
	if _, err := writeExport(dir, map[string][]byte{"flow.svg": []byte("b")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "carte.svg")); !os.IsNotExist(err) {
		t.Error("a file the new export does not write was left behind")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "flow.svg")); string(b) != "b" {
		t.Errorf("flow.svg holds %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Error("a file the export never wrote was removed")
	}
}

// The open endpoint hands a path to the desktop, so it takes only the paths an
// export wrote.
func TestOnlyExportedFilesAreOpened(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 3, nil).URL)
	s.ExportTo(t.TempDir())
	var opened []string
	s.OpenWith(func(p string) error { opened = append(opened, p); return nil })

	if rec := post(t, s, "/api/doc/open", `{"path":"/etc/passwd"}`); rec.Code != http.StatusForbidden {
		t.Errorf("an arbitrary path: %d", rec.Code)
	}
	rec := post(t, s, "/api/doc/export", `{"project":"SALES","format":"svg"}`)
	var resp ExportResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	body, _ := json.Marshal(openRequest{Path: resp.Main})
	if rec := post(t, s, "/api/doc/open", string(body)); rec.Code != http.StatusOK {
		t.Errorf("the exported file: %d %s", rec.Code, rec.Body)
	}
	if len(opened) != 1 || opened[0] != resp.Main {
		t.Errorf("opened %v", opened)
	}
}
