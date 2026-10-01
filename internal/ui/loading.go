package ui

// What the project's background readings have got to, for the indicator
// beside the zoom.
//
// Opening a project starts readings nobody is waiting on yet — every dataset's
// metrics, every object's history — and they decide whether the first click
// answers at once or after a second. Without a word about them, a panel that
// opens half-filled reads as a bug; with one, it reads as "not there yet". The
// readings count themselves as they go, and this answers from those counters
// alone: asking costs no request to DSS, so the page can ask often.

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// progress is one background reading's counters. total is zero while what
// there is to read is not known yet.
type progress struct {
	total, done, failed atomic.Int64

	mu       sync.Mutex
	started  time.Time
	finished time.Time // zero while running
	note     string    // why part of it could not be read, said where it stopped
}

func newProgress() *progress { return &progress{started: time.Now()} }

func (p *progress) step(ok bool) {
	p.done.Add(1)
	if !ok {
		p.failed.Add(1)
	}
}

func (p *progress) setNote(note string) {
	p.mu.Lock()
	if p.note == "" {
		p.note = note
	}
	p.mu.Unlock()
}

func (p *progress) finish() {
	p.mu.Lock()
	p.finished = time.Now()
	p.mu.Unlock()
}

// LoadTask is one reading as the indicator shows it.
type LoadTask struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Done  int64  `json:"done"`
	// Total is zero while the reading does not know yet how much there is.
	Total     int64  `json:"total"`
	Failed    int64  `json:"failed,omitempty"`
	Running   bool   `json:"running"`
	Note      string `json:"note,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
}

func (p *progress) task(id, label string) LoadTask {
	p.mu.Lock()
	defer p.mu.Unlock()
	end := p.finished
	if end.IsZero() {
		end = time.Now()
	}
	return LoadTask{
		ID: id, Label: label,
		Done: p.done.Load(), Total: p.total.Load(), Failed: p.failed.Load(),
		Running:   p.finished.IsZero(),
		Note:      p.note,
		ElapsedMS: end.Sub(p.started).Milliseconds(),
	}
}

// LoadingResponse is every background reading of one project.
type LoadingResponse struct {
	Project string     `json:"project"`
	Tasks   []LoadTask `json:"tasks"`
}

func (s *Server) handleFlowLoading(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, s.loading(key, project))
}

// loading reads the counters of whatever has been started for the project. A
// reading that was never started is left out rather than shown as waiting:
// nothing is going to fill it.
func (s *Server) loading(key, project string) *LoadingResponse {
	out := &LoadingResponse{Project: project, Tasks: []LoadTask{}}
	s.cacheMu.RLock()
	job := s.details[key]
	s.cacheMu.RUnlock()
	if job != nil && job.prog != nil {
		out.Tasks = append(out.Tasks, job.prog.task("details", "Métriques et durées"))
	}
	s.hist.mu.Lock()
	var hp *progress
	if ph := s.hist.by[key]; ph != nil {
		hp = ph.prog
	}
	s.hist.mu.Unlock()
	if hp != nil {
		out.Tasks = append(out.Tasks, hp.task("history", "Historique Git"))
	}
	return out
}
