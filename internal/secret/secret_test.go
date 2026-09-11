package secret

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Names are chosen by callers; these mirror the ones package config builds.
const (
	devKey      = "instance:dev:apiKey"
	gitlabToken = "gitlab:token"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const key = "dkuapi-Zx91kQ2mNp7RvT4wLb8sYc3E"
	s.Set(devKey, key)
	s.Set(gitlabToken, "glpat-abcdefghijklmnop")
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := reopened.Get(devKey)
	if !ok {
		t.Fatal("key missing after reopen")
	}
	if got != key {
		t.Errorf("key = %q, want %q", got, key)
	}
	if tok, ok := reopened.Get(gitlabToken); !ok || tok != "glpat-abcdefghijklmnop" {
		t.Errorf("token = %q (present %v)", tok, ok)
	}
}

// The whole point of DPAPI here is that the key is not sitting in the file in
// readable form. Assert it rather than trusting the API call succeeded.
func TestSecretIsNotStoredInPlaintextOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("DPAPI is Windows-only; this platform stores plaintext by design")
	}
	dir := t.TempDir()
	s, _ := Open(dir)

	const key = "dkuapi-SUPERSECRETVALUE-123456"
	s.Set(devKey, key)
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatalf("reading secrets file: %v", err)
	}
	if strings.Contains(string(raw), key) {
		t.Error("the API key appears verbatim in secrets.json — it is not encrypted")
	}
	if !Encrypted() {
		t.Error("Encrypted() should report true on Windows")
	}
	if Scheme() != "dpapi" {
		t.Errorf("Scheme() = %q, want dpapi", Scheme())
	}
}

func TestEmptyValueDeletesTheSecret(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	s.Set(devKey, "something")
	s.Set(devKey, "")

	if _, ok := s.Get(devKey); ok {
		t.Error("setting an empty value should delete the secret")
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reopened, _ := Open(dir)
	if _, ok := reopened.Get(devKey); ok {
		t.Error("the deletion should survive a reload")
	}
}

func TestMissingFileYieldsEmptyStore(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open on a fresh directory should succeed, got %v", err)
	}
	if names := s.Names(); len(names) != 0 {
		t.Errorf("want an empty store, got %v", names)
	}
}

func TestSecretsFileIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows permissions are ACL-based; the DPAPI encryption is the actual
		// protection there and is covered by its own test.
		t.Skip("POSIX mode bits are not meaningful on Windows")
	}
	dir := t.TempDir()
	s, _ := Open(dir)
	s.Set(gitlabToken, "glpat-x")
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %o, want 600", mode)
	}
}

// A secrets file copied from another user account cannot be decrypted. The
// right outcome is an empty field to refill, not a refusal to start.
func TestUndecryptableEntriesAreDroppedNotFatal(t *testing.T) {
	dir := t.TempDir()
	bogus := storedFile{
		Scheme: "dpapi",
		Values: map[string]string{
			devKey: "bm90LWEtcmVhbC1kcGFwaS1ibG9i", // valid base64, not a DPAPI blob
		},
	}
	raw, _ := json.MarshalIndent(bogus, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "secrets.json"), raw, 0o600); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open should tolerate an undecryptable entry, got %v", err)
	}
	if _, ok := s.Get(devKey); ok {
		t.Error("an undecryptable entry should be dropped")
	}
}

func TestMalformedFileIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("a malformed secrets file should be reported, not silently ignored")
	}
}

func TestNamesDoesNotLeakValues(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	s.Set(devKey, "secret-value")
	for _, n := range s.Names() {
		if strings.Contains(n, "secret-value") {
			t.Errorf("Names() leaked a value: %q", n)
		}
	}
}
