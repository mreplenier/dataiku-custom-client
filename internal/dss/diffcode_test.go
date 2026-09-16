package dss

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/config"
)

// namedClient is newTestClient with a name that matters: this comparison puts
// the instance's name in what it says about a side it could not read.
func namedClient(t *testing.T, name string, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(config.Instance{Name: name, URL: srv.URL, Role: config.RoleDesign, APIKey: "k"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// codeFlow: three recipes on the design side, two of them on the other.
const codeFlow = `{"nodes":{
 "src":{"ref":"src","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["r1","r2","r3"]},
 "r1":{"ref":"r1","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["a"]},
 "r2":{"ref":"r2","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["b"]},
 "r3":{"ref":"r3","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["c"]},
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":["r1"],"successors":[]},
 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["r2"],"successors":[]},
 "c":{"ref":"c","type":"COMPUTABLE_DATASET","predecessors":["r3"],"successors":[]}
}}`

const codeFlowThere = `{"nodes":{
 "src":{"ref":"src","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["r1","r2"]},
 "r1":{"ref":"r1","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["a"]},
 "r2":{"ref":"r2","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["b"]},
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":["r1"],"successors":[]},
 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["r2"],"successors":[]}
}}`

func codeSide(flow string, payloads map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(flow))
		case strings.Contains(r.URL.Path, "/recipes/"):
			name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			body, ok := payloads[name]
			if !ok {
				http.Error(w, `{"message":"pas de recipe"}`, http.StatusNotFound)
				return
			}
			w.Write([]byte(`{"recipe":{"name":"` + name + `","type":"sql_query"},"payload":` + quoteJSON(body) + `}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func quoteJSON(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `"`, `\"`), "\n", `\n`) + `"`
}

// The question the snapshot deliberately does not ask: same name, same schema,
// different SQL.
func TestCompareCodeFindsTheRecipeWhoseSQLMoved(t *testing.T) {
	here := namedClient(t, "dev", codeSide(codeFlow, map[string]string{
		"r1": "SELECT 1\nFROM t",
		"r2": "SELECT a, b\nFROM t\nWHERE a > 0",
		"r3": "SELECT 3",
	}))
	there := namedClient(t, "prod", codeSide(codeFlowThere, map[string]string{
		"r1": "SELECT 1\nFROM t",
		"r2": "SELECT a\nFROM t",
	}))

	diff, err := CompareCode(context.Background(), here, there, "P")
	if err != nil {
		t.Fatalf("CompareCode: %v", err)
	}
	// r3 is only on this side: it is not something two instances disagree about,
	// and the flow comparison already says it is missing there.
	if diff.Read != 2 || diff.Identical != 1 {
		t.Errorf("%d lues, %d identiques, attendait 2 et 1", diff.Read, diff.Identical)
	}
	if len(diff.Recipes) != 1 || diff.Recipes[0].Name != "r2" {
		t.Fatalf("recipes = %+v", diff.Recipes)
	}
	got := diff.Recipes[0]
	if got.Added == 0 || got.Removed == 0 {
		t.Errorf("r2 = %+v, attendait des lignes de chaque côté", got)
	}
	if !got.Code {
		t.Errorf("une recipe sql_query devrait être marquée comme du code : %+v", got)
	}
}

// A side that cannot be read costs that recipe and says which instance refused,
// rather than being counted as identical.
func TestCompareCodeNamesTheSideItCouldNotRead(t *testing.T) {
	here := namedClient(t, "dev", codeSide(codeFlow, map[string]string{
		"r1": "SELECT 1",
		"r2": "SELECT 2",
		"r3": "SELECT 3",
	}))
	there := namedClient(t, "prod", codeSide(codeFlowThere, map[string]string{
		"r1": "SELECT 1",
	}))

	diff, err := CompareCode(context.Background(), here, there, "P")
	if err != nil {
		t.Fatalf("CompareCode: %v", err)
	}
	if diff.Read != 1 || diff.Identical != 1 {
		t.Errorf("%d lues, %d identiques", diff.Read, diff.Identical)
	}
	if len(diff.Recipes) != 1 || diff.Recipes[0].Reason == "" {
		t.Fatalf("recipes = %+v", diff.Recipes)
	}
	if !strings.Contains(diff.Recipes[0].Reason, "prod") {
		t.Errorf("raison = %q, elle doit nommer l'instance qui n'a pas répondu", diff.Recipes[0].Reason)
	}
}
