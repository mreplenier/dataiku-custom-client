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
	"sort"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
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

	// Deep says this answer includes the per-dataset metrics, and Deepen how
	// many reads asking for them would cost — which is what the button that
	// offers it says before it goes.
	Deep   bool `json:"deep,omitempty"`
	Deepen int  `json:"deepen,omitempty"`

	// Zones is the same answer rolled up, for the zoom where the cards are gone
	// and the boxes are all there is. A project's expensive corner is usually a
	// *zone*, and at that zoom it is the only thing that can say so.
	Zones []ZoneTiming `json:"zones,omitempty"`
}

// ZoneTiming is one zone's share of the night.
type ZoneTiming struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Total int64  `json:"total"`

	// Share of the project's total, 0..1 — what the box fills itself to.
	Share float64 `json:"share"`

	// Critical is how much of the longest chain runs inside this zone. It is the
	// number that says where to look: a zone holding two thirds of what the
	// build waits for is the zone to work on, whatever the rest of them cost.
	Critical int64 `json:"critical,omitempty"`

	Text         string `json:"text,omitempty"`
	CriticalText string `json:"criticalText,omitempty"`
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
	// La lecture profonde : une métrique par dataset du projet. Elle est chère —
	// cinq cent soixante-six lectures sur un vrai projet — donc elle ne part que
	// demandée, et le bouton qui la demande s'arme avant de partir.
	deep := q.Get("deep") == "1"

	// Twenty job reads against an instance that may be slow, and it is asked for
	// once rather than polled. La lecture profonde en ajoute une par dataset, et
	// se donne le temps qu'il faut.
	timeout := 2 * time.Minute
	if deep {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	timing, err := client.Timings(ctx, project, jobs)
	if err != nil {
		writeError(w, err)
		return
	}

	// Le flow, pour le chemin critique et — en lecture profonde — pour savoir
	// quels datasets interroger. Demandé avant, du coup, plutôt qu'après : un
	// projet sans historique a quand même des objets dont les métriques ont
	// quelque chose à dire.
	graph, gerr := s.graphFor(ctx, client, project)
	if gerr != nil {
		graph = nil
	}
	datasets := 0
	if graph != nil {
		var refs []string
		for _, n := range graph.Nodes {
			if n.Kind == model.KindRecipe || n.ForeignProject != "" {
				continue
			}
			refs = append(refs, n.ID)
		}
		datasets = len(refs)
		if deep {
			client.AddMetrics(ctx, project, timing, refs)
		}
	}
	timing.Describe(datasets)

	resp := &TimingResponse{Timing: timing, Deep: deep}
	durations := make(map[string]int64, len(timing.Objects))
	for _, o := range timing.Objects {
		durations[o.Ref] = o.LastMS
		if o.LastMS > resp.Slowest {
			resp.Slowest = o.LastMS
		}
	}
	// Combien de lectures la version profonde coûterait, pour que le bouton qui
	// la propose puisse le dire avant de partir.
	resp.Deepen = datasets - len(timing.Objects)
	if resp.Deepen < 0 || deep {
		resp.Deepen = 0
	}

	if len(durations) > 0 && graph != nil {
		timing.Critical, timing.CriticalMS = dss.CriticalPath(graph, durations)
	}
	resp.Zones = zoneTimings(graph, timing, durations)

	resp.TotalText = dss.Humanise(timing.Total)
	resp.CriticalText = dss.Humanise(timing.CriticalMS)
	resp.WindowText = dss.Humanise(timing.Window)
	writeJSON(w, http.StatusOK, resp)
}

// zoneTimings rolls the durations up per flow zone.
//
// For the zoom where the cards are no longer drawn and the zone boxes are all
// there is. That view answers "what is this project made of"; with the durations
// on it should answer "and which part of it is the night", which is the same
// question at the scale people actually reorganise a project at.
func zoneTimings(graph *model.Graph, timing *dss.Timing, durations map[string]int64) []ZoneTiming {
	if graph == nil || timing.Total == 0 {
		return nil
	}
	onPath := make(map[string]bool, len(timing.Critical))
	for _, ref := range timing.Critical {
		onPath[ref] = true
	}

	names := map[string]string{}
	for _, z := range graph.Zones {
		names[z.ID] = z.Name
	}
	totals := map[string]int64{}
	critical := map[string]int64{}
	for _, n := range graph.Nodes {
		d := durations[n.ID]
		if d == 0 {
			continue
		}
		totals[n.Zone] += d
		if onPath[n.ID] {
			critical[n.Zone] += d
		}
	}

	out := make([]ZoneTiming, 0, len(totals))
	for id, total := range totals {
		z := ZoneTiming{
			ID:       id,
			Name:     names[id],
			Total:    total,
			Share:    float64(total) / float64(timing.Total),
			Critical: critical[id],
			Text:     dss.Humanise(total),
		}
		if z.Critical > 0 {
			z.CriticalText = dss.Humanise(z.Critical)
		}
		out = append(out, z)
	}
	// Heaviest first, so a caller that only shows a few shows the ones that
	// matter.
	sort.Slice(out, func(i, j int) bool { return out[i].Total > out[j].Total })
	return out
}
