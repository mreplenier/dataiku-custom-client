package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"dku/internal/model"
	"sync"
	"sync/atomic"
	"time"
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
	return traceClientWith(t, traceDatasets, payloads)
}

// traceClientWith is traceClient over another dataset listing, for the tests
// that need declared schemas.
func traceClientWith(t *testing.T, datasets string, payloads map[string]string) (*Client, *model.Graph) {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(datasets))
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

// ---- a `*` over a join ----

// Two inputs joined into one output, which is where a star stops being obvious:
// the column passed through, and which side it came from is not in the query.
const traceJoinFlow = `{"nodes":{
 "clients":{"ref":"clients","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["jointure"]},
 "contrats":{"ref":"contrats","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["jointure"]},
 "jointure":{"ref":"jointure","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["clients","contrats"],"successors":["a"]},
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":["jointure"],"successors":[]}
}}`

// joinDatasets, with declared schemas: `email` is only on clients, `montant`
// only on contrats, `client_id` on both.
func joinDatasets(withSchema bool) string {
	schema := func(cols ...string) string {
		if !withSchema {
			return ""
		}
		var b strings.Builder
		b.WriteString(`,"schema":{"columns":[`)
		for i, c := range cols {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`{"name":"` + c + `","type":"string"}`)
		}
		b.WriteString(`]}`)
		return b.String()
	}
	return `[
 {"name":"clients","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"CLIENTS"}` +
		schema("client_id", "email") + `},
 {"name":"contrats","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"CONTRATS"}` +
		schema("client_id", "montant") + `},
 {"name":"a","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"A"}` +
		schema("client_id", "email", "montant") + `}
]`
}

func joinClient(t *testing.T, sql string, withSchema bool) (*Client, *model.Graph) {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceJoinFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(joinDatasets(withSchema)))
		case strings.Contains(r.URL.Path, "/recipes/"):
			out, _ := json.Marshal(map[string]any{
				"recipe":  map[string]any{"name": "jointure", "type": "sql_query"},
				"payload": sql,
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

// The rule: a query that does not name its columns has not lost them. A star
// over a join is not a dead end, and the schemas say which side carried it.
func TestTraceGoesThroughAStarOverAJoin(t *testing.T) {
	c, g := joinClient(t, `SELECT * FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "email")
	if len(tr.Lost) != 0 {
		t.Fatalf("une étoile a été comptée comme impasse : %+v", tr.Lost)
	}
	if got := steps(tr); !strings.Contains(got, "clients.email → a.email") {
		t.Errorf("l'étoile n'a pas ramené la colonne à son dataset:\n%s", got)
	}
	if strings.Contains(steps(tr), "contrats") {
		t.Errorf("contrats ne déclare pas email et se retrouve sur le chemin:\n%s", steps(tr))
	}
}

// A qualified star carries its own side and not what is joined to it.
func TestTraceFollowsAQualifiedStarToItsOwnSide(t *testing.T) {
	c, g := joinClient(t, `SELECT k.* FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "client_id")
	got := steps(tr)
	if len(tr.Lost) != 0 {
		t.Fatalf("impasse sur une étoile qualifiée : %+v", tr.Lost)
	}
	if !strings.Contains(got, "contrats.client_id → a.client_id") || strings.Contains(got, "clients.") {
		t.Errorf("k.* a ramené autre chose que le côté k:\n%s", got)
	}
}

// Nothing to narrow it with: the trail stops and says why. Showing both sides
// put the column in a table that does not have it, which is what a reader then
// believed.
func TestTraceSaysWhenAStarCannotBeNarrowed(t *testing.T) {
	c, g := joinClient(t, `SELECT * FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, false)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "email")
	if len(tr.Steps) != 0 {
		t.Errorf("une étoile non tranchée a été suivie:\n%s", steps(tr))
	}
	if len(tr.Lost) != 1 || !strings.Contains(tr.Lost[0].Reason, "aucun schéma déclaré") {
		t.Errorf("attendait une impasse qui dit pourquoi : %+v", tr.Lost)
	}
}

// What a star carries downstream lands only where the output declares it: a
// `SELECT *` over a join does not put every column of both sides in a table
// whose schema keeps a few of them.
func TestAStarLandsOnlyWhatTheOutputDeclares(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{
		"compute_a": `SELECT * FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})
	tr, _ := c.TraceColumn(context.Background(), "P", g, "clients", "ville")
	if got := steps(tr); strings.Contains(got, "a.ville") {
		t.Errorf("ville n'est pas dans le schéma de a et y a été posée:\n%s", got)
	}
	if len(tr.Lost) != 0 {
		t.Errorf("une colonne qu'une étoile n'a pas posée n'est pas une impasse : %+v", tr.Lost)
	}
	tr, _ = c.TraceColumn(context.Background(), "P", g, "clients", "nom")
	if got := steps(tr); !strings.Contains(got, "clients.nom → a.nom") {
		t.Errorf("nom est déclaré par a et n'y arrive pas:\n%s", got)
	}
}

// A column the query names and the output's schema does not have is a
// disagreement between the two, and is said rather than drawn.
func TestANamedColumnMissingFromTheSchemaIsAnImpasse(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{
		"compute_a": `SELECT client_id AS cid, ville AS commune FROM "DKU"."CLIENTS"`,
	})
	tr, _ := c.TraceColumn(context.Background(), "P", g, "clients", "ville")
	if got := steps(tr); strings.Contains(got, "a.commune") {
		t.Errorf("commune n'est pas déclarée par a et y a été posée:\n%s", got)
	}
	if len(tr.Lost) != 1 || !strings.Contains(tr.Lost[0].Reason, "schéma déclaré de a") {
		t.Errorf("attendait une impasse qui nomme le schéma : %+v", tr.Lost)
	}
}

// Downstream, a qualified star carries only what it covers.
func TestTraceDownThroughAQualifiedStar(t *testing.T) {
	c, g := joinClient(t, `SELECT c.* FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "contrats", "montant")
	if got := steps(tr); strings.Contains(got, "→ a.montant") {
		t.Errorf("c.* ne porte pas les colonnes de contrats:\n%s", got)
	}
}

// A chain of recipes, each writing what the next one reads: the shape a trail
// actually walks.
const traceChainFlow = `{"nodes":{
 "src":{"ref":"src","type":"COMPUTABLE_DATASET","successors":["r1"]},
 "r1":{"ref":"r1","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["src"],"successors":["mid"]},
 "mid":{"ref":"mid","type":"COMPUTABLE_DATASET","predecessors":["r1"],"successors":["r2","r3"]},
 "r2":{"ref":"r2","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["mid"],"successors":["out"]},
 "out":{"ref":"out","type":"COMPUTABLE_DATASET","predecessors":["r2"]},
 "r3":{"ref":"r3","type":"RUNNABLE_RECIPE","recipeType":"sql_query","predecessors":["mid"],"successors":["aussi"]},
 "aussi":{"ref":"aussi","type":"COMPUTABLE_DATASET","predecessors":["r3"]}
}}`

// The recipes of a trail are read in one wave rather than one after the other.
//
// It is the difference between a trail that answers and one you wait for: every
// read used to wait for the one before it, and on an instance across a VPN that
// is the whole cost of the feature.
func TestTraceReadsTheRecipesTogether(t *testing.T) {
	var mu sync.Mutex
	inFlight, peak := 0, 0
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceChainFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(`[]`))
		case strings.Contains(r.URL.Path, "/recipes/"):
			mu.Lock()
			inFlight++
			if inFlight > peak {
				peak = inFlight
			}
			mu.Unlock()
			// Long enough that a sequential walk could not overlap two of them
			// by accident, short enough not to slow the suite down.
			time.Sleep(40 * time.Millisecond)
			mu.Lock()
			inFlight--
			mu.Unlock()
			w.Write([]byte(`{"recipe":{"name":"r","type":"sql_query"},"payload":"SELECT client_id FROM T"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	g, err := c.FlowGraph(context.Background(), "P")
	if err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}

	if _, err := c.TraceColumn(context.Background(), "P", g, "mid", "client_id"); err != nil {
		t.Fatalf("TraceColumn: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if peak < 2 {
		t.Errorf("%d lecture(s) de recipe à la fois : les recipes du voisinage doivent partir ensemble", peak)
	}
}

// ---- a bare column in a join ----

// `email` is declared by clients alone, so a bare `email` over a join of the two
// cannot be anything else: that is a reading of the schemas, and the hop says so.
func TestTraceSettlesABareColumnBySchema(t *testing.T) {
	c, g := joinClient(t, `SELECT email, montant FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "email")
	if len(tr.Lost) != 0 {
		t.Fatalf("impasse alors que les schémas tranchent : %+v", tr.Lost)
	}
	if got := steps(tr); got != "clients.email → a.email\n" {
		t.Errorf("trace =\n%s", got)
	}
	if n := tr.Steps[0].Note; !strings.Contains(n, "seul clients la déclare") {
		t.Errorf("la lecture par le schéma n'est pas dite : %q", n)
	}
}

// Both declare it: a database would refuse the bare name unless the join says
// USING, so both ways are shown and the hop says why rather than picking one.
func TestTraceShowsBothSidesOfABareColumnBothDeclare(t *testing.T) {
	c, g := joinClient(t, `SELECT client_id FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k USING (client_id)`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "client_id")
	got := steps(tr)
	if !strings.Contains(got, "clients.client_id → a.client_id") || !strings.Contains(got, "contrats.client_id → a.client_id") {
		t.Errorf("les deux côtés devraient être montrés:\n%s", got)
	}
	for _, s := range tr.Steps {
		if s.Note == "" {
			t.Errorf("étape sans note : %+v", s)
		}
	}
}

// No schema to ask: the owner of a bare name is not readable, and the trail
// stops there and says which schema was missing.
func TestTraceStopsOnABareColumnWhenSchemasAreMissing(t *testing.T) {
	c, g := joinClient(t, `SELECT email FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, false)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "email")
	if len(tr.Steps) != 0 {
		t.Errorf("une étape a été inventée : %+v", tr.Steps)
	}
	if len(tr.Lost) == 0 || !strings.Contains(tr.Lost[0].Reason, "n'est pas déclaré") {
		t.Errorf("l'impasse devrait dire quel schéma manque : %+v", tr.Lost)
	}
}

// And downstream: a bare name no schema can place may be the column followed, so
// the recipe is reported rather than skipped as if it had not read it.
func TestTraceDownStopsOnAnAmbiguousBareColumn(t *testing.T) {
	c, g := joinClient(t, `SELECT email FROM "DKU"."CLIENTS" c JOIN "DKU"."CONTRATS" k ON c.client_id = k.client_id`, false)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "clients", "email")
	if len(tr.Steps) != 0 {
		t.Errorf("une étape a été inventée : %+v", tr.Steps)
	}
	if len(tr.Lost) == 0 {
		t.Fatal("la recipe qui lit la colonne a été passée sous silence")
	}
}

// ---- computed columns ----

// A column born in a query — a count of rows, a literal — is where its trail
// ends for a good reason, and it is not listed as a reading that failed.
func TestTraceSaysAColumnIsBornWhereNothingIsRead(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT COUNT(*) AS nb FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "nb")
	if len(tr.Lost) != 1 || !tr.Lost[0].Origin || !strings.Contains(tr.Lost[0].Reason, "COUNT(*)") {
		t.Errorf("fin = %+v", tr.Lost)
	}
}

// A column that is a function of two: both are followed, and each hop carries
// the expression and what kind of computation it is.
func TestTraceFollowsEveryColumnAFunctionReads(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid, nom AS libelle FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT CONCAT(libelle, '-', CAST(cid AS VARCHAR)) AS code FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "code")
	got := steps(tr)
	for _, want := range []string{"a.libelle → b.code (calculé)", "a.cid → b.code (calculé)", "clients.client_id → a.cid", "clients.nom → a.libelle"} {
		if !strings.Contains(got, want) {
			t.Errorf("manque %q:\n%s", want, got)
		}
	}
	for _, s := range tr.Steps {
		if s.ToColumn == "code" && (s.Kind != "func" || !strings.HasPrefix(s.Expr, "CONCAT(")) {
			t.Errorf("étape = %+v", s)
		}
	}
}

// Downstream, the same: a column feeding a function is followed into the column
// the function makes.
func TestTraceFollowsAColumnDownIntoAFunction(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid, nom AS libelle FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT CONCAT(libelle, '-', CAST(cid AS VARCHAR)) AS code FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "clients", "nom")
	if got := steps(tr); !strings.Contains(got, "a.libelle → b.code (calculé)") {
		t.Errorf("la fonction n'a pas été suivie vers l'aval:\n%s", got)
	}
}

// The computation lives in the CTE; the card must show it, not the rename.
func TestTraceShowsTheComputationOfACTE(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
		"compute_b": `WITH base AS (SELECT COUNT(cid) AS n FROM "DKU"."A") SELECT n AS nb FROM base`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "nb")
	var hop *TrailStep
	for i := range tr.Steps {
		if tr.Steps[i].ToDataset == "b" {
			hop = &tr.Steps[i]
		}
	}
	if hop == nil || hop.Expr != "COUNT(cid)" || hop.Kind != "agg" || !hop.Derived {
		t.Errorf("étape = %+v", hop)
	}
}

// What a function holds that could not be read is an impasse, said where it is.
func TestTraceSaysWhenAnExpressionHoldsAQueryItCannotRead(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT cid + (SELECT * FROM fx) AS v FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "v")
	if len(tr.Lost) == 0 || !strings.Contains(tr.Lost[0].Reason, "sous-requête") || tr.Lost[0].Origin {
		t.Errorf("impasse = %+v", tr.Lost)
	}
	if got := steps(tr); !strings.Contains(got, "a.cid → b.v") {
		t.Errorf("la partie lisible a été perdue:\n%s", got)
	}
}

// The column may belong to a table that is not one of the recipe's datasets (a
// shared table from another project): the impasse names it instead of blaming
// the schemas that were read.
func TestTraceNamesTheTableABareColumnMayComeFrom(t *testing.T) {
	c, g := joinClient(t, `SELECT zz FROM "DKU"."CLIENTS" c JOIN "OTHER"."AILLEURS" x ON c.client_id = x.client_id`, true)

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "zz")
	if len(tr.Lost) == 0 || !strings.Contains(tr.Lost[0].Reason, "AILLEURS") {
		t.Errorf("l'impasse ne nomme pas la table d'ailleurs : %+v", tr.Lost)
	}
}

// Each hop says where its recipe writes the column, which is what the page
// opens the code on.
func TestTraceLocatesEachHopInItsRecipe(t *testing.T) {
	c, g := traceClient(t, map[string]string{
		"compute_a": "SELECT\n  client_id AS cid\nFROM \"DKU\".\"CLIENTS\"",
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "nb_clients")
	for _, s := range tr.Steps {
		if s.Site == nil {
			t.Fatalf("étape sans site : %+v", s)
		}
	}
	for _, s := range tr.Steps {
		if s.Recipe == "compute_a" && (s.Site.Text != "client_id AS cid" || s.Site.Line != 2) {
			t.Errorf("site de compute_a = %+v", s.Site)
		}
		if s.Recipe == "compute_b" && s.Site.Text != "COUNT(cid) AS nb_clients" {
			t.Errorf("site de compute_b = %+v", s.Site)
		}
	}
}

// ---- what a trail keeps for the next one ----

func countingTraceClient(t *testing.T) (*Client, *model.Graph, *int32) {
	t.Helper()
	var reads int32
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(traceFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(traceDatasets))
		case strings.Contains(r.URL.Path, "/recipes/") && r.Method == http.MethodGet:
			atomic.AddInt32(&reads, 1)
			name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			payload := map[string]string{
				"compute_a": `SELECT client_id AS cid FROM "DKU"."CLIENTS"`,
				"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
			}[name]
			out, _ := json.Marshal(map[string]any{
				"recipe":  map[string]any{"name": name, "type": "sql_query"},
				"payload": payload,
			})
			w.Write(out)
		case r.Method == http.MethodPut:
			w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	g, err := c.FlowGraph(context.Background(), "P")
	if err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}
	return c, g, &reads
}

func TestASecondTrailDoesNotReadTheRecipesAgain(t *testing.T) {
	c, g, reads := countingTraceClient(t)
	ctx := context.Background()

	c.TraceColumn(ctx, "P", g, "b", "nb_clients")
	first := atomic.LoadInt32(reads)
	if first == 0 {
		t.Fatal("aucune recipe lue")
	}
	tr, _ := c.TraceColumn(ctx, "P", g, "clients", "client_id")
	if got := atomic.LoadInt32(reads); got != first {
		t.Errorf("%d lecture(s) de plus pour une deuxième trace", got-first)
	}
	// Kept with their sites, not only their queries.
	if len(tr.Steps) == 0 || tr.Steps[0].Site == nil {
		t.Errorf("la trace servie du cache a perdu ses sites : %+v", tr.Steps)
	}
}

func TestAWriteToTheProjectMakesTheNextTrailReadAgain(t *testing.T) {
	c, g, reads := countingTraceClient(t)
	ctx := context.Background()

	c.TraceColumn(ctx, "P", g, "b", "nb_clients")
	first := atomic.LoadInt32(reads)
	if err := c.SaveRecipe(ctx, "P", "compute_a", &RecipeAndPayload{}); err != nil {
		t.Fatalf("SaveRecipe: %v", err)
	}
	c.TraceColumn(ctx, "P", g, "b", "nb_clients")
	if atomic.LoadInt32(reads) == first {
		t.Error("la trace a répondu avec une recipe lue avant l'écriture")
	}
}

func TestAReloadMakesTheNextTrailReadAgain(t *testing.T) {
	c, g, reads := countingTraceClient(t)
	ctx := context.Background()

	c.TraceColumn(ctx, "P", g, "b", "nb_clients")
	first := atomic.LoadInt32(reads)
	c.ListDatasets(Fresh(ctx), "P")
	c.TraceColumn(ctx, "P", g, "b", "nb_clients")
	if atomic.LoadInt32(reads) == first {
		t.Error("un rechargement n'a pas oublié les recipes lues")
	}
}

// A recipe that cannot be read is crossed by name when a column of the same
// name is declared on the other side, and the hop says it was not read.
func TestAnUnreadRecipeIsCrossedByName(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "nom")
	if got := steps(tr); got != "clients.nom → a.nom\n" {
		t.Fatalf("étapes:\n%s", got)
	}
	s := tr.Steps[0]
	if !s.ByName || s.Recipe != "compute_a" || !strings.Contains(s.Note, "≈") || !strings.Contains(s.Note, "illisible") {
		t.Errorf("le saut par le nom ne se dit pas comme tel : %+v", s)
	}
	if len(tr.Lost) != 0 {
		t.Errorf("une impasse franchie par le nom est restée une impasse : %+v", tr.Lost)
	}

	// The other way: what the unread recipe makes of clients.nom.
	tr, _ = c.TraceColumn(context.Background(), "P", g, "clients", "nom")
	if got := steps(tr); got != "clients.nom → a.nom\n" || !tr.Steps[0].ByName {
		t.Errorf("vers l'aval:\n%s", got)
	}
}

// Nothing of that name on the other side: the impasse stays, and says that
// the name was looked for too.
func TestAnUnreadRecipeWithNoNameToMatchStaysAnImpasse(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "cid")
	if len(tr.Steps) != 0 {
		t.Errorf("cid n'a pas d'homonyme et a été relié:\n%s", steps(tr))
	}
	if len(tr.Lost) != 2 {
		t.Fatalf("attendait une impasse de chaque côté : %+v", tr.Lost)
	}
	for _, l := range tr.Lost {
		if !strings.Contains(l.Reason, "aucun dataset à moins de quatre recipes") {
			t.Errorf("l'impasse ne dit pas que le nom a été cherché : %q", l.Reason)
		}
	}
}

// A column that the tables right behind the unread recipe do not carry is
// looked for further up, and the hop names what it jumps over.
func TestANameIsLookedForPastTheTablesThatLackIt(t *testing.T) {
	datasets := strings.Replace(lineageDatasets, `[{"name":"nb_clients","type":"bigint"}]`,
		`[{"name":"nb_clients","type":"bigint"},{"name":"VILLE","type":"string"}]`, 1)
	c, g := traceClientWith(t, datasets, map[string]string{
		"compute_a": `SELECT client_id AS cid, nom, CURRENT_DATE AS charge_le FROM "DKU"."CLIENTS"`,
	})

	tr, _ := c.TraceColumn(context.Background(), "P", g, "b", "VILLE")
	if got := steps(tr); got != "clients.ville → b.VILLE\n" {
		t.Fatalf("étapes:\n%s", got)
	}
	if s := tr.Steps[0]; !s.ByName || s.Recipe != "compute_b" || !strings.Contains(s.Note, "après compute_a") {
		t.Errorf("le saut ne dit pas par où il passe : %+v", s)
	}
}

// A query that types the project key out reads the table DSS stores as
// `${projectKey}_…`: the key is known, so the two names are one.
func TestATableNamedWithTheProjectKeyTypedOutIsTheDataset(t *testing.T) {
	datasets := strings.ReplaceAll(traceDatasets, `"table":"CLIENTS"`, `"table":"${projectKey}_CLIENTS"`)
	c, g := traceClientWith(t, datasets, map[string]string{
		"compute_a": `SELECT c.client_id AS cid FROM DKU.P_clients c`,
	})
	tr, _ := c.TraceColumn(context.Background(), "P", g, "a", "cid")
	if got := steps(tr); got != "clients.client_id → a.cid\n" {
		t.Errorf("étapes:\n%s\nimpasses: %+v", got, tr.Lost)
	}
}
