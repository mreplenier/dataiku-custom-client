package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/model"
)

// fakeDSS serves a synthetic flow of the requested size in the documented
// payload shape: nodes keyed by ref, edges implicit in successors.
//
// hits counts graph fetches only. Loading a flow also reads the zones, and the
// caching tests are about how often the flow itself is re-read.
func fakeDSS(t *testing.T, nodeCount int, hits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			// A project with no zones, which is the common case and the one the
			// rest of these tests are not about.
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			if hits != nil {
				atomic.AddInt32(hits, 1)
			}
			w.Write([]byte(syntheticFlow(nodeCount)))
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			w.Write([]byte(`[{"projectKey":"SALES","name":"Sales"},{"projectKey":"RISK","name":"Risk"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// syntheticFlow alternates datasets and recipes, which is the shape DSS
// produces, and chains them so the layout has real depth to work with.
func syntheticFlow(n int) string {
	type node struct {
		Ref          string   `json:"ref"`
		Type         string   `json:"type"`
		RecipeType   string   `json:"recipeType,omitempty"`
		Predecessors []string `json:"predecessors"`
		Successors   []string `json:"successors"`
	}
	nodes := map[string]node{}
	name := func(i int) string { return fmt.Sprintf("obj%04d", i) }
	for i := 0; i < n; i++ {
		nd := node{Ref: name(i), Predecessors: []string{}, Successors: []string{}}
		if i%2 == 0 {
			nd.Type = "COMPUTABLE_DATASET"
		} else {
			nd.Type = "RUNNABLE_RECIPE"
			nd.RecipeType = "python"
		}
		if i > 0 {
			nd.Predecessors = append(nd.Predecessors, name(i-1))
		}
		if i < n-1 {
			nd.Successors = append(nd.Successors, name(i+1))
		}
		nodes[name(i)] = nd
	}
	payload, _ := json.Marshal(map[string]any{"nodes": nodes})
	return string(payload)
}

func newTestServer(t *testing.T, dssURL string) *Server {
	t.Helper()
	t.Setenv("DKU_DEV_API_KEY", "test-key")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: dssURL, Role: config.RoleDesign},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// request issues an authenticated call against the UI server.
func request(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-DKU-Token", s.Token())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func post(t *testing.T, s *Server, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("X-DKU-Token", s.Token())
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// A local server is reachable from any page the user has open, so an
// unauthenticated call must be refused outright.
func TestAPIRequiresSessionToken(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)

	for _, path := range []string{"/api/instances", "/api/projects", "/api/flow?project=SALES"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without a token: status %d, want %d", path, rec.Code, http.StatusForbidden)
		}
	}
}

func TestWrongTokenIsRejected(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	req := httptest.NewRequest(http.MethodGet, "/api/instances", nil)
	req.Header.Set("X-DKU-Token", strings.Repeat("0", 64))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// A page on the web could hold a valid-looking token if one ever leaked; the
// Origin check is the second line of defence.
func TestForeignOriginIsRejected(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	req := httptest.NewRequest(http.MethodGet, "/api/instances", nil)
	req.Header.Set("X-DKU-Token", s.Token())
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestIndexServesTokenToThePage(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, s.Token()) {
		t.Error("index should carry the session token so the first API call is authenticated")
	}
	// The token must not be cached across restarts, when it is regenerated.
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

// A module announced only by the import that needs it costs one round trip per
// level of imports before the page runs.
func TestIndexAnnouncesEveryModule(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()

	modules, _ := fs.Glob(assetsFS, "assets/*.js")
	if len(modules) < 10 {
		t.Fatalf("%d modules embedded, the glob is wrong", len(modules))
	}
	for _, m := range modules {
		link := `<link rel="modulepreload" href="/static/` + strings.TrimPrefix(m, "assets/") + `">`
		if !strings.Contains(body, link) {
			t.Errorf("index does not preload %s", m)
		}
	}
}

func TestStaticAssetsAreEmbedded(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	for _, asset := range []string{"/static/app.css", "/static/app.js", "/static/flow.js"} {
		req := httptest.NewRequest(http.MethodGet, asset, nil)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", asset, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s is empty", asset)
		}
	}
}

func TestFlowEndpointReturnsLaidOutNodes(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 12, nil).URL)
	rec := request(t, s, "/api/flow?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var resp FlowResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if resp.ProjectKey != "SALES" {
		t.Errorf("projectKey = %q, want SALES", resp.ProjectKey)
	}
	if len(resp.Nodes) != 12 {
		t.Fatalf("want 12 nodes, got %d", len(resp.Nodes))
	}
	if resp.Stats.NodeCount != 12 || resp.Stats.EdgeCount != 11 {
		t.Errorf("stats = %+v, want 12 nodes and 11 edges", resp.Stats)
	}
	// A chain must produce one layer per node.
	if resp.Stats.LayerCount != 12 {
		t.Errorf("layerCount = %d, want 12 for a chain", resp.Stats.LayerCount)
	}
	if resp.Width <= 0 || resp.Height <= 0 {
		t.Errorf("bounding box should be positive, got %.1f x %.1f", resp.Width, resp.Height)
	}

	// Every node needs the metadata the renderer draws, not just coordinates.
	for _, n := range resp.Nodes {
		if n.Name == "" {
			t.Errorf("node %q has no name", n.ID)
		}
		if n.Kind != "dataset" && n.Kind != "recipe" {
			t.Errorf("node %q has unexpected kind %q", n.ID, n.Kind)
		}
		if n.W <= 0 || n.H <= 0 {
			t.Errorf("node %q has no size", n.ID)
		}
	}
}

func TestFlowIsCachedAndRefreshBypassesCache(t *testing.T) {
	var hits int32
	s := newTestServer(t, fakeDSS(t, 6, &hits).URL)

	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("first call: status %d", rec.Code)
	}
	afterFirst := atomic.LoadInt32(&hits)

	rec := request(t, s, "/api/flow?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("second call: status %d", rec.Code)
	}
	if got := atomic.LoadInt32(&hits); got != afterFirst {
		t.Errorf("second call should be served from cache, DSS hits went %d -> %d", afterFirst, got)
	}
	var cached FlowResponse
	json.Unmarshal(rec.Body.Bytes(), &cached)
	if !cached.Stats.Cached {
		t.Error("a cached response should say so, otherwise the refresh button looks pointless")
	}

	if rec := request(t, s, "/api/flow?project=SALES&refresh=1"); rec.Code != http.StatusOK {
		t.Fatalf("refresh: status %d", rec.Code)
	}
	if got := atomic.LoadInt32(&hits); got <= afterFirst {
		t.Error("refresh=1 should bypass the cache and hit DSS again")
	}
}

func TestMissingProjectParameterIsABadRequest(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	rec := request(t, s, "/api/flow")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// A permission failure should arrive with the specific right to ask for, since
// that is the difference between a support ticket and a self-service fix.
func TestForbiddenResponseCarriesAnActionableHint(t *testing.T) {
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"not authorized"}`))
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	rec := request(t, s, "/api/flow?project=SECRET")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	var body errorResponse
	json.Unmarshal(rec.Body.Bytes(), &body)
	if !strings.Contains(body.Hint, "READ_CONF") {
		t.Errorf("hint should name the missing right, got %q", body.Hint)
	}
}

func TestUnknownProjectYieldsNotFoundWithHint(t *testing.T) {
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"no such project"}`))
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	rec := request(t, s, "/api/flow?project=nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
	var body errorResponse
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Hint == "" {
		t.Error("a 404 should hint at the case-sensitivity of project keys")
	}
}

func TestInstancesReportKeyAvailability(t *testing.T) {
	t.Setenv("DKU_DEV_API_KEY", "test-key")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: "https://dev.example.com", Role: config.RoleDesign},
			{Name: "prod", URL: "https://prod.example.com", Role: config.RoleAutomation},
		},
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := request(t, s, "/api/instances")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Instances []InstanceInfo `json:"instances"`
		Default   string         `json:"default"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)

	if len(body.Instances) != 2 {
		t.Fatalf("want 2 instances, got %d", len(body.Instances))
	}
	dev, prod := body.Instances[0], body.Instances[1]
	if !dev.HasKey {
		t.Error("dev has a key in the environment and should report it")
	}
	if !dev.Writable {
		t.Error("a design instance should be writable")
	}
	if prod.HasKey {
		t.Error("prod has no key and should not claim one")
	}
	if prod.Writable {
		t.Error("an automation instance must not be reported as writable")
	}
}

// The layout runs server-side on every request, so its cost has to stay well
// inside a frame even for a flow far larger than a real project.
func BenchmarkFlowEndpoint2000Nodes(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(syntheticFlow(2000)))
	}))
	defer srv.Close()

	b.Setenv("DKU_DEV_API_KEY", "k")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances:       []config.Instance{{Name: "dev", URL: srv.URL, Role: config.RoleDesign}},
	}
	s, _ := New(cfg, nil)
	handler := s.Handler()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// A distinct project key each time so the cache never answers.
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/flow?project=P%d", i), nil)
		req.Header.Set("X-DKU-Token", s.Token())
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
}

// zonedDSS serves a two-zone flow: three objects, the first two zoned together
// and the third in a zone of its own.
func zonedDSS(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[
			  {"id":"zin","name":"Ingestion","color":"#4c8dff",
			   "items":[{"objectId":"src","objectType":"DATASET"},
			            {"objectId":"clean","objectType":"RECIPE"}]},
			  {"id":"zout","name":"Diffusion","color":"#46c0a0",
			   "items":[{"objectId":"out","objectType":"DATASET"}]},
			  {"id":"zempty","name":"Vide","items":[{"objectId":"absent","objectType":"DATASET"}]}
			]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(`{"nodes":{
			  "src":{"ref":"src","type":"COMPUTABLE_DATASET","successors":["clean"],"predecessors":[]},
			  "clean":{"ref":"clean","type":"RUNNABLE_RECIPE","recipeType":"python","successors":["out"],"predecessors":["src"]},
			  "out":{"ref":"out","type":"COMPUTABLE_DATASET","successors":[],"predecessors":["clean"]}
			}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFlowCarriesZoneBandsAndPerNodeZones(t *testing.T) {
	s := newTestServer(t, zonedDSS(t).URL)
	rec := request(t, s, "/api/flow?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp FlowResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	if len(resp.Zones) != 2 {
		t.Fatalf("want the 2 zones that have nodes here, got %d: %+v", len(resp.Zones), resp.Zones)
	}
	if resp.Zones[0].Name != "Ingestion" || resp.Zones[0].Color != "#4c8dff" {
		t.Errorf("first band = %+v, want the Ingestion zone with its colour", resp.Zones[0])
	}
	if resp.Stats.ZoneCount != 2 {
		t.Errorf("stats report %d zones, want 2", resp.Stats.ZoneCount)
	}

	byID := map[string]FlowNode{}
	for _, n := range resp.Nodes {
		byID[n.ID] = n
	}
	if got := byID["src"].Zone; got != "zin" {
		t.Errorf("src is in zone %q, want zin", got)
	}
	if got := byID["out"].Zone; got != "zout" {
		t.Errorf("out is in zone %q, want zout", got)
	}
}

// Zones are decoration over a graph that stands without them, so an instance
// that will not serve them must still serve the flow.
func TestUnavailableZonesDoNotFailTheFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/flow/graph/") {
			w.Write([]byte(syntheticFlow(4)))
			return
		}
		// Everything else, zones included, is refused.
		http.Error(w, `{"message":"no such endpoint"}`, http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	s := newTestServer(t, srv.URL)
	rec := request(t, s, "/api/flow?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp FlowResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Nodes) != 4 {
		t.Errorf("want the flow's 4 nodes, got %d", len(resp.Nodes))
	}
	if len(resp.Zones) != 0 {
		t.Errorf("want no bands when zones are unavailable, got %d", len(resp.Zones))
	}
}

// schemaDSS serves two datasets, one of which has no schema at all.
func schemaDSS(t *testing.T, hits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			if hits != nil {
				atomic.AddInt32(hits, 1)
			}
			w.Write([]byte(`[
			  {"name":"clients","type":"PostgreSQL","schema":{"columns":[
			     {"name":"client_id","type":"bigint"},{"name":"segment","type":"string"}]}},
			  {"name":"brut","type":"Filesystem"}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestColumnsIndexesEveryDatasetSchema(t *testing.T) {
	s := newTestServer(t, schemaDSS(t, nil).URL)
	rec := request(t, s, "/api/columns?project=SALES")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp ColumnsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.DatasetCount != 2 || resp.ColumnCount != 2 {
		t.Fatalf("counts = %d datasets / %d columns, want 2 / 2", resp.DatasetCount, resp.ColumnCount)
	}
	// Alphabetical, so a reader is not handed DSS's own ordering.
	if resp.Datasets[0].Name != "brut" {
		t.Errorf("first dataset = %q, want brut", resp.Datasets[0].Name)
	}
	// A dataset DSS knows nothing about stays in the index with no columns:
	// "no columns here" and "no such dataset" are different answers.
	if len(resp.Datasets[0].Columns) != 0 {
		t.Errorf("brut should have no columns, got %v", resp.Datasets[0].Columns)
	}
	if got := resp.Datasets[1].Columns[0].Name; got != "client_id" {
		t.Errorf("clients' first column = %q", got)
	}
}

// The index is heavier than the flow and most visits never need it, so it is
// worth caching and worth proving it is cached.
func TestColumnsAreCached(t *testing.T) {
	var hits int32
	s := newTestServer(t, schemaDSS(t, &hits).URL)
	for i := 0; i < 3; i++ {
		if rec := request(t, s, "/api/columns?project=SALES"); rec.Code != http.StatusOK {
			t.Fatalf("call %d: status %d", i, rec.Code)
		}
	}
	if hits != 1 {
		t.Errorf("DSS hits = %d, want 1", hits)
	}
	if rec := request(t, s, "/api/columns?project=SALES&refresh=1"); rec.Code != http.StatusOK {
		t.Fatalf("refresh: status %d", rec.Code)
	}
	if hits != 2 {
		t.Errorf("after refresh, DSS hits = %d, want 2", hits)
	}
}

// The flow reads the dataset listing for the types, and that listing carries
// every schema: the index the page asks for right after is already there.
func TestTheFlowLeavesTheColumnIndexBehind(t *testing.T) {
	schemas := schemaDSS(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(syntheticFlow(4)))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			resp, err := http.Get(schemas.URL + r.URL.Path)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			io.Copy(w, resp.Body)
		default:
			w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(srv.Close)

	s := newTestServer(t, srv.URL)
	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow: status %d, body %s", rec.Code, rec.Body.String())
	}
	rec := request(t, s, "/api/columns?project=SALES")
	var resp ColumnsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Cached {
		t.Error("the column index was read again instead of taken from the flow's listing")
	}
	if resp.DatasetCount != 2 || resp.ColumnCount != 2 {
		t.Errorf("counts = %d datasets / %d columns, want 2 / 2", resp.DatasetCount, resp.ColumnCount)
	}
}

func TestColumnsRequiresAProject(t *testing.T) {
	s := newTestServer(t, schemaDSS(t, nil).URL)
	if rec := request(t, s, "/api/columns"); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// recipeDSS serves two recipes — one code, one visual — and records writes.
func recipeDSS(t *testing.T, writes *int32) *httptest.Server {
	t.Helper()
	payloads := map[string]string{
		"clean":  "print('hello')\n",
		"joined": `{"joins":[]}`,
	}
	types := map[string]string{"clean": "python", "joined": "join"}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if _, ok := payloads[name]; !ok {
			http.Error(w, `{"message":"no such recipe"}`, http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPut {
			if writes != nil {
				atomic.AddInt32(writes, 1)
			}
			var in struct {
				Payload string `json:"payload"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			payloads[name] = in.Payload
			w.Write([]byte(`{}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"recipe":  map[string]any{"name": name, "type": types[name]},
			"payload": payloads[name],
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// readOnlyServer points at an automation instance, where nothing may be written.
func readOnlyServer(t *testing.T, dssURL string) *Server {
	t.Helper()
	t.Setenv("DKU_PROD_API_KEY", "test-key")
	cfg := &config.Config{
		DefaultInstance: "prod",
		Instances:       []config.Instance{{Name: "prod", URL: dssURL, Role: config.RoleAutomation}},
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func put(t *testing.T, s *Server, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(string(raw)))
	req.Header.Set("X-DKU-Token", s.Token())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCodeRecipeIsReadableAndEditable(t *testing.T) {
	s := newTestServer(t, recipeDSS(t, nil).URL)
	rec := request(t, s, "/api/recipe?project=SALES&name=clean")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp RecipeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Type != "python" || resp.Payload != "print('hello')\n" {
		t.Errorf("recipe = %+v", resp)
	}
	if !resp.Editable {
		t.Errorf("a python recipe on a design instance should be editable, reason: %s", resp.Reason)
	}
}

// A visual recipe's payload is a settings blob. Handing it to a text editor is
// a way to corrupt a recipe with a stray comma, so it opens read-only.
func TestVisualRecipeIsReadOnlyWithAReason(t *testing.T) {
	s := newTestServer(t, recipeDSS(t, nil).URL)
	rec := request(t, s, "/api/recipe?project=SALES&name=joined")
	var resp RecipeResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Editable {
		t.Fatal("a join recipe should not be editable as text")
	}
	if !strings.Contains(resp.Reason, "join") {
		t.Errorf("reason should name the recipe type, got %q", resp.Reason)
	}
}

func TestSavingARecipeWritesItBack(t *testing.T) {
	var writes int32
	s := newTestServer(t, recipeDSS(t, &writes).URL)

	rec := put(t, s, "/api/recipe", map[string]string{
		"project": "SALES", "name": "clean", "payload": "print('bonjour')\n",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp RecipeResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.SavedAt == "" {
		t.Error("a save should report when it happened")
	}
	if writes != 1 {
		t.Fatalf("DSS writes = %d, want 1", writes)
	}

	// And the new text is what a re-read returns.
	again := request(t, s, "/api/recipe?project=SALES&name=clean")
	json.Unmarshal(again.Body.Bytes(), &resp)
	if resp.Payload != "print('bonjour')\n" {
		t.Errorf("payload after save = %q", resp.Payload)
	}
}

// Auto-save fires on a pause, not on a change, so it will be asked to save text
// that is already in DSS. Writing anyway would fill the project's history with
// versions of a keystroke that was undone.
func TestSavingUnchangedTextWritesNothing(t *testing.T) {
	var writes int32
	s := newTestServer(t, recipeDSS(t, &writes).URL)
	rec := put(t, s, "/api/recipe", map[string]string{
		"project": "SALES", "name": "clean", "payload": "print('hello')\n",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if writes != 0 {
		t.Errorf("DSS writes = %d, want 0 for an unchanged payload", writes)
	}
}

// The role check is the codebase's one hard rule; the editor enforces it too,
// but a request can arrive without the editor.
func TestSavingToANonDesignInstanceIsRefused(t *testing.T) {
	var writes int32
	s := readOnlyServer(t, recipeDSS(t, &writes).URL)
	rec := put(t, s, "/api/recipe", map[string]string{
		"project": "SALES", "name": "clean", "payload": "print('nope')\n",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body %s", rec.Code, rec.Body.String())
	}
	if writes != 0 {
		t.Errorf("DSS writes = %d, want 0", writes)
	}
}

func TestSavingAVisualRecipeIsRefused(t *testing.T) {
	var writes int32
	s := newTestServer(t, recipeDSS(t, &writes).URL)
	rec := put(t, s, "/api/recipe", map[string]string{
		"project": "SALES", "name": "joined", "payload": "not json at all",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body %s", rec.Code, rec.Body.String())
	}
	if writes != 0 {
		t.Errorf("DSS writes = %d, want 0", writes)
	}
}

func TestRecipeEndpointRejectsOtherMethods(t *testing.T) {
	s := newTestServer(t, recipeDSS(t, nil).URL)
	req := httptest.NewRequest(http.MethodPost, "/api/recipe", strings.NewReader("{}"))
	req.Header.Set("X-DKU-Token", s.Token())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

// A relaunch asks for several objects at once, and it has to come back as one
// job: a retry that started three separate builds would not be the same build.
func TestBuildOfSeveralObjectsStartsOneJob(t *testing.T) {
	var started int
	var body map[string]any
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs/") && r.Method == http.MethodPost:
			started++
			json.NewDecoder(r.Body).Decode(&body)
			w.Write([]byte(`{"id":"Build_1"}`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(`{"nodes":{
			  "src":{"ref":"src","type":"COMPUTABLE_DATASET","successors":["clean"],"predecessors":[]},
			  "clean":{"ref":"clean","type":"RUNNABLE_RECIPE","recipeType":"sql_query","successors":["out"],"predecessors":["src"]},
			  "out":{"ref":"out","type":"COMPUTABLE_DATASET","successors":[],"predecessors":["clean"]}
			}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	// "out" twice over: once by name, once as what the recipe writes. One job,
	// and one target in it.
	rec := post(t, s, "/api/build", `{"project":"SALES","objects":["src","clean","out"],
	                                  "mode":"RECURSIVE_FORCED_BUILD"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if started != 1 {
		t.Fatalf("DSS was asked to start %d jobs, want 1", started)
	}
	outputs, _ := body["outputs"].([]any)
	if len(outputs) != 2 {
		t.Errorf("job carries %d outputs, want src and out once each: %v", len(outputs), outputs)
	}
	if body["type"] != "RECURSIVE_FORCED_BUILD" {
		t.Errorf("type = %v, want the mode that was asked for", body["type"])
	}
}

// A build's steps and the flow do not have to spell an object the same way, and
// on a real instance they do not: the job says SPIDER.clients where the flow
// says clients. Unreconciled, every step lands on no card — nothing lights up
// while the build runs, and the button that lays the build out on the flow never
// appears.
func TestAlignTargetsPutsStepsOnTheFlowsOwnNames(t *testing.T) {
	g := model.NewGraph("SPIDER", []model.Node{
		{ID: "clients", Name: "clients", Kind: model.KindDataset},
		{ID: "AUTRE.tarifs", Name: "tarifs", Kind: model.KindDataset, ForeignProject: "AUTRE"},
	}, nil)

	acts := []dss.Activity{
		{ID: "a1", Target: "SPIDER.clients"}, // prefixed by the job, bare in the flow
		{ID: "a2", Target: "AUTRE.tarifs"},   // already the flow's name
		{ID: "a3", Target: "ailleurs"},       // in no flow of ours
		{ID: "a4"},                           // says nothing at all
	}
	if placed := alignTargets(g, "SPIDER", acts); placed != 2 {
		t.Errorf("%d étapes posées, attendait 2", placed)
	}
	if acts[0].Target != "clients" {
		t.Errorf("cible préfixée = %q, attendait le nom du flow", acts[0].Target)
	}
	if acts[1].Target != "AUTRE.tarifs" {
		t.Errorf("cible étrangère = %q, ne devait pas bouger", acts[1].Target)
	}
	// Left as DSS spelled it: it may be an object this flow simply does not
	// hold, and renaming it to something absent would only hide that.
	if acts[2].Target != "ailleurs" || acts[3].Target != "" {
		t.Errorf("cibles inconnues = %q / %q", acts[2].Target, acts[3].Target)
	}
}

// An instance that keys its own objects `PROJECT.name` in the flow graph — and
// there are such instances. Two things have to hold: DSS is asked to build the
// bare name, since it is already being told which project; and the steps that
// come back land on the flow whatever spelling they arrive in, however long the
// build has been running.
func TestBuildAndJobOnAnInstanceThatPrefixesItsObjects(t *testing.T) {
	const flow = `{"nodes":{
	  "SALES.src":{"ref":"SALES.src","type":"COMPUTABLE_DATASET","successors":["SALES.r"]},
	  "SALES.r":{"ref":"SALES.r","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
	    "predecessors":["SALES.src"],"successors":["SALES.out"]},
	  "SALES.out":{"ref":"SALES.out","type":"COMPUTABLE_DATASET","predecessors":["SALES.r"]}
	}}`
	var asked string
	dss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(flow))
		case strings.HasSuffix(r.URL.Path, "/jobs/") && r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			asked = string(body)
			w.Write([]byte(`{"id":"job1"}`))
		case strings.Contains(r.URL.Path, "/jobs/job1"):
			// The steps come back prefixed, which is how such an instance
			// spells them.
			w.Write([]byte(`{"baseStatus":{"state":"RUNNING"},"globalState":{"activities":{
			  "a1":{"state":"RUNNING","def":{"targets":[{"projectKey":"SALES","id":"SALES.out"}]}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer dss.Close()

	s := newTestServer(t, dss.URL)
	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow: %d", rec.Code)
	}
	rec := post(t, s, "/api/build", `{"project":"SALES","object":"SALES.out","mode":"RECURSIVE_BUILD"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("build: %d %s", rec.Code, rec.Body.String())
	}
	// Bare, because DSS is already being told which project this is.
	if !strings.Contains(asked, `"id":"out"`) {
		t.Errorf("demande de build = %s", asked)
	}

	// The flow's names are still available to place the steps once the cache has
	// aged out — a build outlasts a minute, and its steps kept arriving while
	// nothing lit up any more.
	s.cacheMu.Lock()
	for _, hit := range s.cache {
		hit.fetched = time.Now().Add(-2 * CacheTTL)
	}
	s.cacheMu.Unlock()

	rec = request(t, s, "/api/job?project=SALES&job=job1")
	if rec.Code != http.StatusOK {
		t.Fatalf("job: %d", rec.Code)
	}
	var job JobResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if len(job.Activities) != 1 || job.Activities[0].Target != "SALES.out" {
		t.Errorf("étapes = %+v", job.Activities)
	}
}

func TestBuildBringsTheProducerSchemaUpToDateFirst(t *testing.T) {
	var order []string
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/recipes/clean/schema-update"):
			w.Write([]byte(`{"computables":[{"datasetName":"out","type":"DATASET",
			  "newSchema":{"columns":[{"name":"score","type":"double"}]}}]}`))
		case strings.HasSuffix(r.URL.Path, "/datasets/out"):
			w.Write([]byte(`{"schema":{"columns":[]}}`))
		case strings.HasSuffix(r.URL.Path, "/actions/updateOutputSchema"):
			order = append(order, "schema")
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/jobs/") && r.Method == http.MethodPost:
			order = append(order, "job")
			w.Write([]byte(`{"id":"Build_1"}`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(`{"nodes":{
			  "src":{"ref":"src","type":"COMPUTABLE_DATASET","successors":["clean"],"predecessors":[]},
			  "clean":{"ref":"clean","type":"RUNNABLE_RECIPE","recipeType":"sql_query","successors":["out"],"predecessors":["src"]},
			  "out":{"ref":"out","type":"COMPUTABLE_DATASET","successors":[],"predecessors":["clean"]}
			}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	rec := post(t, s, "/api/build", `{"project":"SALES","object":"out","mode":"NON_RECURSIVE_FORCED_BUILD"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if strings.Join(order, ",") != "schema,job" {
		t.Errorf("order = %v, want the schema updated before the job starts", order)
	}
	if !strings.Contains(rec.Body.String(), `"schemaUpdated":["out"]`) {
		t.Errorf("response does not say what was updated: %s", rec.Body.String())
	}
}

// A rename goes to DSS's own action and drops the cached graph, which names
// the recipe; an instance that is not a design node never sees the request.
func TestRecipeRenameReachesDSSOnlyFromADesignNode(t *testing.T) {
	var got map[string]any
	var calls int
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/actions/renameRecipe") {
			calls++
			json.NewDecoder(r.Body).Decode(&got)
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	s.cache["dev/SALES"] = nil
	rec := post(t, s, "/api/recipe/rename", `{"project":"SALES","name":"compute_a","newName":"prepare_a"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got["oldName"] != "compute_a" || got["newName"] != "prepare_a" {
		t.Errorf("DSS got %v", got)
	}
	if _, ok := s.cache["dev/SALES"]; ok {
		t.Error("the cached graph still names the old recipe")
	}

	cfg := &config.Config{
		DefaultInstance: "prod",
		Instances:       []config.Instance{{Name: "prod", URL: dssSrv.URL, Role: config.RoleAutomation}},
	}
	t.Setenv("DKU_PROD_API_KEY", "test-key")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	prod, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	calls = 0
	rec = post(t, prod, "/api/recipe/rename", `{"project":"SALES","name":"compute_a","newName":"prepare_a"}`)
	if rec.Code != http.StatusForbidden || calls != 0 {
		t.Errorf("automation node: status %d, %d calls to DSS", rec.Code, calls)
	}
}

// A settings save writes the description and tags into the definition DSS
// returned, with DSS's own code: never the editor's buffer, never a struct.
func TestRecipeSettingsSaveOnTheDefinitionAsRead(t *testing.T) {
	var put map[string]any
	stored := `{"recipe":{"type":"sql_query","name":"r","shortDesc":"","tags":[],"extra":{"k":1}},"payload":"SELECT 1"}`
	dssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			json.NewDecoder(r.Body).Decode(&put)
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(stored))
	}))
	t.Cleanup(dssSrv.Close)

	s := newTestServer(t, dssSrv.URL)
	rec := post(t, s, "/api/recipe/settings", `{"project":"P","name":"r","shortDesc":" Les tarifs ","tags":["prod"," ",""]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	recipe, _ := put["recipe"].(map[string]any)
	if recipe["shortDesc"] != "Les tarifs" || recipe["extra"] == nil || put["payload"] != "SELECT 1" {
		t.Errorf("DSS got %v", put)
	}
	if tags, _ := recipe["tags"].([]any); len(tags) != 1 || tags[0] != "prod" {
		t.Errorf("tags = %v", recipe["tags"])
	}

	// The same labels again: nothing is written.
	put = nil
	stored = `{"recipe":{"type":"sql_query","shortDesc":"Les tarifs","tags":["prod"]},"payload":""}`
	post(t, s, "/api/recipe/settings", `{"project":"P","name":"r","shortDesc":"Les tarifs","tags":["prod"]}`)
	if put != nil {
		t.Error("an unchanged save was written")
	}
}
