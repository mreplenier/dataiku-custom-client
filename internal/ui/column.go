package ui

// Following one column through a project.
//
// The walk needs the flow and the recipes along the way, which is why it is a
// request rather than something the page works out: the page has the flow but
// not the code, and fetching four hundred recipes to answer a question about one
// column would be absurd. The walk reads only the recipes it actually crosses.

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// handleColumnTrail answers where a column comes from and what it feeds.
func (s *Server) handleColumnTrail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	dataset := strings.TrimSpace(q.Get("dataset"))
	column := strings.TrimSpace(q.Get("column"))
	if project == "" || dataset == "" || column == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, dataset et column requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	// One recipe read per hop, against an instance that may be slow. Generous,
	// and asked once per click rather than polled.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	graph, err := s.graphFor(ctx, client, project)
	if err != nil {
		writeError(w, err)
		return
	}
	trail, err := client.TraceColumn(ctx, project, graph, dataset, column)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, trail)
}
