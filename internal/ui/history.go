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
	// Bundles are all the bundles of the scanned log, newest first, each
	// placed among this object's commits: the timeline draws them as
	// separators, since the tagged commit is rarely one of the object's.
	Bundles []BundlePoint `json:"bundles,omitempty"`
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
	// Since is how many of this object's commits are newer than the bundle:
	// where its separator sits in the object's timeline.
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
	key := client.Instance().Name + "/" + project
	okey := objectKey(kind, name)

	// Whether everything is committed is asked every time: it changes
	// without a commit, so the cache cannot vouch for it.
	status := make(chan *dss.GitStatus, 1)
	go func() {
		st, _ := client.GitStatus(ctx, project)
		status <- st
	}()

	s.loadHistory(key, client.Instance().URL)
	snap, err := s.syncHistory(ctx, key, client, project, okey)
	if err != nil {
		writeError(w, err)
		return
	}
	if snap.people == nil {
		if raw, err := client.Timeline(ctx, project, 1); err == nil {
			snap.people = dss.TimelinePeople(raw)
			s.keepPeople(key, snap.people)
		}
	}
	obj := snap.object
	if obj == nil {
		if obj, err = readObjectHistory(ctx, client, project, kind, name, recipeType); err != nil {
			writeError(w, err)
			return
		}
		s.keepObject(key, snap.head, okey, obj)
	}

	resp := &HistoryResponse{Files: obj.files, Note: note, Commits: obj.commits, More: obj.more, People: snap.people}
	if st := <-status; st != nil {
		resp.Uncommitted = st.HasUncommittedChanges
	}
	if snap.logErr != "" {
		resp.BundleNote = "le journal du projet n'a pas pu être lu : " + snap.logErr
	} else {
		resp.Bundles = bundlePoints(snap.log, obj.commits)
		if len(resp.Bundles) > 0 {
			resp.LastBundle = &resp.Bundles[0]
		} else {
			resp.BundleNote = "aucun bundle dans les " + strconv.Itoa(len(snap.log)) + " derniers commits du projet"
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// bundlePoints lists the bundles in the project's log, newest first, and
// counts for each the object's commits made after it. "After" is read from
// the log's order rather than from timestamps: two saves in the same second
// would otherwise straddle a bundle at random. An object commit older than
// the scanned log is older than every bundle found in it.
func bundlePoints(projectLog, object []dss.Commit) []BundlePoint {
	at := make(map[string]int, len(projectLog))
	for i, c := range projectLog {
		at[c.ID] = i
	}
	var points []BundlePoint
	for i, c := range projectLog {
		for _, t := range c.Bundles {
			b := BundlePoint{ID: t.ID, Time: t.Time, Commit: c.ID}
			for _, o := range object {
				if j, ok := at[o.ID]; ok && j < i {
					b.Since++
				}
			}
			points = append(points, b)
		}
	}
	return points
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

// RestoreResponse is a recipe's code as an earlier save left it. The page puts
// it in the editor; nothing is written to DSS here.
type RestoreResponse struct {
	Code string `json:"code"`
	// Unchanged says the code on DSS already is what that save left.
	Unchanged bool `json:"unchanged,omitempty"`
	// SettingsChanged says the recipe's settings — inputs, outputs, parameters —
	// differ from that save too. Only the code is put back, and the page says so.
	SettingsChanged bool `json:"settingsChanged,omitempty"`
}

// handleHistoryRestore reads a recipe's code as it stood after a save.
//
// DSS has no endpoint for a file at a commit, only for patches, so the old text
// is the current one with the patch from that save to the project's newest
// commit undone. That is exact only if the code on DSS is the newest commit's,
// hence the two refusals: a project with changes not yet committed, and a file
// whose lines are not the ones the patch was made on. Either would give a text
// nobody ever saved.
func (s *Server) handleHistoryRestore(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	version := strings.TrimSpace(q.Get("version"))
	if project == "" || name == "" || version == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, name et version requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	recipeType := q.Get("type")
	if ok, reason := editability(client.Instance(), recipeType); !ok {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: reason})
		return
	}
	files, _ := dss.ObjectFiles("recipe", name, recipeType)
	if len(files) != 2 {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Error: "Le fichier de code d'une recipe " + recipeType + " n'est pas connu ici : sa version ne peut pas être cherchée dans le dépôt.",
		})
		return
	}
	settingsFile, codeFile := files[0], files[1]

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	status, err := client.GitStatus(ctx, project)
	if err != nil || status == nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Error: "L'état Git du projet n'a pas pu être lu : rien ne garantit que le dépôt est ce qui est à l'écran.",
		})
		return
	}
	if status.HasUncommittedChanges {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Error: "Le projet a des modifications pas encore commitées : une version lue dans l'historique ne se reconstruit pas à partir d'un état qui n'y est pas.",
		})
		return
	}
	newest, _, err := client.GitLog(ctx, project, "", "", 1)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(newest) == 0 {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "Le dépôt du projet est vide."})
		return
	}
	recipe, err := client.Recipe(ctx, project, name)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &RestoreResponse{Code: recipe.Payload, Unchanged: true}
	if newest[0].ID == version {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	patch, err := client.GitDiff(ctx, project, version, newest[0].ID)
	if err != nil {
		writeError(w, err)
		return
	}
	for _, f := range patch.Files {
		switch f.Path {
		case settingsFile:
			resp.SettingsChanged = len(f.Lines) > 0
		case codeFile:
			code, err := dss.ReverseFile(recipe.Payload, f)
			if err != nil {
				writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
					Error: "Cette version ne peut pas être reconstruite : " + err.Error() + ".",
					Hint:  "Le code lu dans DSS n'est pas celui du dépôt Git à la dernière sauvegarde.",
				})
				return
			}
			resp.Code, resp.Unchanged = code, code == recipe.Payload
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
