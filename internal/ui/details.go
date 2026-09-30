package ui

// What the inspector says about each object, read before anyone selects one.
//
// The inspector used to read a dataset's definition and metrics on selection,
// and its build history on the first one: the panel opened with half its lines
// and grew the rest a moment later, on every new object. The definitions now
// travel with the flow — the listing they come from is already read for the
// types — and what costs a request per dataset, the metrics, is read here for
// the whole project at once, started by the flow fetch itself and kept.
//
// One job per project and instance, shared: the page asks for it right after
// the flow, and a second ask while it runs waits on the same reading rather
// than starting another five hundred requests.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// NodeDetails is what the inspector shows about one object beyond the flow.
type NodeDetails struct {
	// Details are a dataset's lines when the flow did not carry them — an
	// object of another project, whose definition is not in this listing.
	Details []model.Detail `json:"details,omitempty"`

	Metrics *dss.DatasetMetrics `json:"metrics,omitempty"`

	// Timing is the object's line in the recent build history, which is the
	// only source of an average over several builds.
	Timing *dss.ObjectTiming `json:"timing,omitempty"`

	// Unread is why the definition could not be read, said in its place.
	Unread string `json:"unread,omitempty"`
}

// DetailsResponse is every object's details, by flow id.
type DetailsResponse struct {
	Project string                  `json:"project"`
	Nodes   map[string]*NodeDetails `json:"nodes"`
	ReadMS  int64                   `json:"readMs"`
}

type detailsJob struct {
	done     chan struct{}
	resp     *DetailsResponse
	finished time.Time // under cacheMu; zero while running
}

// startDetails returns the reading for this project, starting one unless a
// running or recent one exists. fresh starts one regardless: a flow read again
// means the project may have changed, and its details with it.
func (s *Server) startDetails(key string, client *dss.Client, project string, graph *model.Graph, fresh bool) *detailsJob {
	s.cacheMu.Lock()
	if job := s.details[key]; job != nil && !fresh &&
		(job.finished.IsZero() || time.Since(job.finished) <= CacheTTL) {
		s.cacheMu.Unlock()
		return job
	}
	job := &detailsJob{done: make(chan struct{})}
	s.details[key] = job
	s.cacheMu.Unlock()

	go func() {
		defer close(job.done)
		// Not the request's context: the flow request that starts this is over
		// long before it is, and the page that asks next should find it done.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		resp := readDetails(ctx, client, project, graph)
		s.cacheMu.Lock()
		job.resp = resp
		job.finished = time.Now()
		s.cacheMu.Unlock()
	}()
	return job
}

// readDetails reads everything the inspector shows that the flow does not
// carry. Every failure is local: a dataset whose metrics cannot be read has a
// note saying so, and a project without a build history has no durations.
func readDetails(ctx context.Context, client *dss.Client, project string, graph *model.Graph) *DetailsResponse {
	start := time.Now()
	out := &DetailsResponse{Project: project, Nodes: map[string]*NodeDetails{}}
	var mu sync.Mutex
	entry := func(id string) *NodeDetails {
		d := out.Nodes[id]
		if d == nil {
			d = &NodeDetails{}
			out.Nodes[id] = d
		}
		return d
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		timing, err := client.Timings(ctx, project, 0)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for i := range timing.Objects {
			o := timing.Objects[i]
			entry(o.Ref).Timing = &o
		}
	}()

	// One reading per dataset, all at once: the client's own ceiling keeps
	// the instance from seeing more than it allows.
	for _, n := range graph.Nodes {
		if n.Kind != model.KindDataset {
			continue
		}
		wg.Add(1)
		go func(n model.Node) {
			defer wg.Done()
			owner := project
			if n.ForeignProject != "" {
				owner = n.ForeignProject
			}
			name := strings.TrimPrefix(n.ID, owner+".")
			metrics := client.DatasetMetrics(ctx, owner, name)
			var details []model.Detail
			var unread string
			if n.Details == nil {
				if settings, err := client.DatasetSettings(ctx, owner, name); err != nil {
					unread = "illisible : " + err.Error()
				} else {
					details = settings.Details()
				}
			}
			mu.Lock()
			defer mu.Unlock()
			d := entry(n.ID)
			d.Metrics, d.Details, d.Unread = metrics, details, unread
		}(n)
	}
	wg.Wait()
	out.ReadMS = time.Since(start).Milliseconds()
	return out
}

// handleFlowDetails answers with the project's details, waiting for the
// reading the flow fetch started when it is still running.
func (s *Server) handleFlowDetails(w http.ResponseWriter, r *http.Request) {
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
	key := client.Instance().Name + "/" + project

	s.cacheMu.RLock()
	job := s.details[key]
	usable := job != nil && (job.finished.IsZero() || time.Since(job.finished) <= CacheTTL)
	s.cacheMu.RUnlock()
	if !usable {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		graph, err := s.graphFor(ctx, client, project)
		cancel()
		if err != nil {
			writeError(w, err)
			return
		}
		job = s.startDetails(key, client, project, graph, false)
	}

	select {
	case <-job.done:
	case <-r.Context().Done():
		return
	}
	s.cacheMu.RLock()
	resp := job.resp
	s.cacheMu.RUnlock()
	writeJSON(w, http.StatusOK, resp)
}
