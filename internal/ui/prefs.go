package ui

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// prefs is the interface state worth keeping between two openings: recent
// projects, the width of the right-hand panel, the theme last chosen.
//
// It lives on the server and not in the browser's localStorage because the
// server listens on a port the OS picks, and localStorage is keyed by origin,
// port included: every launch was a new origin and found an empty store.
// Values are strings the frontend encodes itself — the server has no opinion on
// what a width or a recents list looks like.
type prefs struct {
	mu   sync.Mutex
	path string
	m    map[string]string
}

// KeepPrefsIn sets the file the interface state is kept in. Without one it is
// kept for the session only.
func (s *Server) KeepPrefsIn(path string) {
	s.prefs.mu.Lock()
	defer s.prefs.mu.Unlock()
	s.prefs.path = path
	s.prefs.m = nil
}

// snapshot returns a copy of what is kept, reading the file the first time.
func (p *prefs) snapshot() map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	out := make(map[string]string, len(p.m))
	for k, v := range p.m {
		out[k] = v
	}
	return out
}

func (p *prefs) load() {
	if p.m != nil {
		return
	}
	p.m = map[string]string{}
	if p.path == "" {
		return
	}
	raw, err := os.ReadFile(p.path)
	if err != nil {
		return
	}
	// A corrupt file is the same as no file: this is a convenience, and the
	// next write replaces it.
	if err := json.Unmarshal(raw, &p.m); err != nil || p.m == nil {
		p.m = map[string]string{}
	}
}

// set stores value under key, or forgets key when value is nil.
func (p *prefs) set(key string, value *string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	if value == nil {
		delete(p.m, key)
	} else {
		p.m[key] = *value
	}
	if p.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(p.m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	// Temporary file and rename, as for the configuration: an interrupted write
	// must not leave half a file behind.
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p.path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// handlePrefs answers PUT {key, value}; a null value forgets the key.
func (s *Server) handlePrefs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Key   string  `json:"key"`
		Value *string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || body.Key == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Requête invalide : clé manquante."})
		return
	}
	if err := s.prefs.set(body.Key, body.Value); err != nil {
		// Not worth failing the gesture over: the value holds for this session.
		log.Printf("ui: keeping preference %q: %v", body.Key, err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// laneNames are the names the user gave a project's lanes, by lower-cased
// colour, from the keys flow.js keeps them under (_laneKey there). The layout
// needs them because a header is as wide as its name and a lane no narrower.
func (s *Server) laneNames(instance, project string) map[string]string {
	prefix := "lane:" + instance + "/" + project + "/"
	var out map[string]string
	for k, v := range s.prefs.snapshot() {
		if color, ok := strings.CutPrefix(k, prefix); ok && v != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[strings.ToLower(color)] = v
		}
	}
	return out
}
