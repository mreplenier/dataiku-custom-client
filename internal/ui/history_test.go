package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/dss"
)

func TestTheLastBundleCountsTheSavesAfterIt(t *testing.T) {
	project := []dss.Commit{
		{ID: "head", Time: 300},
		{ID: "b", Time: 200, Bundles: []dss.BundleTag{{ID: "v2", Time: 210}}},
		{ID: "older", Time: 100, Bundles: []dss.BundleTag{{ID: "v1"}}},
	}
	object := []dss.Commit{{ID: "x", Time: 250}, {ID: "y", Time: 150}}
	b := lastBundle(project, object)
	if b == nil || b.ID != "v2" || b.Commit != "b" || b.Since != 1 {
		t.Fatalf("bundle = %+v", b)
	}
	if lastBundle([]dss.Commit{{ID: "head"}}, object) != nil {
		t.Fatal("no tag, no bundle")
	}
}

// The cache is kept by commit: the same newest commit answers from memory, a
// newer one re-reads only the objects whose files the commits in between
// touched.
func TestAHistoryIsReadAgainOnlyWhenItsFilesChanged(t *testing.T) {
	head := "c1"
	touched := ""
	pathReads := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(r.URL.Path, "/git/actions/log"):
			if p := q.Get("path"); p != "" {
				pathReads[p]++
			}
			fmt.Fprintf(w, `{"entries":[{"commit":%q,"author":"me","message":"Saved recipe: P.x","timestamp":"2026-10-01T07:00:00.000Z"}]}`, head)
		case strings.HasSuffix(r.URL.Path, "/git/actions/diff"):
			fmt.Fprintf(w, `{"entries":[{"changeType":"MODIFY","oldPath":%q,"newPath":%q,"fileChange":{"patch":[]}}]}`, touched, touched)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := newTestServer(t, srv.URL)
	open := func(name string) {
		t.Helper()
		if rec := request(t, s, "/api/history?project=P&kind=recipe&type=python&name="+name); rec.Code != http.StatusOK {
			t.Fatalf("history %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	reads := func(name string) int { return pathReads["recipes/"+name+".json"] }

	open("a")
	open("a")
	if reads("a") != 1 {
		t.Fatalf("same commit: a read %d times, want once", reads("a"))
	}
	head, touched = "c2", "recipes/b.py"
	open("a")
	if reads("a") != 1 {
		t.Fatalf("a commit that touched b only: a read %d times", reads("a"))
	}
	head, touched = "c3", "recipes/a.py"
	open("a")
	if reads("a") != 2 {
		t.Fatalf("a commit that touched a's code: a read %d times, want twice", reads("a"))
	}
}
