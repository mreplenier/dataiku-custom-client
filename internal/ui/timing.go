package ui

// Where a project's build time goes.
//
// The durations come from DSS's own job history; the critical path needs the
// flow as well, and that is the only reason this is not purely a pass-through.
// The graph comes from the cache the flow view already filled, so asking for the
// timings of a project that is on screen costs the job history and nothing else.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
)

// TimingResponse is the history, ready to paint.
type TimingResponse struct {
	*dss.Timing

	// Said here rather than computed twice in the page: the same sentence goes
	// in the pill, the panel and the legend.
	TotalText    string `json:"totalText,omitempty"`
	CriticalText string `json:"criticalText,omitempty"`
	WindowText   string `json:"windowText,omitempty"`

	// Slowest is the longest single duration, which is what a heat scale is
	// drawn against. Computed here so the page does not walk the list to find
	// the number it needs before it can draw the first card.
	Slowest int64 `json:"slowest,omitempty"`
}

// handleTiming answers how long each object takes, and what the build waits on.
func (s *Server) handleTiming(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	if project == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètre project requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	jobs, _ := strconv.Atoi(q.Get("jobs"))

	// Twenty job reads against an instance that may be slow, and it is asked for
	// once rather than polled.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	timing, err := client.Timings(ctx, project, jobs)
	if err != nil {
		writeError(w, err)
		return
	}

	resp := &TimingResponse{Timing: timing}
	durations := make(map[string]int64, len(timing.Objects))
	for _, o := range timing.Objects {
		durations[o.Ref] = o.LastMS
		if o.LastMS > resp.Slowest {
			resp.Slowest = o.LastMS
		}
	}

	// The critical path needs the flow, and a project with no history has no
	// path worth computing — so the graph is only fetched when there is
	// something to walk it with.
	if len(durations) > 0 {
		if graph, err := s.graphFor(ctx, client, project); err == nil {
			timing.Critical, timing.CriticalMS = dss.CriticalPath(graph, durations)
		}
	}

	resp.TotalText = dss.Humanise(timing.Total)
	resp.CriticalText = dss.Humanise(timing.CriticalMS)
	resp.WindowText = dss.Humanise(timing.Window)
	writeJSON(w, http.StatusOK, resp)
}
