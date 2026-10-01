package ui

// Changing where several datasets live. The plan and the write are split the
// way the deletion and the zone move are, for the same reason: what forty
// datasets are about to become is read before anything is written, and the
// write then does exactly what the plan named.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// StoragePlanResponse is a plan, with whether this instance takes it.
type StoragePlanResponse struct {
	*dss.StoragePlan
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// storageRequest is a plan that has been looked at.
type storageRequest struct {
	Instance string             `json:"instance"`
	Project  string             `json:"project"`
	Writes   []dss.StorageWrite `json:"writes"`
}

// StorageResultResponse says, dataset by dataset, how the write went.
type StorageResultResponse struct {
	Project string              `json:"project"`
	Results []dss.StorageResult `json:"results"`
	Done    int                 `json:"done"`
}

// handleStoragePlan answers "what would these edits do to these datasets", and
// writes nothing. Without edits it is the survey the panel opens on.
func (s *Server) handleStoragePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	objects := splitList(q.Get("objects"))
	if project == "" || len(objects) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et objects requis"})
		return
	}
	var edits []dss.StorageEdit
	if raw := q.Get("edits"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &edits); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "modifications illisibles : " + err.Error()})
			return
		}
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	graph, err := s.graphFor(ctx, client, project)
	if err != nil {
		writeError(w, err)
		return
	}
	defs, err := client.ListDatasets(ctx, project)
	if err != nil {
		writeError(w, err)
		return
	}
	// What the instance says of its connections is a check, not the plan: an
	// account refused the listing still gets a plan, with the checks it could
	// not make said in it.
	instance := client.InstanceConnections(ctx, dss.DatasetTypes(graph, defs, objects))
	plan, err := dss.PlanStorage(graph, defs, objects, edits, instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	resp := &StoragePlanResponse{StoragePlan: plan}
	resp.Editable, resp.Reason = datasetEditability(client.Instance())
	writeJSON(w, http.StatusOK, resp)
}

// handleStorage writes what a plan named.
func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body storageRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	if body.Project == "" || len(body.Writes) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et writes requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	// Each name is checked against the flow: what is written is one of this
	// project's own datasets, whatever the body says.
	graph, err := s.graphFor(ctx, client, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	own := map[string]bool{}
	for _, n := range graph.Nodes {
		if n.Kind == model.KindDataset && n.ForeignProject == "" {
			own[n.Name] = true
		}
	}
	seen := map[string]bool{}
	for _, wr := range body.Writes {
		if !own[wr.Name] {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: wr.Name + " n'est pas un dataset de ce projet"})
			return
		}
		if seen[wr.Name] || len(wr.Fields) == 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: wr.Name + " : écriture vide ou en double"})
			return
		}
		seen[wr.Name] = true
	}

	results := client.ApplyStorage(ctx, body.Project, body.Writes)
	resp := &StorageResultResponse{Project: body.Project, Results: results}
	var done []string
	for _, res := range results {
		if res.Error == "" {
			resp.Done++
			done = append(done, res.Name)
		}
	}
	// A connection shows on a card and in the inspector's lines, so whatever
	// went through leaves the cached flow describing a project that is gone.
	if resp.Done > 0 {
		s.forget(client.Instance().Name + "/" + body.Project)
		log.Printf("ui: stockage modifié sur %s/%s: %s", client.Instance().Name, body.Project, strings.Join(done, ", "))
	}
	writeJSON(w, http.StatusOK, resp)
}
