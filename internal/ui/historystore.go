package ui

// The history cache, kept on disk between sessions.
//
// Reading every object's history costs two requests a recipe and more across
// renames: about two thousand on a large project, a minute of the background
// lane, paid again at every launch and sharing that lane with the inspector's
// metrics. Yet what it reads is tied to a commit and not to a moment, so it
// can be kept without ever being guessed at: the first reading of a session
// compares the stored commit with the newest one, as it does in memory, and
// reads again only the objects living in the files changed in between — all
// of them when that diff cannot be read.
//
// Only the objects are stored. The project's log, where the bundles are, and
// who is who are read again at each session: a bundle is a tag, and tagging
// moves no commit.

import (
	"compress/gzip"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"dku/internal/dss"
)

// KeepHistoriesIn sets where object histories are kept between sessions. An
// empty dir, the default, keeps them in memory only.
func (s *Server) KeepHistoriesIn(dir string) { s.histDir = dir }

type storedHistory struct {
	// URL is the instance the history was read from. An instance name is a
	// label in the configuration and can be pointed elsewhere; a cache read
	// from another DSS would vouch for commits this one never had.
	URL     string                  `json:"url"`
	Head    string                  `json:"head"`
	Objects map[string]storedObject `json:"objects"`
}

// storedMark is what the copy on disk holds, closely enough to tell whether
// the cache has moved since: objects are only ever added or dropped, and
// dropped ones go with a new commit.
type storedMark struct {
	head    string
	objects int
}

type storedObject struct {
	Commits []dss.Commit `json:"commits"`
	Files   []string     `json:"files"`
	More    bool         `json:"more,omitempty"`
}

// historyFile is where a project's history is kept, or "" when nothing is.
func (s *Server) historyFile(key string) string {
	if s.histDir == "" {
		return ""
	}
	instance, project, _ := strings.Cut(key, "/")
	return filepath.Join(s.histDir, safeName(instance), safeName(project)+".json.gz")
}

// safeName keeps a name usable as a path segment on every system. Instance
// names come from the configuration, and a project key from DSS; neither
// should be able to climb out of the directory.
func safeName(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, strings.Trim(name, "."))
}

// loadHistory fills a project's cache from disk, once, and only if nothing
// has been read in this session yet.
func (s *Server) loadHistory(key, url string) {
	path := s.historyFile(key)
	s.hist.mu.Lock()
	ph := s.hist.project(key)
	if ph.loaded || path == "" {
		s.hist.mu.Unlock()
		return
	}
	ph.loaded = true
	s.hist.mu.Unlock()

	stored, err := readStoredHistory(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("ui: historique gardé de %s illisible, relu en entier: %v", key, err)
		}
		return
	}
	if stored.URL != url || stored.Head == "" {
		return
	}
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	ph = s.hist.project(key)
	if ph.head != "" {
		return
	}
	ph.head = stored.Head
	for k, o := range stored.Objects {
		ph.objects[k] = &objectHistory{commits: o.Commits, files: o.Files, more: o.More}
	}
	ph.stored = storedMark{head: ph.head, objects: len(ph.objects)}
}

func readStoredHistory(path string) (*storedHistory, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var out storedHistory
	if err := json.NewDecoder(zr).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// saveHistory writes a project's cache as it stands. Written aside and then
// renamed, so that a session ending mid-write leaves the previous file rather
// than half of one.
func (s *Server) saveHistory(key, url string) {
	path := s.historyFile(key)
	if path == "" {
		return
	}
	s.hist.mu.Lock()
	ph := s.hist.project(key)
	mark := storedMark{head: ph.head, objects: len(ph.objects)}
	if mark.head == "" || mark == ph.stored {
		s.hist.mu.Unlock()
		return
	}
	stored := storedHistory{URL: url, Head: ph.head, Objects: make(map[string]storedObject, len(ph.objects))}
	for k, o := range ph.objects {
		stored.Objects[k] = storedObject{Commits: o.commits, Files: o.files, More: o.more}
	}
	ph.stored = mark
	s.hist.mu.Unlock()

	if err := writeStoredHistory(path, &stored); err != nil {
		log.Printf("ui: historique de %s non gardé: %v", key, err)
	}
}

func writeStoredHistory(path string, stored *storedHistory) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".history-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	zw := gzip.NewWriter(tmp)
	if err := json.NewEncoder(zw).Encode(stored); err != nil {
		tmp.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
