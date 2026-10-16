package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"dku/internal/dss"
)

func TestEachBundleCountsTheSavesAfterIt(t *testing.T) {
	project := []dss.Commit{
		{ID: "head", Time: 300},
		{ID: "x", Time: 250},
		// Same second as x, older in the log: the order decides, not the time.
		{ID: "b", Time: 250, Bundles: []dss.BundleTag{{ID: "v2", Time: 260}}},
		{ID: "y", Time: 150},
		{ID: "older", Time: 100, Bundles: []dss.BundleTag{{ID: "v1"}}},
	}
	// z is older than the scanned log, so older than every bundle in it.
	object := []dss.Commit{{ID: "x", Time: 250}, {ID: "y", Time: 150}, {ID: "z", Time: 50}}
	got := bundlePoints(project, object)
	if len(got) != 2 {
		t.Fatalf("bundles = %+v", got)
	}
	if b := got[0]; b.ID != "v2" || b.Commit != "b" || b.Since != 1 {
		t.Fatalf("newest = %+v", b)
	}
	if b := got[1]; b.ID != "v1" || b.Since != 2 {
		t.Fatalf("oldest = %+v", b)
	}
	if bundlePoints([]dss.Commit{{ID: "head"}}, object) != nil {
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

// What a session read is kept on disk by commit: the next session, at the same
// newest commit, reads none of it again, and one where the project moved
// reads again only what the commits in between touched. A cache kept for
// another instance behind the same name is not used.
func TestAHistoryOutlivesTheSession(t *testing.T) {
	var mu sync.Mutex
	head, touched := "c1", ""
	pathReads := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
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
	dir := t.TempDir()
	session := func(url string) {
		t.Helper()
		s := newTestServer(t, url)
		s.KeepHistoriesIn(dir)
		for _, name := range []string{"a", "b"} {
			if rec := request(t, s, "/api/history?project=P&kind=recipe&type=python&name="+name); rec.Code != http.StatusOK {
				t.Fatalf("history %s: %d %s", name, rec.Code, rec.Body)
			}
		}
		// What the tab read on demand is kept when the background
		// reading ends; the test has no flow, so it says so itself.
		s.saveHistory("dev/P", url)
	}
	reads := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return pathReads["recipes/"+name+".json"]
	}

	session(srv.URL)
	session(srv.URL)
	if reads("a") != 1 || reads("b") != 1 {
		t.Fatalf("same commit, next session: a read %d, b read %d times, want once each", reads("a"), reads("b"))
	}
	mu.Lock()
	head, touched = "c2", "recipes/b.py"
	mu.Unlock()
	session(srv.URL)
	if reads("a") != 1 || reads("b") != 2 {
		t.Fatalf("a commit that touched b: a read %d, b read %d times", reads("a"), reads("b"))
	}

	// The same name, pointed at another DSS: nothing kept is vouched for.
	other := httptest.NewServer(srv.Config.Handler)
	defer other.Close()
	session(other.URL)
	if reads("a") != 2 {
		t.Fatalf("another instance read a from the cache of the first (%d reads)", reads("a"))
	}
}

// An earlier version of a recipe's code is the code on DSS with the patch since
// that save undone — and is refused when the project has changes not yet
// committed, or when the code on DSS is not the newest commit's.
func TestARecipeCodeIsRestoredFromThePatchSinceItsSave(t *testing.T) {
	uncommitted := false
	payload := "print('b')\nprint(2)\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			fmt.Fprintf(w, `{"hasUncommittedChanges":%v}`, uncommitted)
		case strings.HasSuffix(r.URL.Path, "/git/actions/log"):
			fmt.Fprint(w, `{"entries":[{"commit":"new","author":"me","message":"Saved recipe: P.clean","timestamp":"2026-10-01T07:00:00.000Z"}]}`)
		case strings.HasSuffix(r.URL.Path, "/git/actions/diff"):
			if r.URL.Query().Get("commitFrom") != "old" || r.URL.Query().Get("commitTo") != "new" {
				http.Error(w, `{"message":"commit inconnu"}`, http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"entries":[
			  {"changeType":"MODIFY","oldPath":"recipes/clean.py","newPath":"recipes/clean.py",
			   "fileChange":{"patch":["@@ -1,2 +1,2 @@","-print('a')","+print('b')"," print(2)"]}},
			  {"changeType":"MODIFY","oldPath":"recipes/clean.json","newPath":"recipes/clean.json",
			   "fileChange":{"patch":["@@ -1,1 +1,1 @@","-x","+y"]}}]}`)
		case strings.Contains(r.URL.Path, "/recipes/clean"):
			fmt.Fprintf(w, `{"recipe":{"name":"clean","type":"python"},"payload":%q}`, payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := newTestServer(t, srv.URL)
	restore := func(version string) (int, RestoreResponse, string) {
		rec := request(t, s, "/api/history/restore?project=P&name=clean&type=python&version="+version)
		var out RestoreResponse
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}

	code, got, body := restore("old")
	if code != http.StatusOK || got.Code != "print('a')\nprint(2)\n" || got.Unchanged || !got.SettingsChanged {
		t.Fatalf("restauré : %d %s", code, body)
	}
	if code, got, body := restore("new"); code != http.StatusOK || !got.Unchanged || got.Code != payload {
		t.Fatalf("la version la plus récente : %d %s", code, body)
	}

	payload = "print('c')\nprint(2)\n"
	if code, _, body := restore("old"); code != http.StatusUnprocessableEntity || !strings.Contains(body, "ne peut pas être reconstruite") {
		t.Fatalf("un code qui a dérivé : %d %s", code, body)
	}
	payload, uncommitted = "print('b')\nprint(2)\n", true
	if code, _, body := restore("old"); code != http.StatusUnprocessableEntity || !strings.Contains(body, "pas encore commitées") {
		t.Fatalf("des modifications non commitées : %d %s", code, body)
	}
}
