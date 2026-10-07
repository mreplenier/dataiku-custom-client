package ui

// Comparing a project across two instances.
//
// The two snapshots are fetched at the same time, because they are two
// independent instances and doing them in turn would make the wait the sum of
// two round trips to two different machines for no reason. Everything after that
// is the pure comparison in internal/dss.
//
// Nothing here is cached. A diff is asked when someone is about to deploy, which
// is exactly the moment a five-minute-old answer is worse than no answer — and
// it is the one view whose whole value is being current.

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"dku/internal/dss"
)

// DiffResponse is the comparison, with the two instances it was made between.
type DiffResponse struct {
	*dss.FlowDiff

	// Partial says the answer is missing something: one side answered about the
	// flow but not about its datasets, so schemas and addresses were not
	// compared. Said out loud rather than silently returning a shorter list of
	// differences, which would read as "nothing else differs".
	Partial bool   `json:"partial,omitempty"`
	Note    string `json:"note,omitempty"`

	// CodeRead is how many recipes had their code read on both sides, and
	// CodeUnread how many could not be. Said out loud for the same reason as the
	// rest: "no code difference" and "the code was never read" look the same in
	// a list, and only one of them is safe to deploy on.
	CodeRead   int `json:"codeRead,omitempty"`
	CodeUnread int `json:"codeUnread,omitempty"`

	// CodeSkipped is how many recipes the pass did not reach at all, because a
	// project can have more of them than two requests each is reasonable for.
	// Counted rather than passed over: the difference between "their code
	// matches" and "their code was never opened" is the whole point.
	CodeSkipped int `json:"codeSkipped,omitempty"`

	// Waived is what a setting left out of the comparison, in words. A list of
	// differences shortened by a preference has to say so, or it reads as the
	// instances agreeing on something nobody looked at.
	Waived string `json:"waived,omitempty"`
}

// diffOptions are the comparison settings as the configuration holds them.
func (s *Server) diffOptions() dss.DiffOptions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dss.DiffOptions{IgnoreRunAs: s.cfg.Compare.IgnoreRunAs}
}

// handleDiff compares the project on two instances.
func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if here.Instance().Name == there.Instance().Name {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "comparer une instance à elle-même ne dit rien"})
		return
	}

	// Two instances, two networks, possibly one of them across a VPN: the
	// timeout covers both and is generous, because the alternative to waiting is
	// deploying without having looked.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	type result struct {
		snap *dss.Snapshot
		err  error
	}
	left, right := make(chan result, 1), make(chan result, 1)
	go func() {
		snap, err := here.SnapshotFlow(ctx, project)
		left <- result{snap, err}
	}()
	go func() {
		snap, err := there.SnapshotFlow(ctx, project)
		right <- result{snap, err}
	}()
	a, b := <-left, <-right

	if a.err != nil {
		writeError(w, a.err)
		return
	}
	if b.err != nil {
		// The instance that could not be read is named. "Le projet n'existe pas
		// sur prod" is the most common answer here and it is an answer, not a
		// failure of the tool.
		if dss.IsNotFound(b.err) {
			writeJSON(w, http.StatusNotFound, errorResponse{
				Error: "le projet " + project + " est introuvable sur " + there.Instance().Name,
			})
			return
		}
		writeError(w, b.err)
		return
	}

	opts := s.diffOptions()
	resp := &DiffResponse{FlowDiff: dss.DiffSnapshots(a.snap, b.snap, opts)}
	if opts.IgnoreRunAs {
		resp.Waived = "L'utilisateur d'exécution des scénarios n'est pas comparé (réglages)."
	}
	if missing := sideWithoutSchemas(a.snap, b.snap); missing != "" {
		resp.Partial = true
		resp.Note = "Les datasets de " + missing + " n'ont pas pu être lus : ni les schémas ni les adresses ne sont comparés."
	}
	for _, snap := range []*dss.Snapshot{a.snap, b.snap} {
		if snap.TypesUnread == "" {
			continue
		}
		resp.Partial = true
		resp.Note = strings.TrimSpace(resp.Note + " La liste des recipes de " + snap.Instance +
			" n'a pas pu être lue (" + snap.TypesUnread + ") : leurs types ne sont pas connus, et leur code n'est pas comparé.")
	}

	// The second pass, over the recipes the first found on both sides. It is the
	// expensive half — two requests per recipe — and it is here rather than in
	// the snapshot for that reason, but it is not optional: a query edited here
	// and never deployed matches on everything two listings can see, which is
	// exactly the difference someone comparing before a deployment is looking
	// for.
	if names := codeRecipes(a.snap, b.snap); len(names) > 0 {
		verdicts := dss.CompareCode(ctx, here, there, project, names)
		dss.AddCodeDiff(resp.FlowDiff, verdicts)
		for _, v := range verdicts {
			if v.Note != "" && !v.Differs {
				resp.CodeUnread++
				continue
			}
			resp.CodeRead++
		}
		resp.CodeSkipped = len(names) - len(verdicts)
	}
	writeJSON(w, http.StatusOK, resp)
}

// codeRecipes names the recipes worth a second read: a code recipe, present on
// both instances, and of the same type on both — two recipes of different types
// sharing a name are already reported as a difference, and comparing a SQL query
// to a Python script line by line would say nothing that "type sql_query ici,
// python là-bas" has not said better.
func codeRecipes(a, b *dss.Snapshot) []string {
	var names []string
	for ref, here := range a.Objects {
		there, ok := b.Objects[ref]
		if !ok || here.Kind != "recipe" || there.Kind != "recipe" {
			continue
		}
		if here.SubType != there.SubType || !dss.IsCodeRecipe(here.SubType) {
			continue
		}
		names = append(names, ref)
	}
	sort.Strings(names)
	return names
}

// sideWithoutSchemas names an instance whose dataset listing came back empty
// while its flow did not — the shape of a permission that stops at the flow.
func sideWithoutSchemas(a, b *dss.Snapshot) string {
	for _, snap := range []*dss.Snapshot{a, b} {
		datasets, withColumns := 0, 0
		for _, o := range snap.Objects {
			if o.Kind != "dataset" {
				continue
			}
			datasets++
			if len(o.Columns) > 0 || o.Address != "" {
				withColumns++
			}
		}
		if datasets > 0 && withColumns == 0 {
			return snap.Instance
		}
	}
	return ""
}

// handleRecipeDiff is the drill-down: one recipe's code on both sides.
//
// Its own endpoint rather than part of the comparison, because it is one request
// per recipe per instance. Asking it for every recipe of a real project would be
// hundreds of round trips to answer a question about one of them.
func (s *Server) handleRecipeDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || name == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, name et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	diff, err := dss.CompareRecipe(ctx, here, there, project, name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// DatasetDiffResponse is one dataset's schema on two instances, with the verdict
// already written out: the panel shows the sentence, it does not compose it.
type DatasetDiffResponse struct {
	*dss.DatasetDiff

	Here    string `json:"here"`
	There   string `json:"there"`
	Summary string `json:"summary"`
}

// handleDatasetDiff is the same drill-down as the recipe's, for a schema.
//
// Its own endpoint for the same reason: it is two requests for one object, and
// the comparison of a whole project already says which datasets differ and by
// how many columns. This is asked about the one that is on screen.
func (s *Server) handleDatasetDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || name == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, name et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	diff, err := dss.CompareDataset(ctx, here, there, project, name)
	if err != nil {
		if dss.IsNotFound(err) {
			writeJSON(w, http.StatusNotFound, errorResponse{
				Error: "le dataset " + name + " est introuvable sur " + there.Instance().Name,
			})
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, &DatasetDiffResponse{
		DatasetDiff: diff,
		Here:        here.Instance().Name,
		There:       there.Instance().Name,
		Summary:     diff.Summary(here.Instance().Name, there.Instance().Name),
	})
}

// ScenarioDiffResponse is one scenario on two instances, with the verdict
// already written out.
type ScenarioDiffResponse struct {
	*dss.ScenarioDiff

	Here    string `json:"here"`
	There   string `json:"there"`
	Summary string `json:"summary"`
}

// handleScenarioDiff is the drill-down for a scenario: its triggers, its steps
// and its script, side by side. Its own endpoint for the same reason as the
// recipe's and the dataset's — two reads for the one object on screen.
func (s *Server) handleScenarioDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	id := strings.TrimSpace(q.Get("id"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || id == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, id et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	diff, err := dss.CompareScenario(ctx, here, there, project, id, s.diffOptions())
	if err != nil {
		if dss.IsNotFound(err) {
			writeJSON(w, http.StatusNotFound, errorResponse{
				Error: "le scénario " + id + " est introuvable sur " + there.Instance().Name,
			})
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, &ScenarioDiffResponse{
		ScenarioDiff: diff,
		Here:         here.Instance().Name,
		There:        there.Instance().Name,
		Summary:      diff.Summary(here.Instance().Name, there.Instance().Name),
	})
}
