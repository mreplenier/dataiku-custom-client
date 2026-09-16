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

	resp := &DiffResponse{FlowDiff: dss.DiffSnapshots(a.snap, b.snap)}
	if missing := sideWithoutSchemas(a.snap, b.snap); missing != "" {
		resp.Partial = true
		resp.Note = "Les datasets de " + missing + " n'ont pas pu être lus : ni les schémas ni les adresses ne sont comparés."
	}
	writeJSON(w, http.StatusOK, resp)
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

// handleCodeDiff compares the code of every recipe the two instances share.
//
// Its own endpoint, and its own click, for the reason written at the top of
// internal/dss/diffcode.go: it is two reads per recipe, so it is asked for
// rather than folded into the comparison. The timeout is the longest in this
// server — a project of four hundred recipes against an instance across a VPN
// is a lot of round trips, and the alternative to waiting is deploying without
// having looked.
func (s *Server) handleCodeDiff(w http.ResponseWriter, r *http.Request) {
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

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	diff, err := dss.CompareCode(ctx, here, there, project)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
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
