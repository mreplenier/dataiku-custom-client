package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/config"
)

// twoInstances wires a server whose "dev" and "prod" hold the given flows.
func twoInstances(t *testing.T, devFlow, prodFlow, devDatasets, prodDatasets string) *Server {
	t.Helper()
	serve := func(flow, datasets string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
				w.Write([]byte(`[]`))
			case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
				w.Write([]byte(flow))
			case strings.HasSuffix(r.URL.Path, "/datasets/"):
				w.Write([]byte(datasets))
			case strings.Contains(r.URL.Path, "/recipes/"):
				w.Write([]byte(`{"recipe":{"name":"r","type":"sql_query"},"payload":"SELECT 1\nFROM a"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	t.Setenv("DKU_DEV_API_KEY", "k")
	t.Setenv("DKU_PROD_API_KEY", "k")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: serve(devFlow, devDatasets).URL, Role: config.RoleDesign},
			{Name: "prod", URL: serve(prodFlow, prodDatasets).URL, Role: config.RoleAutomation},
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

const twoNodeFlow = `{"nodes":{
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["r"]},
 "r":{"ref":"r","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["a"],"successors":["b"]},
 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["r"],"successors":[]}}}`

// The same project minus its last step, which is the ordinary shape of "not
// deployed yet".
const oneNodeFlow = `{"nodes":{
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":[],"successors":[]},
 "z":{"ref":"z","type":"COMPUTABLE_DATASET","predecessors":[],"successors":[]}}}`

func TestDiffComparesTwoInstances(t *testing.T) {
	s := twoInstances(t, twoNodeFlow, oneNodeFlow,
		`[{"name":"a","type":"Snowflake","params":{"connection":"snow","table":"A"}}]`,
		`[{"name":"a","type":"Snowflake","params":{"connection":"snow_rec","table":"A"}}]`)

	rec := request(t, s, "/api/diff?project=P&instance=dev&against=prod")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp DiffResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("réponse illisible: %v", err)
	}
	if resp.Here != "dev" || resp.There != "prod" {
		t.Errorf("instances = %s → %s", resp.Here, resp.There)
	}
	got := map[string]string{}
	for _, o := range resp.Objects {
		got[o.Ref] = o.Status
	}
	// a is on both and re-pointed; r and b only exist on design; z was left
	// behind on prod.
	if got["a"] != "changed" || got["r"] != "only_here" || got["b"] != "only_here" || got["z"] != "only_there" {
		t.Errorf("verdicts = %v", got)
	}
	if resp.Counts.Changed != 1 || resp.Counts.OnlyHere != 2 || resp.Counts.OnlyThere != 1 {
		t.Errorf("compte = %+v", resp.Counts)
	}
}

func TestDiffRefusesToCompareAnInstanceToItself(t *testing.T) {
	s := twoInstances(t, twoNodeFlow, twoNodeFlow, `[]`, `[]`)
	if rec := request(t, s, "/api/diff?project=P&instance=dev&against=dev"); rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, attendait un refus", rec.Code)
	}
}

// A project that is not on the other instance is an answer, not a failure of the
// tool, and the answer names the instance.
func TestDiffSaysWhenTheProjectIsNotThere(t *testing.T) {
	t.Setenv("DKU_DEV_API_KEY", "k")
	t.Setenv("DKU_PROD_API_KEY", "k")
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/flow/graph/") {
			w.Write([]byte(twoNodeFlow))
			return
		}
		w.Write([]byte(`[]`))
	}))
	t.Cleanup(ok.Close)
	absent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"no such project"}`, http.StatusNotFound)
	}))
	t.Cleanup(absent.Close)

	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: ok.URL, Role: config.RoleDesign},
			{Name: "prod", URL: absent.URL, Role: config.RoleAutomation},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := request(t, s, "/api/diff?project=P&instance=dev&against=prod")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "prod") {
		t.Errorf("le message ne nomme pas l'instance: %s", rec.Body.String())
	}
}

// The code comparison is its own endpoint and is only ever asked for one recipe.
func TestRecipeDiffComparesOnePayload(t *testing.T) {
	s := twoInstances(t, twoNodeFlow, twoNodeFlow, `[]`, `[]`)

	rec := request(t, s, "/api/diff/recipe?project=P&instance=dev&against=prod&name=r")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Identical bool `json:"identical"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.Identical {
		t.Errorf("les deux côtés servent le même code: %s", rec.Body.String())
	}
}
