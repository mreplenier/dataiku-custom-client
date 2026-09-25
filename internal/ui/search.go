package ui

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
)

// Searching the code of a whole instance.
//
// The index is per instance and built once, in the background, off the instance
// graph — which already names every recipe and says which ones are code. The
// first search starts it and answers from what has arrived; the ones after
// answer from more. Blocking until a thousand recipes have been read would put
// a minute between a question and its first word, for an answer that is
// perfectly usable at nine hundred as long as it says so.

// codeIndexTTL is how long an index is reused. Long, because code changes when
// someone edits it and an edit made here updates the index in place; what this
// covers is edits made elsewhere.
const codeIndexTTL = 30 * time.Minute

// indexBudget bounds a background fill, so a cancelled or unreachable instance
// cannot leave a goroutine reading forever.
const indexBudget = 10 * time.Minute

type searchIndex struct {
	ix      *dss.CodeIndex
	started time.Time
	cancel  context.CancelFunc
}

type searchStore struct {
	mu sync.Mutex
	by map[string]*searchIndex // by instance name
}

func newSearchStore() *searchStore { return &searchStore{by: map[string]*searchIndex{}} }

// get returns the instance's index, starting one if there is none or if the one
// there has gone stale. start is called with the index to fill, outside the
// lock, only when a new one was made.
func (s *searchStore) get(instance string, fresh bool) (*dss.CodeIndex, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.by[instance]
	if ok && !fresh && time.Since(cur.started) < codeIndexTTL {
		return cur.ix, false
	}
	if ok && cur.cancel != nil {
		cur.cancel()
	}
	ix := dss.NewCodeIndex()
	s.by[instance] = &searchIndex{ix: ix, started: time.Now()}
	return ix, true
}

func (s *searchStore) setCancel(instance string, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.by[instance]; ok {
		cur.cancel = cancel
	}
}

// known returns the instance's index if it has one, without starting anything.
// It is how a save updates the index it may not have built.
func (s *searchStore) known(instance string) *dss.CodeIndex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.by[instance]; ok {
		return cur.ix
	}
	return nil
}

// CodeSearchResponse is a search plus where it was run.
type CodeSearchResponse struct {
	*dss.CodeResult
	Instance string `json:"instance"`
}

func (s *Server) handleCodeSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	instanceName := client.Instance().Name

	ix, started := s.search.get(instanceName, q.Get("refresh") == "1")
	if started {
		// The graph says what to read. It comes from the same cache the instance
		// view fills, so opening that view first makes this free — and not
		// having opened it only costs the one graph fetch per project.
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		inst, err := client.InstanceFlow(ctx, dss.InstanceOptions{})
		if err != nil {
			writeError(w, err)
			return
		}
		refs := dss.CodeRefsOf(inst.Graph)

		// Detached from the request: the fill outlives the search that started
		// it, which is the whole point of answering from a partial index.
		fillCtx, fillCancel := context.WithTimeout(context.Background(), indexBudget)
		s.search.setCancel(instanceName, fillCancel)
		go func() {
			defer fillCancel()
			ix.Fill(fillCtx, client, refs)
		}()
	}

	res := ix.Search(strings.TrimSpace(q.Get("q")), dss.SearchOptions{})
	writeJSON(w, http.StatusOK, CodeSearchResponse{CodeResult: res, Instance: instanceName})
}
