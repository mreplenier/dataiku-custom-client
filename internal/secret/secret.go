// Package secret stores API keys and tokens outside the configuration file.
//
// Two properties drive the design:
//
// Secrets live in their own file, so config.json holds only instance URLs and
// roles and can be shared with a colleague or committed without redaction.
//
// Values are encrypted at rest where the platform offers it. On Windows that is
// DPAPI, which derives the key from the logged-in user account, so a copied
// secrets file is useless on another machine or under another account. On other
// platforms there is no dependency-free equivalent, so values are stored in
// plaintext in an owner-only file and Encrypted() reports false — the UI says so
// rather than implying protection that is not there.
//
// Secret names are chosen by the caller. Package config owns them, because it
// owns what an instance is called; this package deliberately knows nothing about
// instances so that it stays a plain keyed store.
package secret

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Store is a set of named secrets persisted to disk.
type Store struct {
	path string

	mu     sync.RWMutex
	values map[string]string // name -> plaintext, decrypted on load
}

// storedFile is the on-disk format. Values are whatever protect produced, so
// the file is not human-editable on Windows; Scheme records which mechanism was
// used so a file written on one platform is diagnosed rather than mis-decoded.
type storedFile struct {
	Scheme string            `json:"scheme"`
	Values map[string]string `json:"values"`
}

// Path returns the secrets file location for a configuration directory.
func Path(configDir string) string { return filepath.Join(configDir, "secrets.json") }

// Encrypted reports whether values are encrypted at rest on this platform.
func Encrypted() bool { return scheme != schemePlain }

// Scheme names the at-rest protection in use, for display in the UI.
func Scheme() string { return scheme }

const schemePlain = "plaintext"

// Open loads the store, creating an empty one when the file does not exist.
//
// A value that fails to decrypt is dropped rather than failing the whole load:
// that happens when the file was copied from another account, and the right
// outcome is an empty field the user can refill, not a tool that will not start.
func Open(configDir string) (*Store, error) {
	s := &Store{path: Path(configDir), values: map[string]string{}}

	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}

	var file storedFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", s.path, err)
	}
	for name, stored := range file.Values {
		plain, err := unprotect(stored, file.Scheme)
		if err != nil {
			continue
		}
		s.values[name] = plain
	}
	return s, nil
}

// Get returns a secret and whether it was present.
func (s *Store) Get(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.values[name]
	return v, ok && v != ""
}

// Set stores a secret. An empty value deletes it, which is what an emptied
// field in the settings UI should mean.
func (s *Store) Set(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if value == "" {
		delete(s.values, name)
		return
	}
	s.values[name] = value
}

// Delete removes a secret.
func (s *Store) Delete(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, name)
}

// Names lists the stored secret names, sorted. The values never leave this
// package by this route.
func (s *Store) Names() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.values))
	for name := range s.values {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Save encrypts and writes the store with owner-only permissions.
func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	file := storedFile{Scheme: scheme, Values: make(map[string]string, len(s.values))}
	for name, plain := range s.values {
		stored, err := protect(plain)
		if err != nil {
			return fmt.Errorf("protecting secret %q: %w", name, err)
		}
		file.Values[name] = stored
	}

	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(s.path), err)
	}
	// Write then rename, so an interrupted save cannot truncate the file and
	// lose every key at once.
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replacing %s: %w", s.path, err)
	}
	return nil
}
