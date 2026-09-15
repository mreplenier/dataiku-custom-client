package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"dku/internal/model"
)

// A flow of three steps, where the column is renamed once and aggregated once:
//
//	clients.client_id → compute_a → a.cid → compute_b → b.nb_clients
const traceFlow = `{"nodes":{
 "clients":{"ref":"clients","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["compute_a"]},
 "compute_a":{"ref":"compute_a","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["clients"],"successors":["a"]},
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":["compute_a"],"successors":["compute_b"]},
 "compute_b":{"ref":"compute_b","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["a"],"successors":["b"]},
 "b":{"ref":"b","type":"COMPUTABLE_DATASET","predecessors":["compute_b"],"successors":[]}
}}`

const traceDatasets = `[
 {"name":"clients","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"CLIENTS"}},
 {"name":"a","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"A"}},
 {"name":"b","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"B"}}
]`

func traceClient(t *testing.T, payloads map[string]string) (*Client, *model.Graph) {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(traceDatasets))
		case strings.Contains(r.URL.Path, "/recipes/"):
			name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			body, ok := payloads[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			out, _ := json.Marshal(map[string]any{
				"recipe":  map[string]any{"name": name, "type": "sql_query"},
				"payload": body,
			})
			w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	g, err := c.FlowGraph(context.Background(), "P")
	if err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}
	return c, g
}

func steps(tr *ColumnTrail) string {
	var b strings.Builder
	for _, s := range tr.Steps {
		b.WriteString(s.FromDataset + "." + s.FromColumn + " → " + s.ToDataset + "." + s.ToColumn)
		if s.Derived {
			b.WriteString(" (calculé)")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// The case the whole feature exists for: a rename that the old name-following
// lineage stopped at.
func TestTraceFollowsARenameAcrossTwoRecipes(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})

	tr, err := c.TraceColumn(context.Background(), "P", g, "b", "nb_clients")
	if err != nil {
		t.Fatalf("TraceColumn: %v", err)
	}
	want := "a.cid → b.nb_clients (calculé)\nclients.client_id → a.cid\n"
	if got := steps(tr); got != want {
		t.Errorf("trace =\n%s\nattendait\n%s", got, want)
	}
	// Everything it passed through is lit, recipes included.
	lit := strings.Join(tr.Objects, ",")
	for _, ref := range []string{"clients", "compute_a", "a", "compute_b", "b"} {
		if !strings.Contains(lit, ref) {
			t.Errorf("%s n'est pas allumé: %s", ref, lit)
		}
	}
	if len(tr.Lost) != 0 {
		t.Errorf("perdu en route: %+v", tr.Lost)
	}
}

// Downstream is the same question the other way, and the rename has to hold.
func TestTraceFollowsAColumnDownstream(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "clients", "client_id")
	want := "clients.client_id → a.cid\na.cid → b.nb_clients (calculé)\n"
	if got := steps(tr); got != want {
		t.Errorf("trace =\n%s\nattendait\n%s", got, want)
	}
}

// The join between the two vocabularies: the query names a table, the flow
// names a dataset, and the dataset's own address is what links them.
func TestTraceMatchesTablesToDatasets(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT k."client_id" AS cid FROM "ANALYTICS"."DKU"."CLIENTS" AS k`,
		"compute_b": `SELECT cid AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "cid")
	if got := steps(tr); !strings.Contains(got, "clients.client_id → a.cid") {
		t.Errorf("l'alias d'une table qualifiée n'a pas été rattaché au dataset:\n%s", got)
	}
}

// And the rule the parser follows too: where the link cannot be made, the trail
// stops and says where, rather than picking one.
func TestTraceSaysWhereItLosesTheColumn(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		// Two inputs would be needed for this to be ambiguous; here the recipe
		// simply does not produce the column asked about.
		"compute_a": `SELECT autre_chose AS x FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT cid AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "cid")
	if len(tr.Lost) == 0 {
		t.Fatal("la trace s'arrête sans dire où")
	}
	if !strings.Contains(tr.Lost[0].Reason, "ne produit pas de colonne de ce nom") {
		t.Errorf("raison = %q", tr.Lost[0].Reason)
	}
}

// A recipe that is not SQL is a wall, and it says so rather than looking like
// the end of the trail.
func TestTraceSaysWhenARecipeIsNotAQuery(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(traceDatasets))
		default:
			w.Write([]byte(`{"recipe":{"name":"compute_a","type":"python"},"payload":"import dataiku"}`))
		}
	}))
	g, _ := c.FlowGraph(context.Background(), "P")

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "cid")
	if len(tr.Lost) == 0 {
		t.Fatal("une recipe python n'a pas arrêté la trace visiblement")
	}
	if !strings.Contains(tr.Lost[0].Reason, "python") {
		t.Errorf("raison = %q", tr.Lost[0].Reason)
	}
}

// A star passes names through, and the trail keeps going.
func TestTraceFollowsThroughASelectStar(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT * FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT client_id AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "nb_clients")
	if got := steps(tr); !strings.Contains(got, "clients.client_id → a.client_id") {
		t.Errorf("l'étoile n'a pas laissé passer le nom:\n%s", got)
	}
}
