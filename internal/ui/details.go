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

	// timing is the build history exactly as read, before any metric was
	// added to it: the durations view starts from it rather than reading the
	// same twenty jobs again. Nil when the history could not be read.
	timing *dss.Timing

	// cancel stops the reading when a fresher one replaces it: a refresh
	// in the middle of a thousand-dataset read would otherwise run two of
	// them side by side, and the one nobody will ever ask for again would
	// hold half the slots.
	cancel context.CancelFunc

	// prog is how far the reading has got, for the loading indicator.
	prog *progress

	client  *dss.Client
	project string
	graph   *model.Graph

	// mu guards what the reading has got to so far. A click does not wait
	// for the thousandth dataset to learn about the one it selected: it
	// answers from here, or reads that one dataset itself, ahead of the rest.
	mu    sync.Mutex
	nodes map[string]*NodeDetails
	// claimed is every dataset someone has started reading — a worker or a
	// click — closed once it is in nodes. Whoever comes second waits on it
	// rather than asking DSS a second time.
	claimed map[string]chan struct{}
	// timed is closed once the build history has been read, or has failed.
	timed chan struct{}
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
	// Not the request's context: the flow request that starts this is over
	// long before it is, and the page that asks next should find it done. And
	// in the background lane, since nobody is waiting on it yet and a click
	// meanwhile is.
	ctx, cancel := context.WithTimeout(dss.Background(context.Background()), 5*time.Minute)
	job := &detailsJob{
		done: make(chan struct{}), cancel: cancel, prog: newProgress(),
		client: client, project: project, graph: graph,
		nodes: map[string]*NodeDetails{}, claimed: map[string]chan struct{}{},
		timed: make(chan struct{}),
	}
	if old := s.details[key]; old != nil && old.finished.IsZero() {
		old.cancel()
	}
	s.details[key] = job
	s.cacheMu.Unlock()

	go func() {
		defer close(job.done)
		defer cancel()
		defer job.prog.finish()
		resp, timing := job.read(ctx)
		s.cacheMu.Lock()
		job.resp, job.timing = resp, timing
		job.finished = time.Now()
		s.cacheMu.Unlock()
	}()
	return job
}

// entry is the node's details, created empty. Under mu.
func (job *detailsJob) entry(id string) *NodeDetails {
	d := job.nodes[id]
	if d == nil {
		d = &NodeDetails{}
		job.nodes[id] = d
	}
	return d
}

// read reads everything the inspector shows that the flow does not carry.
// Every failure is local: a dataset whose metrics cannot be read has a note
// saying so, and a project without a build history has no durations.
//
// prog counts one step per dataset and one for the build history, which is
// what the reading costs in requests give or take the definitions.
func (job *detailsJob) read(ctx context.Context) (*DetailsResponse, *dss.Timing) {
	start := time.Now()
	prog := job.prog
	for _, n := range job.graph.Nodes {
		if n.Kind == model.KindDataset {
			prog.total.Add(1)
		}
	}
	prog.total.Add(1)

	var history *dss.Timing
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(job.timed)
		timing, err := job.client.Timings(ctx, job.project, 0)
		prog.step(err == nil)
		if err != nil {
			prog.setNote("historique des builds illisible : " + err.Error())
			return
		}
		job.mu.Lock()
		defer job.mu.Unlock()
		history = timing.Clone()
		for i := range timing.Objects {
			o := timing.Objects[i]
			job.entry(o.Ref).Timing = &o
		}
	}()

	// One reading per dataset, from a fixed set of workers rather than one
	// goroutine each. The client's ceiling would hold the instance to the same
	// load either way, but a thousand goroutines waiting on it are a thousand
	// places ahead of any other background read that starts after this one —
	// the code index, or this project's next reading after a refresh.
	datasets := make(chan model.Node)
	for range dss.DefaultConcurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range datasets {
				if mine, _ := job.claim(n.ID); mine != nil {
					job.readDataset(ctx, n, mine)
				}
			}
		}()
	}
	for _, n := range job.graph.Nodes {
		if n.Kind == model.KindDataset && ctx.Err() == nil {
			datasets <- n
		}
	}
	close(datasets)
	wg.Wait()

	// A dataset a click took over is the click's to finish, and the answer
	// is not complete until it has.
	job.mu.Lock()
	pending := make([]chan struct{}, 0, len(job.claimed))
	for _, ch := range job.claimed {
		pending = append(pending, ch)
	}
	job.mu.Unlock()
	for _, ch := range pending {
		select {
		case <-ch:
		case <-ctx.Done():
		}
	}

	out := &DetailsResponse{Project: job.project, Nodes: map[string]*NodeDetails{}}
	job.mu.Lock()
	for id, d := range job.nodes {
		copied := *d
		out.Nodes[id] = &copied
	}
	job.mu.Unlock()
	out.ReadMS = time.Since(start).Milliseconds()
	return out, history
}

// claim takes a dataset for reading. The first to ask gets a channel to close
// once it is done; anyone after gets the first one's, to wait on.
func (job *detailsJob) claim(id string) (mine, theirs chan struct{}) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if ch, ok := job.claimed[id]; ok {
		return nil, ch
	}
	ch := make(chan struct{})
	job.claimed[id] = ch
	return ch, nil
}

// readDataset reads one dataset's metrics, and its definition when the flow
// did not carry it, then closes done.
func (job *detailsJob) readDataset(ctx context.Context, n model.Node, done chan struct{}) {
	defer close(done)
	owner := job.project
	if n.ForeignProject != "" {
		owner = n.ForeignProject
	}
	name := strings.TrimPrefix(n.ID, owner+".")
	metrics := job.client.DatasetMetrics(ctx, owner, name)
	var details []model.Detail
	var unread string
	if n.Details == nil {
		if settings, err := job.client.DatasetSettings(ctx, owner, name); err != nil {
			unread = "illisible : " + err.Error()
		} else {
			details = settings.Details()
		}
	}
	job.prog.step(unread == "" && !metrics.Unreadable)
	// The first one is named, the inspector says the rest object by object.
	if unread != "" {
		job.prog.setNote(name + " : définition " + unread)
	} else if metrics.Unreadable {
		job.prog.setNote(name + " : " + metrics.Note)
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	d := job.entry(n.ID)
	d.Metrics, d.Details, d.Unread = metrics, details, unread
}

// object is one object's details, without waiting for the rest of the
// project: what the reading already has, or the dataset read now, in the
// lane of what someone is waiting on. A recipe's details are its line in the
// build history, which is the reading's very first request.
func (job *detailsJob) object(ctx context.Context, id string) (*NodeDetails, error) {
	if n, ok := job.graph.Node(id); ok && n.Kind == model.KindDataset {
		mine, theirs := job.claim(id)
		if mine != nil {
			// Not the request's context: whoever waits on this claim — the
			// reading itself, at its end — must not see it fail because the
			// page moved on to another object.
			readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			job.readDataset(readCtx, n, mine)
			cancel()
		} else {
			select {
			case <-theirs:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	select {
	case <-job.timed:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	d := job.nodes[id]
	if d == nil {
		return nil, nil
	}
	copied := *d
	return &copied, nil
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

	// One object, for the inspector open on it: not worth waiting for the
	// whole project.
	if id := q.Get("object"); id != "" {
		resp := &DetailsResponse{Project: project, Nodes: map[string]*NodeDetails{}}
		d, err := job.object(r.Context(), id)
		if err != nil {
			return
		}
		if d != nil {
			resp.Nodes[id] = d
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// A refresh in the meantime cancels this reading and starts another; what
	// the cancelled one managed is half an answer, so the wait moves on to the
	// one that replaced it.
	for {
		select {
		case <-job.done:
		case <-r.Context().Done():
			return
		}
		s.cacheMu.RLock()
		next := s.details[key]
		resp := job.resp
		s.cacheMu.RUnlock()
		if next == nil || next == job {
			writeJSON(w, http.StatusOK, resp)
			return
		}
		job = next
	}
}

// recentDetails is the reading of this project that is running or recent
// enough to answer from, without starting one.
func (s *Server) recentDetails(key string) *detailsJob {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	job := s.details[key]
	if job == nil || (!job.finished.IsZero() && time.Since(job.finished) > CacheTTL) {
		return nil
	}
	return job
}

// history is what a finished reading knows that the durations view would
// otherwise read again: the build history, as a copy the caller may write to,
// and every metric that could be read. Nil while it runs.
func (job *detailsJob) history(s *Server) (*dss.Timing, map[string]*dss.DatasetMetrics) {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	if job.finished.IsZero() || job.timing == nil {
		return nil, nil
	}
	metrics := make(map[string]*dss.DatasetMetrics, len(job.resp.Nodes))
	for id, d := range job.resp.Nodes {
		// A metric that could not be read is read again rather than reported
		// as unread on the strength of an earlier failure.
		if d.Metrics != nil && d.Metrics.Note == "" {
			metrics[id] = d.Metrics
		}
	}
	return job.timing.Clone(), metrics
}
