package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"dku/internal/doc"
	"dku/internal/layout"
	"dku/internal/model"
)

// ExportTo sets the directory documentation is written into, one folder per
// project. Without it the export is refused: the page has no way to receive a
// file in the native windows, so a file the server cannot write is a file
// nobody gets.
func (s *Server) ExportTo(dir string) { s.exportDir = dir }

// OpenWith sets how a written file is shown to the user — the system's default
// application for it. Without it the panel names the file and stops there.
func (s *Server) OpenWith(open func(path string) error) { s.opener = open }

type exportRequest struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	Format   string `json:"format"`
}

// ExportResponse is what was written, and where.
type ExportResponse struct {
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
	// Main is the file to open: the one a reader starts from.
	Main string `json:"main"`
	// CanOpen says whether the server can hand a file to the system. When it
	// cannot, the panel only says where the files are.
	CanOpen bool `json:"canOpen"`
	// Notes are what the export could not include, said where it is shown
	// rather than left for the reader to notice missing.
	Notes []string `json:"notes,omitempty"`
}

// handleDocExport writes a project's documentation to disk.
//
// The server writes the files rather than handing them to the page because the
// page cannot save anything in the native windows — WebKitGTK, WebView2 and
// WKWebView all drop a download unless the host wires one, and none does — and
// because everything the document says is computed here anyway.
func (s *Server) handleDocExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body exportRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	if body.Project == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champ project requis"})
		return
	}
	if s.exportDir == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "aucun dossier d'export n'est configuré pour ce serveur"})
		return
	}
	switch body.Format {
	case "svg":
	default:
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("format %q inconnu", body.Format)})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	instanceName := client.Instance().Name

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	// The flow the page is showing, when it is fresh: the document then says
	// what the reader has just been looking at, and costs no reading.
	graph := (*model.Graph)(nil)
	if hit := s.cached(instanceName + "/" + body.Project); hit != nil {
		graph = hit.graphRaw
	}
	if graph == nil {
		graph, _, err = readGraph(ctx, client, instanceName, body.Project)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	// Laid out at the table's own metrics: the picture is read wherever it is
	// opened, not in the window that asked for it, and the table is the
	// embedded face's.
	res := layout.Compute(graph, layout.Options{CharScale: 1, LaneNames: s.laneNames(instanceName, body.Project)})

	files := map[string][]byte{"flow.svg": doc.FlowSVG(graph, &res)}
	main := "flow.svg"
	if m := doc.MapSVG(&res); m != nil {
		files["carte.svg"] = m
		main = "carte.svg"
	}

	dir := filepath.Join(s.exportDir, safeName(body.Project))
	written, err := writeExport(dir, files)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "écriture impossible : " + err.Error()})
		return
	}
	for _, f := range written {
		s.exported.Store(f, true)
	}
	s.exported.Store(dir, true)
	writeJSON(w, http.StatusOK, ExportResponse{
		Dir:     dir,
		Files:   written,
		Main:    filepath.Join(dir, main),
		CanOpen: s.opener != nil,
	})
}

// exportManifest lists what the last export into a folder wrote, so that the
// next one removes exactly that and nothing else: a zone deleted since must
// not leave its page behind, and a file someone put in the folder must stay.
const exportManifest = ".dku-export"

// writeExport replaces a folder's previous export with files, by name relative
// to the folder, and returns their full paths in name order.
func writeExport(dir string, files map[string][]byte) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if old, err := os.ReadFile(filepath.Join(dir, exportManifest)); err == nil {
		for _, name := range strings.Split(string(old), "\n") {
			if name = strings.TrimSpace(name); name == "" || !filepath.IsLocal(name) {
				continue
			}
			if _, keep := files[name]; keep {
				continue
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []string
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return nil, err
		}
		out = append(out, path)
	}
	manifest := strings.Join(names, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, exportManifest), []byte(manifest), 0o644); err != nil {
		return nil, err
	}
	return out, nil
}

type openRequest struct {
	Path string `json:"path"`
}

// handleDocOpen shows a file the export wrote, in the system's application for
// it. Only those: the endpoint hands a path to the desktop, and a path chosen
// by whatever sent the request is not one to hand over.
func (s *Server) handleDocOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body openRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	if _, ok := s.exported.Load(body.Path); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "ce fichier n'a pas été écrit par un export de cette session"})
		return
	}
	if s.opener == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "ce serveur n'ouvre pas de fichiers"})
		return
	}
	if err := s.opener(body.Path); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "ouverture impossible : " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}
