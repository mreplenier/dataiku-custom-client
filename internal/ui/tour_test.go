package ui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"dku/internal/dss"
	"dku/internal/model"
)

// tourGraph builds a flow from "from>to" pairs. A name starting with r_ is a
// recipe, its type after the second underscore (r_1_sql_query); anything else
// is a dataset.
func tourGraph(links ...string) *model.Graph {
	var nodes []model.Node
	seen := map[string]bool{}
	add := func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		n := model.Node{ID: id, Name: id, Kind: model.KindDataset}
		if strings.HasPrefix(id, "r_") {
			n.Kind = model.KindRecipe
			if parts := strings.SplitN(id, "_", 3); len(parts) == 3 {
				n.SubType = parts[2]
			}
		}
		nodes = append(nodes, n)
	}
	var edges []model.Edge
	for _, l := range links {
		from, to, _ := strings.Cut(l, ">")
		add(from)
		add(to)
		edges = append(edges, model.Edge{From: from, To: to})
	}
	return model.NewGraph("P", nodes, edges)
}

func schemasFor(names ...string) []dss.DatasetSchema {
	var out []dss.DatasetSchema
	for _, n := range names {
		out = append(out, dss.DatasetSchema{Name: n, Columns: []dss.Column{{Name: "ID", Type: "bigint"}}})
	}
	return out
}

func stepOf(t *testing.T, steps []TourStep, id string) TourStep {
	t.Helper()
	for _, s := range steps {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no step %q in %v", id, steps)
	return TourStep{}
}

func hasStep(steps []TourStep, id string) bool {
	for _, s := range steps {
		if s.ID == id {
			return true
		}
	}
	return false
}

// A source lights only what follows it: the example is in the middle of the
// chain, where a click lights as much upstream as downstream.
func TestTheTourSelectsTheMiddleOfTheLongestChain(t *testing.T) {
	g := tourGraph(
		"a>r_1_sync", "r_1_sync>b",
		"b>r_2_sync", "r_2_sync>c",
		"c>r_3_sync", "r_3_sync>d",
		"side>r_4_sync", "r_4_sync>end",
	)
	steps := planTour(g, nil, nil)
	if got := stepOf(t, steps, "select").Node; got != "b" {
		t.Fatalf("example = %q, want b (two upstream, four downstream; c ties and sorts after)", got)
	}
	if got := stepOf(t, steps, "lineage"); got.Node != "b" || !got.OnSelection {
		t.Fatalf("lineage step = %+v, want it on the selection, b by default", got)
	}
}

// The editor does most for SQL, so a SQL recipe outside the lineage still
// comes before a Python one inside it.
func TestTheTourOpensSQLBeforeOtherCode(t *testing.T) {
	g := tourGraph(
		"a>r_1_python", "r_1_python>b",
		"b>r_2_sync", "r_2_sync>c",
		"x>r_3_sql_query", "r_3_sql_query>y",
	)
	if got := stepOf(t, planTour(g, nil, nil), "edit").Node; got != "r_3_sql_query" {
		t.Fatalf("recipe = %q, want the SQL one", got)
	}
}

// Between two SQL recipes, the one in the lineage just lit, so the view does
// not cross the project between two steps.
func TestTheTourOpensARecipeInTheLineageItJustLit(t *testing.T) {
	g := tourGraph(
		"a>r_1_sync", "r_1_sync>b",
		"b>r_2_sync", "r_2_sync>c",
		"c>r_z_sql_query", "r_z_sql_query>d",
		"x>r_a_sql_query", "r_a_sql_query>y",
	)
	if got := stepOf(t, planTour(g, nil, nil), "edit").Node; got != "r_z_sql_query" {
		t.Fatalf("recipe = %q, want the one downstream of the example", got)
	}
}

// A visual recipe is a settings blob, not code: a project of them has nothing
// for the editor, and the step says so instead of pointing at a join.
func TestAProjectWithoutCodeSaysSoAtTheEditStep(t *testing.T) {
	g := tourGraph("a>r_1_join", "r_1_join>b")
	steps := planTour(g, nil, nil)
	edit := stepOf(t, steps, "edit")
	if edit.Node != "" || !strings.Contains(edit.Missing, "aucune recipe de code") {
		t.Fatalf("edit step = %+v, want it missing with its reason", edit)
	}
	if hasStep(steps, "editor") {
		t.Fatal("the editor step is there with nothing to open")
	}
}

// Schemas that could not be read are said, with the reading's error, at the
// step that needed them.
func TestTheColumnStepSaysWhyTheSchemasAreMissing(t *testing.T) {
	g := tourGraph("a>r_1_sql_query", "r_1_sql_query>b")
	steps := planTour(g, nil, errors.New("403 interdit"))
	col := stepOf(t, steps, "columns")
	if col.Node != "" || !strings.Contains(col.Missing, "403 interdit") {
		t.Fatalf("columns step = %+v, want the error in its reason", col)
	}
	if hasStep(steps, "columns-out") {
		t.Fatal("a way back from columns that never opened")
	}
}

// One dataset with a schema has nothing to be linked to: the column lineage
// needs a schema on both sides of a recipe.
func TestColumnsNeedASchemaOnBothSidesOfARecipe(t *testing.T) {
	g := tourGraph("a>r_1_sql_query", "r_1_sql_query>b")
	col := stepOf(t, planTour(g, schemasFor("a"), nil), "columns")
	if col.Node != "" || col.Missing == "" {
		t.Fatalf("columns step = %+v, want it missing", col)
	}
}

// The selected example is kept when it has columns to follow: the step is
// then one key, on what is already selected.
func TestTheColumnStepKeepsTheSelectedExample(t *testing.T) {
	g := tourGraph(
		"a>r_1_sync", "r_1_sync>b",
		"b>r_2_sync", "r_2_sync>c",
		"c>r_3_sync", "r_3_sync>d",
		"x>r_4_sql_query", "r_4_sql_query>y",
	)
	steps := planTour(g, schemasFor("a", "b", "x", "y"), nil)
	if got := stepOf(t, steps, "columns").Node; got != "b" {
		t.Fatalf("columns example = %q, want the selected b", got)
	}
	if !hasStep(steps, "columns-out") {
		t.Fatal("no way back from the columns")
	}
}

// An empty project has nothing to click: the steps that need an object say
// so rather than waiting for a click that cannot come.
func TestAnEmptyProjectSaysSoAtTheStepsThatNeedAnObject(t *testing.T) {
	steps := planTour(model.NewGraph("P", nil, nil), nil, nil)
	for _, id := range []string{"select", "lineage", "columns", "edit"} {
		if s := stepOf(t, steps, id); s.Missing == "" || s.Node != "" {
			t.Errorf("%s = %+v, want it missing", id, s)
		}
	}
	if got := stepOf(t, steps, "select").Missing; !strings.Contains(got, "vide") {
		t.Errorf("select says %q, want it to say the project is empty", got)
	}
}

// Without a project the tour is its first step, choosing one, and nothing is
// asked of the instance.
func TestTheTourWithoutAProjectIsItsOpeningStep(t *testing.T) {
	s := newTestServer(t, "http://127.0.0.1:1")
	rec := request(t, s, "/api/tour")
	var got TourResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(got.Steps) != 1 || got.Steps[0].ID != "open" || got.Steps[0].Await != "flow" {
		t.Fatalf("steps = %+v", got.Steps)
	}
}

// The tour is about a flow on screen; one asked for a project never read is
// refused rather than read here behind the page's back.
func TestTheTourOfAProjectNotYetReadIsRefused(t *testing.T) {
	s := newTestServer(t, "http://127.0.0.1:1")
	rec := request(t, s, "/api/tour?project=NOPE")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "pas encore lu") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}
