package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A small flow: clients -> compute_scores -> scores -> compute_rapport -> rapport,
// with compute_rapport also reading a second table. It is the shape every
// question about a deletion is asked against.
const removalFlow = `{"nodes":{
 "clients":{"ref":"clients","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["compute_scores"]},
 "compute_scores":{"ref":"compute_scores","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["clients"],"successors":["scores"]},
 "scores":{"ref":"scores","type":"COMPUTABLE_DATASET","predecessors":["compute_scores"],"successors":["compute_rapport"]},
 "quittances":{"ref":"quittances","type":"COMPUTABLE_DATASET","predecessors":[],"successors":["compute_rapport"]},
 "compute_rapport":{"ref":"compute_rapport","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
   "predecessors":["scores","quittances"],"successors":["rapport"]},
 "rapport":{"ref":"rapport","type":"COMPUTABLE_DATASET","predecessors":["compute_rapport"],"successors":[]}
}}`

const removalDatasets = `[
 {"name":"clients","type":"PostgreSQL","managed":false,
  "params":{"connection":"pg_src","schema":"public","table":"clients"}},
 {"name":"scores","type":"Snowflake","managed":true,
  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"SCORES"}},
 {"name":"quittances","type":"Snowflake","managed":true,
  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"QUITTANCES"}},
 {"name":"rapport","type":"Snowflake","managed":true,
  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"RAPPORT"}}
]`

type deleteServer struct {
	deleted []string // "METHOD path?query"
}

func (s *deleteServer) client(t *testing.T) *Client {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete:
			s.deleted = append(s.deleted, r.URL.Path+"?"+r.URL.RawQuery)
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(removalFlow))
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(removalDatasets))
		default:
			http.NotFound(w, r)
		}
	}))
	return c
}

// Deleting a dataset is never only that: the recipe that writes it would be left
// with no output, which DSS cannot open — so the plan pulls it in and says why.
func TestPlanPullsInTheRecipeThatWouldWriteNothing(t *testing.T) {
	c := (&deleteServer{}).client(t)

	plan, err := c.PlanRemoval(context.Background(), "P", []string{"scores"})
	if err != nil {
		t.Fatalf("PlanRemoval: %v", err)
	}
	if got := names(plan.Objects); got != "compute_scores,scores" {
		t.Errorf("objets = %q, attendait la recipe puis le dataset", got)
	}
	if plan.Objects[0].Why == "" {
		t.Error("la recipe ajoutée n'explique pas pourquoi elle est là")
	}
	if plan.Objects[1].Why != "" {
		t.Error("le dataset demandé a une justification, alors qu'il a été demandé")
	}
	// And the recipe reading it is listed, not deleted.
	if len(plan.Breaks) != 1 || plan.Breaks[0].Name != "compute_rapport" {
		t.Fatalf("casse = %+v", plan.Breaks)
	}
	if got := strings.Join(plan.Breaks[0].Reads, ","); got != "scores" {
		t.Errorf("compute_rapport casse à cause de %q", got)
	}
}

// The data question is only asked where it can be answered without destroying
// something this project does not own.
func TestPlanOffersToDropOnlyManagedData(t *testing.T) {
	c := (&deleteServer{}).client(t)

	managed, err := c.PlanRemoval(context.Background(), "P", []string{"scores"})
	if err != nil {
		t.Fatalf("PlanRemoval: %v", err)
	}
	if len(managed.Data) != 1 || managed.Data[0] != "AN.DKU.SCORES" {
		t.Errorf("données = %v, attendait la table de scores", managed.Data)
	}

	// clients only reads a table someone else owns. Nothing here may drop it.
	source, err := c.PlanRemoval(context.Background(), "P", []string{"clients"})
	if err != nil {
		t.Fatalf("PlanRemoval: %v", err)
	}
	if len(source.Data) != 0 {
		t.Errorf("données = %v, attendait aucune proposition sur une table non managée", source.Data)
	}
	if source.Objects[0].Managed {
		t.Error("clients est annoncé comme managed")
	}
}

// Deleting a recipe on its own leaves its output with nothing writing it. That
// is allowed — the data is still there — and it is said.
func TestPlanReportsWhatIsLeftOrphaned(t *testing.T) {
	c := (&deleteServer{}).client(t)

	plan, err := c.PlanRemoval(context.Background(), "P", []string{"compute_scores"})
	if err != nil {
		t.Fatalf("PlanRemoval: %v", err)
	}
	if got := names(plan.Objects); got != "compute_scores" {
		t.Errorf("objets = %q, attendait la recipe seule", got)
	}
	if len(plan.Orphans) != 1 || plan.Orphans[0] != "scores" {
		t.Errorf("orphelins = %v", plan.Orphans)
	}
}

func TestPlanRefusesWhatItCannotDelete(t *testing.T) {
	c := (&deleteServer{}).client(t)

	if _, err := c.PlanRemoval(context.Background(), "P", []string{"inexistant"}); err == nil {
		t.Error("un objet absent du flow a été accepté")
	}
	if _, err := c.PlanRemoval(context.Background(), "P", nil); err == nil {
		t.Error("une suppression vide a été acceptée")
	}
}

// The order is the whole of the execution's correctness: a dataset deleted
// before the recipe that writes it leaves that recipe broken in between.
func TestRemoveDeletesRecipesBeforeDatasets(t *testing.T) {
	srv := &deleteServer{}
	c := srv.client(t)

	plan, err := c.PlanRemoval(context.Background(), "P", []string{"scores"})
	if err != nil {
		t.Fatalf("PlanRemoval: %v", err)
	}
	done, err := c.Remove(context.Background(), "P", plan.Objects, true)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if strings.Join(done, ",") != "compute_scores,scores" {
		t.Errorf("supprimés = %v", done)
	}
	if len(srv.deleted) != 2 {
		t.Fatalf("appels = %v", srv.deleted)
	}
	if !strings.Contains(srv.deleted[0], "/recipes/compute_scores") {
		t.Errorf("premier appel = %q", srv.deleted[0])
	}
	if !strings.Contains(srv.deleted[1], "/datasets/scores") || !strings.Contains(srv.deleted[1], "dropData=true") {
		t.Errorf("second appel = %q", srv.deleted[1])
	}
}

// Asking to drop the data of a dataset this project only reads is refused by the
// execution, not only by the panel: a request can arrive without one.
func TestRemoveNeverDropsDataItDoesNotOwn(t *testing.T) {
	srv := &deleteServer{}
	c := srv.client(t)

	_, err := c.Remove(context.Background(), "P", []RemovalItem{
		{Ref: "clients", Name: "clients", Kind: "dataset", Managed: false},
	}, true)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if len(srv.deleted) != 1 {
		t.Fatalf("appels = %v", srv.deleted)
	}
	if strings.Contains(srv.deleted[0], "dropData") {
		t.Errorf("dropData envoyé sur une table non managée: %q", srv.deleted[0])
	}
}

// An object someone else has already deleted is the state that was wanted.
func TestRemoveTreatsAlreadyGoneAsDone(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
	}))

	done, err := c.Remove(context.Background(), "P", []RemovalItem{
		{Name: "parti", Kind: "dataset"},
	}, false)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if len(done) != 1 {
		t.Errorf("supprimés = %v", done)
	}
}

// ---- zones ----

func TestMoveToZonePostsTheItemTheReadSpelling(t *testing.T) {
	var posted []map[string]any
	var paths []string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		posted = append(posted, body)
		w.Write([]byte(`{}`))
	}))

	moved, err := c.MoveToZone(context.Background(), "P", "z-sinistres", []ZoneRef{
		{ObjectID: "scores", ObjectType: "DATASET"},
		{ObjectID: "compute_scores", ObjectType: "RECIPE"},
	})
	if err != nil {
		t.Fatalf("MoveToZone: %v", err)
	}
	if strings.Join(moved, ",") != "scores,compute_scores" {
		t.Errorf("déplacés = %v", moved)
	}
	if paths[0] != "/public/api/projects/P/flow/zones/z-sinistres/items" {
		t.Errorf("chemin = %q", paths[0])
	}
	// The project key is filled in rather than required of the caller.
	if posted[0]["projectKey"] != "P" || posted[0]["objectId"] != "scores" || posted[0]["objectType"] != "DATASET" {
		t.Errorf("corps = %v", posted[0])
	}
}

func TestMoveToZoneRefusesAnEmptyTarget(t *testing.T) {
	c := (&deleteServer{}).client(t)
	if _, err := c.MoveToZone(context.Background(), "P", "", []ZoneRef{{ObjectID: "x", ObjectType: "DATASET"}}); err == nil {
		t.Error("zone vide acceptée")
	}
	if _, err := c.MoveToZone(context.Background(), "P", "z", nil); err == nil {
		t.Error("déplacement sans objet accepté")
	}
}

func names(items []RemovalItem) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Name)
	}
	return strings.Join(out, ",")
}
