package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A project with two datasets on the warehouse and one on a source system, which
// is the shape every question here is asked against.
const projectDatasetsJSON = `[
 {"name":"clients","projectKey":"P","type":"PostgreSQL","managed":false,
  "params":{"connection":"pg_src","schema":"public","table":"clients","mode":"table"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"},{"name":"nom","type":"string"}]}},
 {"name":"kpi_agence","projectKey":"P","type":"Snowflake","managed":true,
  "shortDesc":"Les KPI","tags":["socle"],
  "params":{"connection":"snowflake_prod","catalog":"ANALYTICS","schema":"DKU","table":"KPI_AGENCE","mode":"table"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"},{"name":"ca","type":"double"}]},
  "partitioning":{"dimensions":[{"name":"date"}]},
  "versionTag":{"versionNumber":7},
  "metrics":{"probes":[{"type":"records"}]},
  "flowOptions":{"virtualizable":false}},
 {"name":"contrats","projectKey":"P","type":"Snowflake","managed":true,
  "params":{"connection":"snowflake_prod","catalog":"ANALYTICS","schema":"DKU","table":"CONTRATS","mode":"table"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"},{"name":"prime","type":"double"}]}}
]`

// creationServer answers the four calls a creation makes: the listing it copies
// from, the POST itself, the read-back, and the recipe endpoints.
type creationServer struct {
	posted   []map[string]any
	paths    []string
	recipePL string
}

func (s *creationServer) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodPost:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("corps du POST illisible: %v", err)
			}
			s.posted = append(s.posted, body)
			w.Write([]byte(`{"name":"compute_clients_prepared"}`))
		case r.Method == http.MethodPut:
			var rp RecipeAndPayload
			json.NewDecoder(r.Body).Decode(&rp)
			s.recipePL = rp.Payload
			w.Write([]byte(`{}`))
		case strings.Contains(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"recipe":{"name":"compute_clients_prepared","type":"sql_query","optionalDependencies":false},"payload":""}`))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(projectDatasetsJSON))
		default:
			// One dataset, read back after its creation.
			w.Write([]byte(`{"name":"clients_prepared","type":"Snowflake","managed":true,
			  "params":{"connection":"snowflake_prod","catalog":"ANALYTICS","schema":"DKU","table":"CLIENTS_PREPARED"}}`))
		}
	})
}

// The rule the file rests on: a new dataset is a dataset that already works on
// that connection, with its identity and its data taken out.
func TestCreateDatasetCopiesANeighbourOnTheSameConnection(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	_, err := c.CreateDataset(context.Background(), "P", NewDataset{
		Name:    "clients_prepared",
		Managed: true,
		Storage: []DatasetField{
			{Key: "connection", Value: "snowflake_prod"},
			{Key: "catalog", Value: "ANALYTICS"},
			{Key: "schema", Value: "DKU"},
			{Key: "table", Value: "CLIENTS_PREPARED"},
		},
	})
	if err != nil {
		t.Fatalf("CreateDataset: %v", err)
	}
	if len(srv.posted) != 1 {
		t.Fatalf("%d POST, en attendait 1 (%v)", len(srv.posted), srv.paths)
	}
	def := srv.posted[0]

	if def["type"] != "Snowflake" {
		t.Errorf("type = %v, attendait celui du voisin copié", def["type"])
	}
	if def["name"] != "clients_prepared" || def["projectKey"] != "P" || def["managed"] != true {
		t.Errorf("identité = %v %v %v", def["name"], def["projectKey"], def["managed"])
	}
	params, _ := def["params"].(map[string]any)
	if params["table"] != "CLIENTS_PREPARED" || params["schema"] != "DKU" || params["catalog"] != "ANALYTICS" {
		t.Errorf("adresse = %v", params)
	}
	// The flag that is not an address, and that nobody typed, came along for the
	// ride — which is the entire point of copying rather than building.
	if params["mode"] != "table" {
		t.Errorf("mode = %v, attendait celui du voisin", params["mode"])
	}
	if opts, ok := def["flowOptions"].(map[string]any); !ok || opts["virtualizable"] != false {
		t.Errorf("flowOptions = %v, attendait celles du voisin", def["flowOptions"])
	}
}

// What must not be copied: the neighbour's identity, its history, and above all
// its data — a new dataset that arrived declaring someone else's columns would
// be a dataset whose first build has to argue with its own schema.
func TestCreateDatasetLeavesTheNeighboursIdentityBehind(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	_, err := c.CreateDataset(context.Background(), "P", NewDataset{
		Name:    "clients_prepared",
		Managed: true,
		Storage: []DatasetField{{Key: "connection", Value: "snowflake_prod"}, {Key: "table", Value: "X"}},
	})
	if err != nil {
		t.Fatalf("CreateDataset: %v", err)
	}
	def := srv.posted[0]
	for _, gone := range []string{"shortDesc", "tags", "versionTag", "metrics"} {
		if _, present := def[gone]; present {
			t.Errorf("%s a été recopié du voisin", gone)
		}
	}
	schema, _ := def["schema"].(map[string]any)
	if cols, _ := schema["columns"].([]any); len(cols) != 0 {
		t.Errorf("schema = %v, attendait vide", schema)
	}
	part, _ := def["partitioning"].(map[string]any)
	if dims, _ := part["dimensions"].([]any); len(dims) != 0 {
		t.Errorf("partitioning = %v, attendait non partitionné", part)
	}
}

// A connection this project has never used has no neighbour to copy. Rather than
// posting a definition made up field by field, the creation says so.
func TestCreateDatasetRefusesToInventADefinition(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	_, err := c.CreateDataset(context.Background(), "P", NewDataset{
		Name:    "ailleurs",
		Storage: []DatasetField{{Key: "connection", Value: "bigquery_lab"}},
	})
	if err == nil {
		t.Fatal("création acceptée sans rien à copier ni adresse")
	}
	if len(srv.posted) != 0 {
		t.Errorf("une définition inventée a été postée: %v", srv.posted[0])
	}
}

func TestCreateDatasetRefusesAnImpossibleName(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))
	if _, err := c.CreateDataset(context.Background(), "P", NewDataset{Name: "mes clients"}); err == nil {
		t.Fatal("un nom avec une espace a été accepté")
	}
}

func TestCreateRecipeWiresItThenWritesItsCode(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	name, err := c.CreateRecipe(context.Background(), "P", NewRecipe{
		Name:    "compute_clients_prepared",
		Type:    "sql_query",
		Inputs:  []string{"clients", "contrats"},
		Outputs: []string{"clients_prepared"},
		Payload: "SELECT 1",
	})
	if err != nil {
		t.Fatalf("CreateRecipe: %v", err)
	}
	if name != "compute_clients_prepared" {
		t.Errorf("nom = %q", name)
	}
	proto, _ := srv.posted[0]["recipePrototype"].(map[string]any)
	if proto["type"] != "sql_query" || proto["projectKey"] != "P" {
		t.Errorf("prototype = %v", proto)
	}
	if got := refsOf(proto["inputs"]); got != "clients,contrats" {
		t.Errorf("entrées = %q", got)
	}
	if got := refsOf(proto["outputs"]); got != "clients_prepared" {
		t.Errorf("sorties = %q", got)
	}
	// The code goes through the ordinary save, on a read of the recipe DSS has
	// just created — not in the creation body.
	if srv.recipePL != "SELECT 1" {
		t.Errorf("payload écrit = %q", srv.recipePL)
	}
	if last := srv.paths[len(srv.paths)-1]; !strings.HasPrefix(last, "PUT ") {
		t.Errorf("dernier appel = %q, attendait la sauvegarde du code", last)
	}
}

// The output exists before the recipe that writes it: DSS refuses a recipe
// pointing at nothing, while a dataset nobody writes is merely empty.
func TestCreateDerivationCreatesTheOutputFirst(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	out, recipe, err := c.CreateDerivation(context.Background(), "P", NewDerivation{
		Inputs:     []string{"clients"},
		Output:     NewDataset{Name: "clients_prepared", Storage: []DatasetField{{Key: "connection", Value: "snowflake_prod"}, {Key: "table", Value: "CLIENTS_PREPARED"}}},
		RecipeType: "sql_query",
		Payload:    "SELECT 1",
	})
	if err != nil {
		t.Fatalf("CreateDerivation: %v", err)
	}
	if out != "clients_prepared" || recipe != "compute_clients_prepared" {
		t.Errorf("créé %q et %q", out, recipe)
	}
	var order []string
	for _, p := range srv.paths {
		if strings.HasPrefix(p, "POST ") {
			order = append(order, p)
		}
	}
	if len(order) != 2 || !strings.HasSuffix(order[0], "/datasets/") || !strings.HasSuffix(order[1], "/recipes/") {
		t.Errorf("ordre des créations = %v", order)
	}
	// And the output is managed whatever the caller said: it is about to be
	// written by a recipe, which is what managed means.
	if srv.posted[0]["managed"] != true {
		t.Errorf("la sortie n'est pas managed: %v", srv.posted[0]["managed"])
	}
}

func refsOf(role any) string {
	m, _ := role.(map[string]any)
	main, _ := m["main"].(map[string]any)
	items, _ := main["items"].([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		it, _ := item.(map[string]any)
		ref, _ := it["ref"].(string)
		out = append(out, ref)
	}
	return strings.Join(out, ",")
}

// Writing into a dataset that already exists. The first half of a derivation
// becomes a read: nothing about the output is created, and nothing about it is
// written either — the panel sends back the address it read off the dataset, and
// re-writing that would turn "write into this table" into a save nobody asked
// for.
func TestCreateDerivationCanWriteIntoAnExistingOutput(t *testing.T) {
	srv := &creationServer{}
	c, _ := newTestClient(t, srv.handler(t))

	out, recipe, err := c.CreateDerivation(context.Background(), "P", NewDerivation{
		Inputs:      []string{"clients"},
		Output:      NewDataset{Name: "clients_prepared", Storage: []DatasetField{{Key: "table", Value: "AUTRE"}}},
		RecipeType:  "sql_query",
		Payload:     "SELECT 1",
		ReuseOutput: true,
	})
	if err != nil {
		t.Fatalf("CreateDerivation: %v", err)
	}
	if out != "clients_prepared" || recipe != "compute_clients_prepared" {
		t.Errorf("créé %q et %q", out, recipe)
	}
	var posted []string
	for _, p := range srv.paths {
		if strings.HasPrefix(p, "POST ") {
			posted = append(posted, p)
		}
	}
	if len(posted) != 1 || !strings.HasSuffix(posted[0], "/recipes/") {
		t.Errorf("POST = %v, attendait la recipe seule", posted)
	}
	for _, p := range srv.paths {
		if strings.HasPrefix(p, "PUT ") && strings.Contains(p, "/datasets/") {
			t.Errorf("le dataset existant a été réécrit: %q", p)
		}
	}
}

// And a name that is not there is refused rather than quietly created: the panel
// said "existing", and creating one instead would be answering a different
// question from the one that was asked.
func TestCreateDerivationRefusesAMissingExistingOutput(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
	}))

	_, _, err := c.CreateDerivation(context.Background(), "P", NewDerivation{
		Inputs:      []string{"clients"},
		Output:      NewDataset{Name: "jamais_vu"},
		RecipeType:  "sql_query",
		ReuseOutput: true,
	})
	if err == nil {
		t.Fatal("une sortie inexistante a été acceptée comme existante")
	}
	if !strings.Contains(err.Error(), "jamais_vu") {
		t.Errorf("message = %q", err)
	}
}

func TestOutputExistsDistinguishesAbsentFromBroken(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/present") {
			w.Write([]byte(`{"name":"present"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/absent") {
			http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
	}))

	if ok, err := c.OutputExists(context.Background(), "P", "present"); !ok || err != nil {
		t.Errorf("present: %v %v", ok, err)
	}
	if ok, err := c.OutputExists(context.Background(), "P", "absent"); ok || err != nil {
		t.Errorf("absent: %v %v", ok, err)
	}
	// An instance that will not answer is not the same as an absent dataset, and
	// reporting it as one would offer to create something that is already there.
	if _, err := c.OutputExists(context.Background(), "P", "cassé"); err == nil {
		t.Error("une erreur d'instance a été lue comme une absence")
	}
}
