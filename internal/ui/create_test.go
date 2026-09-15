package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"dku/internal/config"
)

const creationDatasets = `[
 {"name":"clients","projectKey":"SALES","type":"Snowflake","managed":false,
  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"CLIENTS","mode":"table"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"}]}},
 {"name":"kpi","projectKey":"SALES","type":"Snowflake","managed":true,
  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"KPI","mode":"table"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"},{"name":"ca","type":"double"}]}}
]`

// creatingDSS answers a creation the way a DSS instance would, and counts the
// graph fetches so a test can see the cache being dropped.
func creatingDSS(t *testing.T, graphHits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			if graphHits != nil {
				atomic.AddInt32(graphHits, 1)
			}
			w.Write([]byte(syntheticFlow(4)))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"name":"compute_clients_prepared"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(`{}`))
		case r.Method == http.MethodPut:
			w.Write([]byte(`{}`))
		case strings.Contains(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"recipe":{"name":"compute_clients_prepared","type":"sql_query"},"payload":""}`))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(creationDatasets))
		case strings.Contains(r.URL.Path, "/datasets/"):
			w.Write([]byte(`{"name":"clients_prepared","type":"Snowflake","managed":true,
			  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"CLIENTS_PREPARED"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The draft answers every question the panel would otherwise have to ask: the
// name, the address, the code, and what to suggest behind the connection field.
func TestDraftAnswersTheWholePanel(t *testing.T) {
	s := newTestServer(t, creatingDSS(t, nil).URL)

	rec := request(t, s, "/api/create/draft?project=SALES&kind=recipe&inputs=clients")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp DraftResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("réponse illisible: %v", err)
	}
	if !resp.Editable {
		t.Errorf("brouillon non modifiable sur un nœud de design: %s", resp.Reason)
	}
	if resp.Draft.Name != "clients_prepared" || resp.Draft.RecipeType != "sql_query" {
		t.Errorf("brouillon = %+v", resp.Draft)
	}
	if !strings.Contains(resp.Draft.Payload, `"AN"."DKU"."CLIENTS"`) {
		t.Errorf("le SQL ne lit pas la table:\n%s", resp.Draft.Payload)
	}
	if len(resp.Connections) == 0 || resp.Connections[0] != "snow" {
		t.Errorf("connexions = %v", resp.Connections)
	}
}

// A creation is two writes, and the flow that is cached from before them
// describes a project that no longer exists.
func TestCreateDropsTheCachedFlow(t *testing.T) {
	var hits int32
	s := newTestServer(t, creatingDSS(t, &hits).URL)

	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow: %s", rec.Body.String())
	}
	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow: %s", rec.Body.String())
	}
	if hits != 1 {
		t.Fatalf("%d lectures du graphe avant création, en attendait 1", hits)
	}

	rec := post(t, s, "/api/create", `{"project":"SALES","kind":"recipe","name":"clients_prepared",
	  "inputs":["clients"],"recipeType":"sql_query","payload":"SELECT 1",
	  "storage":[{"key":"connection","value":"snow"},{"key":"table","value":"CLIENTS_PREPARED"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("création: status %d: %s", rec.Code, rec.Body.String())
	}
	var resp CreateResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Name != "clients_prepared" || resp.Recipe != "compute_clients_prepared" {
		t.Errorf("créé = %+v", resp)
	}

	if rec := request(t, s, "/api/flow?project=SALES"); rec.Code != http.StatusOK {
		t.Fatalf("flow: %s", rec.Body.String())
	}
	if hits != 2 {
		t.Errorf("%d lectures du graphe après création, en attendait 2", hits)
	}
}

func TestCreateRefusesARecipeWithoutInputs(t *testing.T) {
	s := newTestServer(t, creatingDSS(t, nil).URL)

	rec := post(t, s, "/api/create", `{"project":"SALES","kind":"recipe","name":"orphelin","inputs":[]}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, attendait un refus: %s", rec.Code, rec.Body.String())
	}
}

// An automation node runs bundles; it is not where a project is designed. The
// refusal is the same one a save and a rename give.
func TestCreateIsRefusedOnAReadOnlyInstance(t *testing.T) {
	t.Setenv("DKU_PROD_API_KEY", "test-key")
	cfg := &config.Config{
		DefaultInstance: "prod",
		Instances:       []config.Instance{{Name: "prod", URL: creatingDSS(t, nil).URL, Role: config.RoleAutomation}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := post(t, s, "/api/create", `{"project":"SALES","kind":"dataset","name":"clients_bis",
	  "storage":[{"key":"connection","value":"snow"},{"key":"table","value":"CLIENTS_BIS"}]}`)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d, attendait 403: %s", rec.Code, rec.Body.String())
	}
}

// Writing into a dataset that already exists. Nothing about the output is
// created, and — the part that matters — nothing about it is written either:
// the panel sends back the address it read off the dataset, and a save of that
// would be a re-pointing nobody asked for.
func TestCreateCanWriteIntoAnExistingOutput(t *testing.T) {
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes = append(writes, r.Method+" "+r.URL.Path)
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"name":"compute_kpi"}`))
		case r.Method == http.MethodPut:
			w.Write([]byte(`{}`))
		case strings.Contains(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"recipe":{"name":"compute_kpi","type":"sql_query"},"payload":""}`))
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(syntheticFlow(4)))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(creationDatasets))
		default:
			w.Write([]byte(`{"name":"kpi","type":"Snowflake","managed":true,
			  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"KPI"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := newTestServer(t, srv.URL)

	rec := post(t, s, "/api/create", `{"project":"SALES","kind":"recipe","name":"kpi",
	  "reuseOutput":true,"inputs":["clients"],"recipeType":"sql_query","payload":"SELECT 1",
	  "storage":[{"key":"connection","value":"ailleurs"},{"key":"table","value":"AUTRE"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp CreateResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if !resp.Reused {
		t.Error("la réponse ne dit pas que la sortie était déjà là")
	}
	if resp.Name != "kpi" || resp.Recipe != "compute_kpi" {
		t.Errorf("réponse = %+v", resp)
	}
	for _, call := range writes {
		if strings.HasSuffix(call, "/datasets/") || strings.Contains(call, "PUT /public/api/projects/SALES/datasets/") {
			t.Errorf("le dataset existant a été créé ou réécrit: %q", call)
		}
	}
}
