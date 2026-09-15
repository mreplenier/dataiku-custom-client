package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A flow of four objects in a chain, and two finished builds over it.
const timingFlow = `{"nodes":{
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["r"]},
 "r":{"ref":"r","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["a"],"successors":["b"]},
 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["r"],"successors":[]}}}`

func timingServer(t *testing.T) *Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[{"id":"amont","name":"Amont","items":[{"objectId":"a","objectType":"DATASET"}]},
			                 {"id":"aval","name":"Aval","items":[{"objectId":"b","objectType":"DATASET"},
			                                                     {"objectId":"r","objectType":"RECIPE"}]}]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(timingFlow))
		case strings.HasSuffix(r.URL.Path, "/jobs/"):
			w.Write([]byte(`[{"id":"j2","stableState":"DONE","startTime":2000,"endTime":2900},
			                 {"id":"j1","stableState":"DONE","startTime":1000,"endTime":1900}]`))
		case strings.Contains(r.URL.Path, "/jobs/j2/"):
			w.Write([]byte(`{"activities":{
			  "x":{"targetDataset":"a","state":"DONE","startTime":2000,"endTime":2100},
			  "y":{"targetDataset":"b","state":"DONE","startTime":2100,"endTime":2900}}}`))
		case strings.Contains(r.URL.Path, "/jobs/j1/"):
			w.Write([]byte(`{"activities":{
			  "x":{"targetDataset":"a","state":"DONE","startTime":1000,"endTime":1300},
			  "y":{"targetDataset":"b","state":"DONE","startTime":1300,"endTime":1900}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return newTestServer(t, srv.URL)
}

// The durations, the total, the slowest — and the chain the build waits on,
// which is the one thing here that needs the flow as well as the history.
func TestTimingAddsUpTheHistoryAndFindsTheChain(t *testing.T) {
	s := timingServer(t)

	rec := request(t, s, "/api/timing?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp TimingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("réponse illisible: %v", err)
	}
	if resp.Jobs != 2 {
		t.Errorf("%d builds lus", resp.Jobs)
	}
	// b last took 800, a took 100: 900 in all, and b is the slowest.
	if resp.Total != 900 || resp.Slowest != 800 {
		t.Errorf("total = %d, plus lent = %d", resp.Total, resp.Slowest)
	}
	if resp.Objects[0].Ref != "b" || resp.Objects[0].MeanMS != 700 {
		t.Errorf("premier = %+v", resp.Objects[0])
	}
	if got := strings.Join(resp.Critical, " → "); got != "a → r → b" {
		t.Errorf("chemin = %q", got)
	}
	// Said once, here, rather than three times in the page.
	if resp.TotalText != "900 ms" || resp.CriticalText == "" {
		t.Errorf("textes = %q / %q", resp.TotalText, resp.CriticalText)
	}

	// Rolled up per zone, for the zoom where the cards are gone and the boxes
	// are all there is: heaviest first, with each one's share and how much of
	// the wait is inside it.
	if len(resp.Zones) != 2 {
		t.Fatalf("zones = %+v", resp.Zones)
	}
	aval := resp.Zones[0]
	if aval.ID != "aval" || aval.Total != 800 {
		t.Errorf("zone la plus lourde = %+v", aval)
	}
	if aval.Share < 0.88 || aval.Share > 0.89 {
		t.Errorf("part = %.3f, attendait 800/900", aval.Share)
	}
	// The chain runs through both, so both carry some of the wait.
	if aval.Critical != 800 || resp.Zones[1].Critical != 100 {
		t.Errorf("attente par zone = %d / %d", aval.Critical, resp.Zones[1].Critical)
	}
	if aval.Text != "800 ms" || aval.CriticalText != "800 ms" {
		t.Errorf("textes de zone = %q / %q", aval.Text, aval.CriticalText)
	}
}

// A project DSS holds no finished build for is not a failure: there is simply
// nothing to measure, and the answer says so by being empty.
func TestTimingOfAProjectNeverBuilt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/jobs/") {
			w.Write([]byte(`[]`))
			return
		}
		w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	s := newTestServer(t, srv.URL)

	rec := request(t, s, "/api/timing?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp TimingResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Jobs != 0 || len(resp.Objects) != 0 || resp.Total != 0 {
		t.Errorf("réponse = %+v", resp)
	}
}
