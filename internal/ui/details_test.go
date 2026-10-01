package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

// The indicator reads the counters of the readings the flow fetch started, and
// what could not be read is said rather than counted as done: this instance
// has neither a build history nor a Git repository to give.
func TestLoadingSaysHowFarEachReadingGot(t *testing.T) {
	var hits int32
	s := newTestServer(t, detailsDSS(t, &hits).URL)
	request(t, s, "/api/flow?project=P&instance=dev")
	request(t, s, "/api/flow/details?project=P&instance=dev")

	var resp LoadingResponse
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := request(t, s, "/api/flow/loading?project=P&instance=dev")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		resp = LoadingResponse{}
		json.Unmarshal(rec.Body.Bytes(), &resp)
		running := false
		for _, task := range resp.Tasks {
			running = running || task.Running
		}
		if !running || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(resp.Tasks) != 2 {
		t.Fatalf("tasks = %+v", resp.Tasks)
	}
	details, history := resp.Tasks[0], resp.Tasks[1]
	if details.ID != "details" || details.Running || details.Done != 3 || details.Total != 3 || details.Failed != 1 {
		t.Errorf("details = %+v, want 3/3 with the build history failed", details)
	}
	if !strings.Contains(details.Note, "historique des builds") {
		t.Errorf("details note = %q", details.Note)
	}
	if history.ID != "history" || history.Running || !strings.Contains(history.Note, "Git") {
		t.Errorf("history = %+v, want stopped on the repository", history)
	}
}

// A project nothing was started for has nothing to report, rather than
// readings shown as waiting that nothing will fill.
func TestLoadingIsEmptyBeforeTheFlow(t *testing.T) {
	var hits int32
	s := newTestServer(t, detailsDSS(t, &hits).URL)
	rec := request(t, s, "/api/flow/loading?project=P&instance=dev")
	var resp LoadingResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(resp.Tasks) != 0 {
		t.Errorf("status %d, tasks %+v", rec.Code, resp.Tasks)
	}
}

// A click on one object does not wait for the whole project: here b's metrics
// never come while a is asked for, and a is answered anyway — read once, not
// once by the click and again by the reading.
func TestOneObjectIsAnsweredBeforeTheProject(t *testing.T) {
	release := make(chan struct{})
	var aHits int32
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
			w.Write([]byte(`[{"name":"a","type":"PostgreSQL"},{"name":"b","type":"PostgreSQL"}]`))
		case strings.HasSuffix(p, "/datasets/b/metrics/last/NP"):
			<-release
			w.Write([]byte(`{"metrics":[]}`))
		case strings.HasSuffix(p, "/datasets/a/metrics/last/NP"):
			atomic.AddInt32(&aHits, 1)
			w.Write([]byte(`{"metrics":[{"metric":{"id":"records:COUNT_RECORDS"},"lastValues":[{"value":"7"}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	s := newTestServer(t, srv.URL)
	request(t, s, "/api/flow?project=P&instance=dev")

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- request(t, s, "/api/flow/details?project=P&instance=dev&object=a") }()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("one object waited for the whole project")
	}
	var resp DetailsResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if a := resp.Nodes["a"]; a == nil || a.Metrics == nil || a.Metrics.Records != 7 {
		t.Fatalf("a = %+v (%s)", a, rec.Body.String())
	}
	if _, ok := resp.Nodes["b"]; ok {
		t.Error("the answer for a carried b")
	}

	close(release)
	full := request(t, s, "/api/flow/details?project=P&instance=dev")
	resp = DetailsResponse{}
	json.Unmarshal(full.Body.Bytes(), &resp)
	if a := resp.Nodes["a"]; a == nil || a.Metrics == nil || a.Metrics.Records != 7 {
		t.Errorf("the project's answer lost a: %+v", a)
	}
	if n := atomic.LoadInt32(&aHits); n != 1 {
		t.Errorf("a's metrics read %d times, want once", n)
	}
}

// Readings that take turns in the background lane each count their own turn:
// the history queued behind the metrics says so, and its clock does not run
// while it waits.
func TestAReadingQueuedBehindAnotherDoesNotCountItsWait(t *testing.T) {
	p := newProgress()
	p.wait(detailsLabel)
	time.Sleep(150 * time.Millisecond)
	if task := p.task("history", "Historique Git"); task.Waiting != detailsLabel || task.ElapsedMS > 100 {
		t.Fatalf("while queued: %+v, want waiting on the metrics with the clock stopped", task)
	}
	p.resume()
	time.Sleep(30 * time.Millisecond)
	p.finish()
	task := p.task("history", "Historique Git")
	if task.Waiting != "" || task.ElapsedMS < 25 || task.ElapsedMS >= 150 {
		t.Errorf("after: %+v, want ~30 ms of reading and no wait", task)
	}
}
