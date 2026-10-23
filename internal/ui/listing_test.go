package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The listing read at start is the first request's answer, and only the
// first's: the next asks the instance again, since the page asking means it
// wants to know now.
func TestTheListingReadAheadServesTheFirstRequestOnly(t *testing.T) {
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/info"):
			fmt.Fprint(w, `{"authIdentifier":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			n := reads.Add(1)
			fmt.Fprintf(w, `[{"projectKey":"P%d"}]`, n)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := newTestServer(t, srv.URL)
	s.Warm()
	first := request(t, s, "/api/projects")
	if !strings.Contains(first.Body.String(), `"P1"`) || reads.Load() != 1 {
		t.Fatalf("first request read again (%d reads): %s", reads.Load(), first.Body)
	}
	second := request(t, s, "/api/projects")
	if !strings.Contains(second.Body.String(), `"P2"`) {
		t.Fatalf("second request was served the early listing: %s", second.Body)
	}
}

// A read ahead that failed is not the page's answer: its own request reads
// again, so a failure it shows is one that happened when it asked.
func TestAFailedReadAheadIsReadAgain(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			if fail.Load() {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `[{"projectKey":"P"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := newTestServer(t, srv.URL)
	s.Warm()
	s.lists.mu.Lock()
	e := s.lists.early["dev"]
	s.lists.mu.Unlock()
	if e == nil {
		t.Fatal("no read ahead started")
	}
	<-e.done
	fail.Store(false)
	rec := request(t, s, "/api/projects")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"P"`) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}
