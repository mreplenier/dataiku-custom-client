package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"dku/internal/model"
)

// detailsDSS serves a project of two datasets and a recipe between them. The
// listing carries only a: b's definition has to be read on its own, which is the
// shape of an object the listing does not hold.
func detailsDSS(t *testing.T, metricsHits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/flow/zones/"), strings.HasSuffix(p, "/recipes/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(p, "/flow/graph/"):
			w.Write([]byte(`{"nodes":{
			 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["r"]},
			 "r":{"ref":"r","type":"RUNNABLE_RECIPE","predecessors":["a"],"successors":["b"]},
			 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["r"],"successors":[]}}}`))
		case strings.HasSuffix(p, "/P/datasets/"):
			w.Write([]byte(`[{"name":"a","type":"PostgreSQL","shortDesc":"Les clients",
			  "params":{"connection":"pg","schema":"dku","table":"A"}}]`))
		case strings.HasSuffix(p, "/datasets/b"):
			w.Write([]byte(`{"name":"b","type":"Filesystem","params":{"connection":"fs","path":"/data/b"}}`))
		case strings.HasSuffix(p, "/metrics/last/NP"):
			atomic.AddInt32(metricsHits, 1)
			w.Write([]byte(`{"metrics":[{"metric":{"id":"records:COUNT_RECORDS"},"lastValues":[{"value":"42"}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The definition comes with the flow: selecting a dataset has nothing left to
// ask for its address.
func TestTheFlowCarriesEachDatasetsLines(t *testing.T) {
	var hits int32
	s := newTestServer(t, detailsDSS(t, &hits).URL)

	rec := request(t, s, "/api/flow?project=P&instance=dev")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var flow FlowResponse
	json.Unmarshal(rec.Body.Bytes(), &flow)
	var a *FlowNode
	for i := range flow.Nodes {
		if flow.Nodes[i].ID == "a" {
			a = &flow.Nodes[i]
		}
	}
	want := []model.Detail{
		{Label: "Connexion", Value: "pg"},
		{Label: "Table", Value: "dku.A"},
		{Label: "Description", Value: "Les clients", Kind: "prose"},
	}
	if a == nil || len(a.Details) != len(want) {
		t.Fatalf("a = %+v", a)
	}
	for i := range want {
		if a.Details[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, a.Details[i], want[i])
		}
	}
}

// The metrics are read once for the project, started by the flow fetch, and a
// second ask shares that reading instead of starting another.
func TestDetailsAreReadOnceForTheWholeProject(t *testing.T) {
	var hits int32
	s := newTestServer(t, detailsDSS(t, &hits).URL)
	request(t, s, "/api/flow?project=P&instance=dev")

	var resp DetailsResponse
	for i := 0; i < 2; i++ {
		rec := request(t, s, "/api/flow/details?project=P&instance=dev")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		json.Unmarshal(rec.Body.Bytes(), &resp)
	}
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Errorf("metrics read %d times, want once per dataset (2)", n)
	}
	a, b := resp.Nodes["a"], resp.Nodes["b"]
	if a == nil || a.Metrics == nil || a.Metrics.Records != 42 {
		t.Fatalf("a = %+v", a)
	}
	// a's lines came with the flow and are not repeated; b's could only be
	// read on their own, and are here.
	if len(a.Details) != 0 {
		t.Errorf("a's details repeated: %+v", a.Details)
	}
	if b == nil || len(b.Details) != 2 || b.Details[1].Value != "/data/b" {
		t.Errorf("b = %+v", b)
	}
	if _, ok := resp.Nodes["r"]; ok {
		t.Error("a recipe has no metrics to read, and no history here")
	}
}
