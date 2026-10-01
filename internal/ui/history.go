package ui

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
)

// An object's history, from the project's Git repository: the saves that
// touched it, who made them, which were deployed, and what each changed.

// HistoryResponse is one object's commits, newest first.
type HistoryResponse struct {
	Files   []string     `json:"files"`
	Note    string       `json:"note,omitempty"`
	Commits []dss.Commit `json:"commits"`
	More    bool         `json:"more,omitempty"`

	// People are the names behind the authors' logins.
	People map[string]string `json:"people,omitempty"`

	// LastBundle is the project's most recent bundle and the commit it was
	// built from — found in the project's log, not the object's: a bundle is
	// a tag on whatever commit was last, which is rarely one of this object's.
	LastBundle *BundlePoint `json:"lastBundle,omitempty"`
	// BundleNote says why there is no LastBundle when one was looked for.
	BundleNote string `json:"bundleNote,omitempty"`

	// Uncommitted says the project has changes not yet in its repository, so
	// the newest commit is not quite what is on screen.
	Uncommitted bool `json:"uncommitted,omitempty"`
}

// BundlePoint is a bundle and the commit it was built from.
type BundlePoint struct {
	ID     string `json:"id"`
	Time   int64  `json:"time"`
	Commit string `json:"commit"`
	// Since is how many of this object's commits are newer than the bundle.
	Since int `json:"since"`
}

// historyBundleScan is how far back the project's log is read for a bundle.
const historyBundleScan = 200

func historyTarget(r *http.Request) (project, kind, name, recipeType string, ok bool) {
	q := r.URL.Query()
	project = strings.TrimSpace(q.Get("project"))
	kind = strings.TrimSpace(q.Get("kind"))
	name = strings.TrimSpace(q.Get("name"))
	return project, kind, name, q.Get("type"), project != "" && kind != "" && name != ""
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	project, kind, name, recipeType, ok := historyTarget(r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, kind et name requis"})
		return
	}
	client, err := s.client(r.URL.Query().Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	files, note := dss.ObjectFiles(kind, name, recipeType)
	if len(files) == 0 {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: note})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Four independent reads: the object's commits, the project's log for the
	// last bundle, the names, and whether everything is committed.
	type logRead struct {
		commits []dss.Commit
		err     error
	}
	projectLog := make(chan logRead, 1)
	go func() {
		commits, _, err := client.GitLog(ctx, project, "", "", historyBundleScan)
		projectLog <- logRead{commits, err}
	}()
	people := make(chan map[string]string, 1)
	go func() {
		raw, err := client.Timeline(ctx, project, 1)
		if err != nil {
			people <- nil
			return
		}
		people <- dss.TimelinePeople(raw)
	}()
	status := make(chan *dss.GitStatus, 1)
	go func() {
		st, _ := client.GitStatus(ctx, project)
		status <- st
	}()

	commits, files, more, err := client.FollowRenames(ctx, project, kind, name, files, 30)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &HistoryResponse{Files: files, Note: note, Commits: commits, More: more, People: <-people}
	if st := <-status; st != nil {
		resp.Uncommitted = st.HasUncommittedChanges
	}
	if pl := <-projectLog; pl.err != nil {
		resp.BundleNote = "le journal du projet n'a pas pu être lu : " + pl.err.Error()
	} else {
		resp.LastBundle = lastBundle(pl.commits, commits)
		if resp.LastBundle == nil {
			resp.BundleNote = "aucun bundle dans les " + strconv.Itoa(len(pl.commits)) + " derniers commits du projet"
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// lastBundle finds the newest bundle in the project's log, and counts the
// object's commits made after it.
func lastBundle(projectLog, object []dss.Commit) *BundlePoint {
	for _, c := range projectLog {
		if len(c.Bundles) == 0 {
			continue
		}
		b := &BundlePoint{ID: c.Bundles[0].ID, Time: c.Bundles[0].Time, Commit: c.ID}
		for _, o := range object {
			if o.Time > c.Time {
				b.Since++
			}
		}
		return b
	}
	return nil
}

// HistoryDiffResponse is what changed in an object between two commits, or
// in one.
type HistoryDiffResponse struct {
	From  *dss.Commit     `json:"from,omitempty"`
	To    *dss.Commit     `json:"to,omitempty"`
	Files []dss.FilePatch `json:"files"`
	// Others is how many other files the same commits changed.
	Others int `json:"others"`
}

func (s *Server) handleHistoryDiff(w http.ResponseWriter, r *http.Request) {
	project, kind, name, recipeType, ok := historyTarget(r)
	from := strings.TrimSpace(r.URL.Query().Get("from"))
	if !ok || from == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, kind, name et from requis"})
		return
	}
	client, err := s.client(r.URL.Query().Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	files, _ := dss.ObjectFiles(kind, name, recipeType)
	// The files the history was read on, renames included, when the page
	// hands them back — only ever narrowed to the project's object folders.
	if more := r.URL.Query().Get("files"); more != "" {
		for _, f := range strings.Split(more, ",") {
			if strings.HasPrefix(f, "recipes/") || strings.HasPrefix(f, "datasets/") || strings.HasPrefix(f, "scenarios/") {
				files = append(files, f)
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	patch, err := client.GitDiff(ctx, project, from, strings.TrimSpace(r.URL.Query().Get("to")))
	if err != nil {
		writeError(w, err)
		return
	}
	kept, others := patch.OnlyFiles(files)
	writeJSON(w, http.StatusOK, &HistoryDiffResponse{From: patch.From, To: patch.To, Files: kept, Others: others})
}
