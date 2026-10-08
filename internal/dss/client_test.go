package dss

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dku/internal/config"
	"dku/internal/model"
)

// newTestClient points a client at a stub server, with retry backoff shortened
// so the retry tests do not spend seconds sleeping.
func newTestClient(t *testing.T, h http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	inst := config.Instance{Name: "test", URL: srv.URL, Role: config.RoleDesign, APIKey: "test-key"}
	c, err := New(inst)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, srv
}

func TestAuthUsesAPIKeyAsUsernameWithBlankPassword(t *testing.T) {
	var gotAuth string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`[]`))
	}))

	if _, err := c.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects: %v", err)
	}

	const prefix = "Basic "
	if !strings.HasPrefix(gotAuth, prefix) {
		t.Fatalf("want Basic auth, got %q", gotAuth)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotAuth, prefix))
	if err != nil {
		t.Fatalf("decoding credentials: %v", err)
	}
	if want := "test-key:"; string(decoded) != want {
		t.Errorf("credentials = %q, want %q", decoded, want)
	}
}

func TestRequestsTargetPublicAPIBase(t *testing.T) {
	var gotPath string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`[]`))
	}))
	if _, err := c.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if want := "/public/api/projects/"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
}

// The flow graph endpoint needs its trailing slash; DSS answers 404 without it,
// which is an easy regression to introduce while tidying path building.
func TestFlowGraphPathKeepsTrailingSlash(t *testing.T) {
	var gotPath string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"nodes":{}}`))
	}))
	if _, err := c.FlowGraph(context.Background(), "MYPROJ"); err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}
	if want := "/public/api/projects/MYPROJ/flow/graph/"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
}

func TestAPIErrorCarriesStatusAndMessage(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"not authorized to read project"}`))
	}))

	_, err := c.FlowGraph(context.Background(), "SECRET")
	if err == nil {
		t.Fatal("want an error for a 403")
	}
	if !IsForbidden(err) {
		t.Errorf("IsForbidden should be true for a 403, got %v", err)
	}
	if IsNotFound(err) {
		t.Error("IsNotFound should be false for a 403")
	}
	if !strings.Contains(err.Error(), "not authorized to read project") {
		t.Errorf("error should quote the DSS message, got %q", err.Error())
	}
}

func TestNotFoundIsDistinguishable(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"no such project"}`))
	}))
	_, err := c.FlowGraph(context.Background(), "GONE")
	if !IsNotFound(err) {
		t.Errorf("want a not-found error, got %v", err)
	}
}

// A proxy in front of DSS answers with HTML, not JSON. Reporting its first line
// beats reporting an empty message.
func TestNonJSONErrorBodyIsSummarised(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("<html>\n<head><title>502 Bad Gateway</title></head>\n</html>"))
	}))
	c.MaxRetries = 0
	_, err := c.ListProjects(context.Background())
	if err == nil {
		t.Fatal("want an error for a 502")
	}
	if !strings.Contains(err.Error(), "<html>") {
		t.Errorf("want the body's first line in the message, got %q", err.Error())
	}
	if strings.Contains(err.Error(), "Bad Gateway</title>") {
		t.Errorf("message should stop at the first line, got %q", err.Error())
	}
}

func TestRetriesServerErrorsThenSucceeds(t *testing.T) {
	var calls int32
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`[{"projectKey":"OK"}]`))
	}))

	projects, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects should have succeeded after retries: %v", err)
	}
	if len(projects) != 1 || projects[0].Key != "OK" {
		t.Errorf("unexpected result: %+v", projects)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Errorf("want 3 attempts, got %d", got)
	}
}

// POST is used for actions such as commit and duplicate, where retrying an
// ambiguous failure could apply the action twice.
func TestPostIsNotRetried(t *testing.T) {
	var calls int32
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))

	_, err := c.Duplicate(context.Background(), "SRC", DuplicateOptions{TargetProjectKey: "DST"})
	if err == nil {
		t.Fatal("want an error")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("POST should be attempted once, got %d attempts", got)
	}
}

func TestClientErrorsAreNotRetried(t *testing.T) {
	var calls int32
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	if _, err := c.ListProjects(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("a 403 should not be retried, got %d attempts", got)
	}
}

// Mirroring a project means one request per recipe, so the ceiling has to hold
// even when many calls are issued at once.
func TestConcurrencyCeilingIsRespected(t *testing.T) {
	var mu sync.Mutex
	var inFlight, peak int

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		if inFlight > peak {
			peak = inFlight
		}
		mu.Unlock()

		time.Sleep(20 * time.Millisecond)

		mu.Lock()
		inFlight--
		mu.Unlock()
		w.Write([]byte(`{"nodes":{}}`))
	}))
	WithConcurrency(3)(c)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c.FlowGraph(context.Background(), fmt.Sprintf("P%d", i))
		}(i)
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if peak > 3 {
		t.Errorf("peak in-flight requests = %d, want at most 3", peak)
	}
	if peak < 2 {
		t.Errorf("peak in-flight requests = %d, requests do not appear to run concurrently", peak)
	}
}

// A prefetch reads a thousand datasets; a click made meanwhile has to be
// answered in one round trip, not after all of them.
func TestBackgroundReadsLeaveRoomForAForegroundOne(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var inFlight, peak int
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/BG") {
			mu.Lock()
			inFlight++
			peak = max(peak, inFlight)
			mu.Unlock()
			<-release
			mu.Lock()
			inFlight--
			mu.Unlock()
		}
		w.Write([]byte(`{"nodes":{}}`))
	}))

	bg := Background(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c.FlowGraph(bg, fmt.Sprintf("BG%d", i))
		}(i)
	}
	defer func() { close(release); wg.Wait() }()

	// Wait for the background lane to be full.
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := inFlight
		mu.Unlock()
		if n == backgroundShare(DefaultConcurrency) || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.FlowGraph(ctx, "FG"); err != nil {
		t.Fatalf("a foreground read behind fifty background ones: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if peak > backgroundShare(DefaultConcurrency) {
		t.Errorf("background reads in flight = %d, want at most %d", peak, backgroundShare(DefaultConcurrency))
	}
}

func TestContextCancellationStopsRetrying(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := c.ListProjects(ctx); err == nil {
		t.Fatal("want an error")
	}
	// Three retries with the real backoff would take well over a second.
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Errorf("cancellation should cut retries short, took %v", elapsed)
	}
}

func TestMissingAPIKeyIsReportedClearly(t *testing.T) {
	t.Setenv("DKU_NOKEY_API_KEY", "")
	_, err := New(config.Instance{Name: "nokey", URL: "https://example.com", Role: config.RoleDesign})
	if err == nil {
		t.Fatal("want an error when no key is available")
	}
	if !strings.Contains(err.Error(), "DKU_NOKEY_API_KEY") {
		t.Errorf("error should name the environment variable to set, got %q", err.Error())
	}
}

func TestAPIKeyFallsBackToEnvironment(t *testing.T) {
	t.Setenv("DKU_DEV_API_KEY", "from-env")
	inst := config.Instance{Name: "dev", URL: "https://example.com", Role: config.RoleDesign}
	key, source, err := inst.ResolvedAPIKey()
	if err != nil {
		t.Fatalf("ResolvedAPIKey: %v", err)
	}
	if key != "from-env" {
		t.Errorf("key = %q, want %q", key, "from-env")
	}
	if !strings.Contains(source, "DKU_DEV_API_KEY") {
		t.Errorf("source should name the env var, got %q", source)
	}
}

func TestProjectsAreSortedByKey(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"projectKey":"ZETA"},{"projectKey":"ALPHA"},{"projectKey":"MID"}]`))
	}))
	got, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	want := []string{"ALPHA", "MID", "ZETA"}
	for i, w := range want {
		if got[i].Key != w {
			t.Errorf("position %d: got %q, want %q", i, got[i].Key, w)
		}
	}
}

func TestAProjectCarriesItsLastModification(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"projectKey":"A","ownerLogin":"u02210","ownerDisplayName":"ZIED Hermi","versionTag":{"versionNumber":4,"lastModifiedOn":1700000000000}},
		                 {"projectKey":"B"}]`))
	}))
	got, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if got[0].ModifiedOn != 1700000000000 {
		t.Errorf("A.ModifiedOn = %d", got[0].ModifiedOn)
	}
	if got[0].OwnerName != "ZIED Hermi" {
		t.Errorf("A.OwnerName = %q", got[0].OwnerName)
	}
	if got[1].ModifiedOn != 0 {
		t.Errorf("B has no versionTag and must stay undated, got %d", got[1].ModifiedOn)
	}
}

// ---- flow graph adapter ----

// realisticFlowPayload is the documented shape: nodes keyed by ref, with edges
// implicit in predecessors and successors.
const realisticFlowPayload = `{
  "nodes": {
    "orders": {
      "ref": "orders", "type": "COMPUTABLE_DATASET",
      "predecessors": [], "successors": ["compute_orders_clean"]
    },
    "compute_orders_clean": {
      "ref": "compute_orders_clean", "type": "RUNNABLE_RECIPE", "recipeType": "python",
      "predecessors": ["orders"], "successors": ["orders_clean"]
    },
    "orders_clean": {
      "ref": "orders_clean", "type": "COMPUTABLE_DATASET",
      "predecessors": ["compute_orders_clean"], "successors": []
    },
    "REFDATA.countries": {
      "ref": "REFDATA.countries", "type": "COMPUTABLE_DATASET",
      "predecessors": [], "successors": ["compute_orders_clean"]
    }
  }
}`

func TestFlowGraphParsesNodesAndDerivesEdges(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(realisticFlowPayload))
	}))

	g, err := c.FlowGraph(context.Background(), "SALES")
	if err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}
	if len(g.Nodes) != 4 {
		t.Fatalf("want 4 nodes, got %d", len(g.Nodes))
	}

	recipe, ok := g.Node("compute_orders_clean")
	if !ok {
		t.Fatal("recipe node missing")
	}
	if recipe.Kind != model.KindRecipe {
		t.Errorf("recipe kind = %v, want %v", recipe.Kind, model.KindRecipe)
	}
	if recipe.SubType != "python" {
		t.Errorf("recipe subtype = %q, want %q", recipe.SubType, "python")
	}

	// REFDATA.countries lives in another project and must be marked as such,
	// with its display name stripped of the project prefix.
	foreign, ok := g.Node("REFDATA.countries")
	if !ok {
		t.Fatal("foreign node missing")
	}
	if !foreign.Foreign() {
		t.Error("REFDATA.countries should be marked foreign")
	}
	if foreign.ForeignProject != "REFDATA" {
		t.Errorf("foreign project = %q, want %q", foreign.ForeignProject, "REFDATA")
	}
	if foreign.Name != "countries" {
		t.Errorf("display name = %q, want %q", foreign.Name, "countries")
	}

	// Three distinct edges, with no duplicate from reading both directions.
	if len(g.Edges) != 3 {
		t.Errorf("want 3 edges, got %d: %+v", len(g.Edges), g.Edges)
	}
	seen := map[string]bool{}
	for _, e := range g.Edges {
		k := e.From + "->" + e.To
		if seen[k] {
			t.Errorf("duplicate edge %s", k)
		}
		seen[k] = true
	}
	for _, want := range []string{
		"orders->compute_orders_clean",
		"REFDATA.countries->compute_orders_clean",
		"compute_orders_clean->orders_clean",
	} {
		if !seen[want] {
			t.Errorf("missing edge %s", want)
		}
	}
}

// If DSS ever disagrees with itself between the two directions, the union keeps
// the edge: a missing edge in a flow view misleads, a duplicate would not.
func TestEdgesAreUnionOfBothDirections(t *testing.T) {
	payload := `{"nodes":{
      "a": {"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":[]},
      "b": {"ref":"b","type":"RUNNABLE_RECIPE","predecessors":["a"],"successors":[]}
    }}`
	var resp flowGraphResponse
	if err := json.Unmarshal([]byte(payload), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	g := buildGraph("P", resp)
	if len(g.Edges) != 1 {
		t.Fatalf("want the edge recovered from predecessors alone, got %d", len(g.Edges))
	}
	if g.Edges[0].From != "a" || g.Edges[0].To != "b" {
		t.Errorf("edge = %+v, want a->b", g.Edges[0])
	}
}

// Map iteration order is random, so node order must be sorted or the layout
// would shift between refreshes.
func TestNodeOrderIsDeterministic(t *testing.T) {
	var resp flowGraphResponse
	if err := json.Unmarshal([]byte(realisticFlowPayload), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	first := buildGraph("SALES", resp)
	for i := 0; i < 20; i++ {
		again := buildGraph("SALES", resp)
		for j := range first.Nodes {
			if first.Nodes[j].ID != again.Nodes[j].ID {
				t.Fatalf("run %d: node order changed at %d: %q vs %q",
					i, j, first.Nodes[j].ID, again.Nodes[j].ID)
			}
		}
	}
}

func TestNodeKindMapping(t *testing.T) {
	cases := map[string]model.NodeKind{
		"COMPUTABLE_DATASET":            model.KindDataset,
		"COMPUTABLE_FOLDER":             model.KindManagedFolder,
		"COMPUTABLE_SAVED_MODEL":        model.KindSavedModel,
		"COMPUTABLE_STREAMING_ENDPOINT": model.KindStreamingEndpoint,
		"RUNNABLE_RECIPE":               model.KindRecipe,
		"RUNNABLE_IMPLICIT_RECIPE":      model.KindRecipe,
		"RUNNABLE_LABELING_TASK":        model.KindRecipe,
		// Unknown types are classified by prefix so that a node type added in
		// a later DSS version renders generically instead of disappearing.
		"COMPUTABLE_SOMETHING_NEW": model.KindDataset,
		"RUNNABLE_SOMETHING_NEW":   model.KindRecipe,
		"WHAT_IS_THIS":             model.KindUnknown,
	}
	for in, want := range cases {
		if got := nodeKindFromType(in); got != want {
			t.Errorf("nodeKindFromType(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSplitRef(t *testing.T) {
	cases := []struct {
		ref         string
		wantProject string
		wantName    string
	}{
		{"orders", "", "orders"},
		{"REFDATA.countries", "REFDATA", "countries"},
		{"MY_PROJ_2.some_dataset", "MY_PROJ_2", "some_dataset"},
		// A lowercase prefix is not a project key, so the dot belongs to the
		// name — file-like dataset names such as "sales.2024" must survive.
		{"sales.2024", "", "sales.2024"},
		{".leading", "", ".leading"},
	}
	for _, c := range cases {
		gotProject, gotName := splitRef(c.ref)
		if gotProject != c.wantProject || gotName != c.wantName {
			t.Errorf("splitRef(%q) = (%q, %q), want (%q, %q)",
				c.ref, gotProject, gotName, c.wantProject, c.wantName)
		}
	}
}

func TestEmptyFlowIsNotAnError(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"nodes":{}}`))
	}))
	g, err := c.FlowGraph(context.Background(), "EMPTY")
	if err != nil {
		t.Fatalf("an empty flow is legitimate, got error: %v", err)
	}
	if len(g.Nodes) != 0 {
		t.Errorf("want no nodes, got %d", len(g.Nodes))
	}
}

// Edges pointing outside the returned node set must not produce phantom nodes.
func TestEdgesToUnknownNodesAreDropped(t *testing.T) {
	payload := `{"nodes":{
      "a": {"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["ghost"]}
    }}`
	var resp flowGraphResponse
	json.Unmarshal([]byte(payload), &resp)
	g := buildGraph("P", resp)
	if len(g.Nodes) != 1 {
		t.Errorf("want 1 node, got %d", len(g.Nodes))
	}
	if len(g.Edges) != 0 {
		t.Errorf("edge to an unknown node should be dropped, got %+v", g.Edges)
	}
}

func TestZonesAreParsedAndMappedToGraphRefs(t *testing.T) {
	zones, byRef := buildZones("SALES", []zoneResponse{
		{ID: "z1", Name: "Ingestion", Color: "#4c8dff", Items: []zoneItem{
			{ObjectID: "raw_sales", ObjectType: "DATASET"},
			{ObjectID: "clean", ObjectType: "RECIPE"},
		}},
		{ID: "z2", Name: "Exposition", Items: []zoneItem{
			// A cross-project object is referenced the way the graph spells it.
			{ObjectID: "refdata", ProjectKey: "REF", ObjectType: "DATASET"},
			// The project's own key is not a prefix: DSS sometimes sends it.
			{ObjectID: "mart", ProjectKey: "SALES", ObjectType: "DATASET"},
		}},
	})

	if len(zones) != 2 {
		t.Fatalf("want 2 zones, got %d", len(zones))
	}
	if zones[0].Name != "Ingestion" || zones[0].Color != "#4c8dff" {
		t.Errorf("zone 0 = %+v", zones[0])
	}
	want := map[string]string{
		"raw_sales":   "z1",
		"clean":       "z1",
		"REF.refdata": "z2",
		"mart":        "z2",
	}
	for ref, zone := range want {
		if got := byRef[ref]; got != zone {
			t.Errorf("%s is in zone %q, want %q", ref, got, zone)
		}
	}
}

// The endpoint is undocumented and its field names have moved, so an item that
// names itself differently must still land in its zone.
func TestZoneItemAlternateSpellingsAreAccepted(t *testing.T) {
	_, byRef := buildZones("SALES", []zoneResponse{
		{ID: "z", Name: "Z", Items: []zoneItem{
			{Ref: "by_ref"},
			{ID: "by_id"},
			{Name: "by_name"},
		}},
	})
	for _, ref := range []string{"by_ref", "by_id", "by_name"} {
		if byRef[ref] != "z" {
			t.Errorf("%s was not mapped to its zone", ref)
		}
	}
}

// A zone with no usable identity would produce a band with nothing to label it.
func TestNamelessZoneIsSkippedAndNamedOneFallsBackToItsID(t *testing.T) {
	zones, _ := buildZones("SALES", []zoneResponse{
		{Items: []zoneItem{{ObjectID: "orphan"}}},
		{ID: "only-id", Items: []zoneItem{{ObjectID: "x"}}},
	})
	if len(zones) != 1 {
		t.Fatalf("want the identifiable zone only, got %+v", zones)
	}
	if zones[0].Name != "only-id" {
		t.Errorf("zone name = %q, want the id used as a fallback", zones[0].Name)
	}
}
