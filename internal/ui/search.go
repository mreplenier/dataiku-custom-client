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

// lookup returns the instance's index, or nil when there is none, when the one
// there has gone stale, or when a fresh one was asked for. It registers
// nothing: an index is only installed once there is something to fill it with,
// so a failed first search cannot leave an empty one behind to be served for
// the next half hour.
func (s *searchStore) lookup(instance string, fresh bool) *dss.CodeIndex {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.by[instance]
	if ok && !fresh && time.Since(cur.started) < codeIndexTTL {
		return cur.ix
	}
	return nil
}

// install puts an index in place and stops whatever was filling the one it
// replaces. The index and its cancel go in together: registering the index
// first and attaching its cancel seconds later left a window where a second
// request saw nothing to cancel and then had its own entry overwritten.
func (s *searchStore) install(instance string, ix *dss.CodeIndex, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.by[instance]; ok && cur.cancel != nil {
		cur.cancel()
	}
	s.by[instance] = &searchIndex{ix: ix, started: time.Now(), cancel: cancel}
}

// forget drops every index, which a settings change has to do: they are keyed
// by instance name and their contents depend on the URL and the key behind it.
func (s *searchStore) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cur := range s.by {
		if cur.cancel != nil {
			cur.cancel()
		}
	}
	s.by = map[string]*searchIndex{}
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

	ix := s.search.lookup(instanceName, q.Get("refresh") == "1")
	if ix == nil {
		// What to read, and it is fetched *before* anything is registered: a
		// failure here must leave the store as it was, or the next half hour of
		// searches answers out of an index nothing will ever fill.
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		refs, lost, err := client.InstanceCodeRefs(ctx, 0)
		if err != nil {
			writeError(w, err)
			return
		}

		// Detached from the request: the fill outlives the search that started
		// it, which is the whole point of answering from a partial index.
		ix = dss.NewCodeIndex()
		// A project that could not be read is a hole in every search from now
		// on, and there is no other screen that would say so: the code search
		// is the only thing here that reads the whole instance.
		for _, l := range lost {
			ix.MarkUnread(l.Ref, l.Reason)
		}
		// In the background lane: every recipe of the instance is read here,
		// and a click meanwhile should not wait for a slot behind them.
		fillCtx, fillCancel := context.WithTimeout(dss.Background(context.Background()), indexBudget)
		s.search.install(instanceName, ix, fillCancel)
		go func() {
			defer fillCancel()
			ix.Fill(fillCtx, client, refs)
		}()
	}

	res := ix.Search(strings.TrimSpace(q.Get("q")), dss.SearchOptions{})
	writeJSON(w, http.StatusOK, CodeSearchResponse{CodeResult: res, Instance: instanceName})
}
