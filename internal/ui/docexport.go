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
	"dku/internal/dss"
	"dku/internal/layout"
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
	case "html", "markdown", "svg":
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
	// Read again rather than taken from the page's cache: the document needs
	// the schemas, which the cached flow does not keep, and a document is
	// worth the one reading it costs to say what the project is now.
	readAt := time.Now()
	type projectFetch struct {
		p   dss.Project
		err error
	}
	projectCh := make(chan projectFetch, 1)
	go func() {
		list, err := client.ListProjects(ctx)
		for _, p := range list {
			if p.Key == body.Project {
				projectCh <- projectFetch{p: p}
				return
			}
		}
		projectCh <- projectFetch{p: dss.Project{Key: body.Project}, err: err}
	}()
	graph, types, err := readGraph(ctx, client, instanceName, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	in := doc.Input{Instance: instanceName, ReadAt: readAt, Graph: graph}
	if pf := <-projectCh; pf.err != nil {
		in.Notes = append(in.Notes, "La liste des projets n'a pas pu être lue : la description et le propriétaire manquent.")
		in.Project = pf.p
	} else {
		in.Project = pf.p
	}
	if types != nil {
		in.Schemas = types.Schemas
	}
	// Laid out at the table's own metrics: the picture is read wherever it is
	// opened, not in the window that asked for it, and the table is the
	// embedded face's.
	res := layout.Compute(graph, layout.Options{CharScale: 1, LaneNames: s.laneNames(instanceName, body.Project)})
	in.Layout = &res

	var files map[string][]byte
	main := ""
	switch body.Format {
	case "html":
		name := safeName(body.Project) + ".html"
		files = map[string][]byte{name: doc.Build(in).HTML(docFonts())}
		main = name
	case "markdown":
		files = doc.Build(in).Markdown()
		main = "README.md"
	case "svg":
		files = map[string][]byte{"flow.svg": doc.FlowSVG(graph, &res)}
		main = "flow.svg"
		if m := doc.MapSVG(&res); m != nil {
			files["carte.svg"] = m
			main = "carte.svg"
		}
	}

	// One folder per format, so that exporting one never removes another.
	dir := filepath.Join(s.exportDir, safeName(body.Project), body.Format)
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
		Notes:   in.Notes,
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

// docFonts are the client's faces, for the HTML page to carry: the pictures'
// cards were sized for them. The ranges are app.css's.
func docFonts() []doc.Font {
	var out []doc.Font
	for _, f := range []struct{ family, weight, file, unicode string }{
		{"Inter", "100 900", "assets/fonts/Inter.woff2", ""},
		{"JetBrains Mono", "100 800", "assets/fonts/JetBrainsMono-latin.woff2",
			"U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD"},
		{"JetBrains Mono", "100 800", "assets/fonts/JetBrainsMono-latin-ext.woff2",
			"U+0100-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+1D00-1DBF,U+1E00-1E9F,U+1EF2-1EFF,U+2020,U+20A0-20AB,U+20AD-20C0,U+2113,U+2C60-2C7F,U+A720-A7FF"},
	} {
		if b, err := assetsFS.ReadFile(f.file); err == nil {
			out = append(out, doc.Font{Family: f.family, Weight: f.weight, Range: f.unicode, WOFF2: b})
		}
	}
	return out
}
