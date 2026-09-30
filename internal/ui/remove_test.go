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

// removingDSS answers a deletion and a zone move, and records what it was asked.
func removingDSS(t *testing.T, calls *[]string, graphHits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil && r.Method != http.MethodGet {
			*calls = append(*calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		}
		switch {
		case r.Method == http.MethodDelete:
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/items"):
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/flow/zones/") && r.Method == http.MethodPost:
			// A real instance refuses a zone without a colour, in these words.
			var in struct{ Color string }
			json.NewDecoder(r.Body).Decode(&in)
			if in.Color == "" {
				http.Error(w, `{"message":"Required field 'color' is missing."}`, http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"id":"z-neuve","name":"Neuve"}`))
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			if graphHits != nil {
				atomic.AddInt32(graphHits, 1)
			}
			w.Write([]byte(syntheticFlow(6)))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(`[{"name":"obj0000","type":"Snowflake","managed":true,
			  "params":{"connection":"snow","schema":"DKU","table":"OBJ0000"}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The plan is a read. Nothing about it may reach DSS as a write, because it is
// shown before anyone has agreed to anything.
func TestRemovalPlanWritesNothing(t *testing.T) {
	var calls []string
	s := newTestServer(t, removingDSS(t, &calls, nil).URL)

	rec := request(t, s, "/api/delete/plan?project=SALES&objects=obj0002")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp RemovalResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("réponse illisible: %v", err)
	}
	if len(calls) != 0 {
		t.Errorf("le plan a écrit: %v", calls)
	}
	if !resp.Editable {
		t.Errorf("plan non modifiable sur un nœud de design: %s", resp.Reason)
	}
	// obj0002 is written by obj0001, which has no other output: the recipe comes
	// along, and the flow's synthetic chain means obj0003 breaks.
	if len(resp.Plan.Objects) != 2 {
		t.Errorf("objets = %+v", resp.Plan.Objects)
	}
	if len(resp.Plan.Breaks) != 1 {
		t.Errorf("casse = %+v", resp.Plan.Breaks)
	}
}

func TestDeleteDropsTheCachedFlow(t *testing.T) {
	var hits int32
	s := newTestServer(t, removingDSS(t, nil, &hits).URL)

	request(t, s, "/api/flow?project=SALES")
	request(t, s, "/api/flow?project=SALES")
	if hits != 1 {
		t.Fatalf("%d lectures du graphe avant suppression", hits)
	}

	rec := post(t, s, "/api/delete", `{"project":"SALES","dropData":true,
	  "objects":[{"ref":"obj0002","name":"obj0002","kind":"dataset","managed":true}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res RemoveResult
	json.Unmarshal(rec.Body.Bytes(), &res)
	if len(res.Deleted) != 1 || res.Deleted[0] != "obj0002" {
		t.Errorf("supprimés = %v", res.Deleted)
	}

	request(t, s, "/api/flow?project=SALES")
	if hits != 2 {
		t.Errorf("%d lectures du graphe après suppression, en attendait 2", hits)
	}
}

// The kind an object is decides what DSS is told it is, and it is read from the
// flow rather than taken from the request.
func TestZoneMoveNamesTheObjectsKindItself(t *testing.T) {
	var calls []string
	s := newTestServer(t, removingDSS(t, &calls, nil).URL)

	rec := post(t, s, "/api/zone/move", `{"project":"SALES","zone":"z-a","objects":["obj0000","obj0001"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res ZoneMoveResult
	json.Unmarshal(rec.Body.Bytes(), &res)
	if strings.Join(res.Moved, ",") != "obj0000,obj0001" {
		t.Errorf("déplacés = %v", res.Moved)
	}
	for _, c := range calls {
		if !strings.Contains(c, "/flow/zones/z-a/items") {
			t.Errorf("appel inattendu: %q", c)
		}
	}
}

func TestZoneMoveCreatesTheZoneWhenAsked(t *testing.T) {
	s := newTestServer(t, removingDSS(t, nil, nil).URL)

	rec := post(t, s, "/api/zone/move", `{"project":"SALES","newZone":"Neuve","objects":["obj0000"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res ZoneMoveResult
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Zone != "z-neuve" || res.Name != "Neuve" {
		t.Errorf("zone = %+v", res)
	}
}

func TestZoneMoveRefusesAnObjectOutsideTheFlow(t *testing.T) {
	s := newTestServer(t, removingDSS(t, nil, nil).URL)

	rec := post(t, s, "/api/zone/move", `{"project":"SALES","zone":"z-a","objects":["inconnu"]}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, attendait un refus: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteIsRefusedOnAReadOnlyInstance(t *testing.T) {
	t.Setenv("DKU_PROD_API_KEY", "test-key")
	cfg := &config.Config{
		DefaultInstance: "prod",
		Instances:       []config.Instance{{Name: "prod", URL: removingDSS(t, nil, nil).URL, Role: config.RoleAutomation}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, call := range []struct{ path, body string }{
		{"/api/delete", `{"project":"SALES","objects":[{"name":"obj0000","kind":"dataset"}]}`},
		{"/api/zone/move", `{"project":"SALES","zone":"z-a","objects":["obj0000"]}`},
	} {
		if rec := post(t, s, call.path, call.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, attendait 403", call.path, rec.Code)
		}
	}
}

// The plan of a zone move reads and writes nothing on the instance beyond the
// flow it already has: it is worked out from where each object is now.
func TestZonePlanMovesNothing(t *testing.T) {
	var calls []string
	s := newTestServer(t, removingDSS(t, &calls, nil).URL)

	rec := request(t, s, "/api/zone/plan?project=SALES&newZone=Neuve&objects=obj0000,obj0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var plan struct {
		Create bool                   `json:"create"`
		Moving []struct{ Ref string } `json:"moving"`
	}
	json.Unmarshal(rec.Body.Bytes(), &plan)
	if !plan.Create || len(plan.Moving) != 2 {
		t.Errorf("plan = %s", rec.Body.String())
	}
	if len(calls) != 0 {
		t.Errorf("un plan a écrit : %v", calls)
	}
	if rec := request(t, s, "/api/zone/plan?project=SALES&objects=obj0000"); rec.Code != http.StatusBadRequest {
		t.Errorf("sans zone cible : status %d", rec.Code)
	}
}

// A zone is saved as it was read, with the name replaced; the default zone is
// not deleted.
func TestAZoneIsSavedAsItWasRead(t *testing.T) {
	var saved map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"id":"z1","name":"Contrats","color":"#9b7fe8","position":{"x":1}}`))
		case http.MethodPut:
			json.NewDecoder(r.Body).Decode(&saved)
			w.Write([]byte(`{}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := newTestServer(t, srv.URL)

	rec := put(t, s, "/api/zone", map[string]any{"project": "P", "zone": "z1", "name": "Polices"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if saved["name"] != "Polices" || saved["color"] != "#9b7fe8" || saved["position"] == nil {
		t.Errorf("saved = %v", saved)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/zone", strings.NewReader(`{"project":"P","zone":"default"}`))
	req.Header.Set("X-DKU-Token", s.Token())
	del := httptest.NewRecorder()
	s.Handler().ServeHTTP(del, req)
	if del.Code != http.StatusBadRequest {
		t.Errorf("deleting the default zone: status %d", del.Code)
	}
}

// Several zones: a colour is applied to each as it was read, a name to none —
// two zones of one name are two boxes nobody can tell apart — and a deletion
// goes through each, in order.
func TestSeveralZonesAreEditedOneByOne(t *testing.T) {
	var puts, dels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"id":"` + id + `","name":"` + id + `","color":"#9b7fe8","position":{}}`))
		case http.MethodPut:
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			puts = append(puts, id+"="+in["color"].(string))
			w.Write([]byte(`{}`))
		case http.MethodDelete:
			dels = append(dels, id)
			w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := newTestServer(t, srv.URL)

	rec := put(t, s, "/api/zone", map[string]any{"project": "P", "zones": []string{"a", "b"}, "color": "#2ab1ac"})
	if rec.Code != http.StatusOK || strings.Join(puts, ",") != "a=#2ab1ac,b=#2ab1ac" {
		t.Errorf("status %d, puts %v", rec.Code, puts)
	}
	if rec := put(t, s, "/api/zone", map[string]any{"project": "P", "zones": []string{"a", "b"}, "name": "X"}); rec.Code != http.StatusBadRequest {
		t.Errorf("one name for two zones: status %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/zone", strings.NewReader(`{"project":"P","zones":["a","b"]}`))
	req.Header.Set("X-DKU-Token", s.Token())
	del := httptest.NewRecorder()
	s.Handler().ServeHTTP(del, req)
	if del.Code != http.StatusOK || strings.Join(dels, ",") != "a,b" {
		t.Errorf("status %d, deleted %v", del.Code, dels)
	}
}
