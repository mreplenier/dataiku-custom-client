package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/dss"
)

// The flow the trail is walked over: a rename, then an aggregation.
const trailFlow = `{"nodes":{
 "clients":{"ref":"clients","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["compute_a"]},
 "compute_a":{"ref":"compute_a","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["clients"],"successors":["a"]},
 "a":{"ref":"a","type":"COMPUTABLE_DATASET","predecessors":["compute_a"],"successors":[]}}}`

func TestColumnTrailCrossesARename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(trailFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(`[{"name":"clients","type":"Snowflake","params":{"connection":"s","table":"CLIENTS"}},
			                 {"name":"a","type":"Snowflake","params":{"connection":"s","table":"A"}}]`))
		default:
			w.Write([]byte(`{"recipe":{"name":"compute_a","type":"sql_query"},
			  "payload":"SELECT client_id AS id FROM \"CLIENTS\""}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := newTestServer(t, srv.URL)

	rec := request(t, s, "/api/column?project=P&dataset=a&column=id")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var trail dss.ColumnTrail
	if err := json.Unmarshal(rec.Body.Bytes(), &trail); err != nil {
		t.Fatalf("réponse illisible: %v", err)
	}
	if len(trail.Steps) != 1 {
		t.Fatalf("étapes = %+v", trail.Steps)
	}
	step := trail.Steps[0]
	if step.FromDataset != "clients" || step.FromColumn != "client_id" || step.ToColumn != "id" {
		t.Errorf("étape = %+v", step)
	}
	if len(trail.Objects) != 3 {
		t.Errorf("objets allumés = %v, attendait les trois", trail.Objects)
	}
}

func TestColumnTrailNeedsItsThreeParameters(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	for _, path := range []string{
		"/api/column?project=P&dataset=a",
		"/api/column?project=P&column=id",
		"/api/column?dataset=a&column=id",
	} {
		if rec := request(t, s, path); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, attendait un refus", path, rec.Code)
		}
	}
}
