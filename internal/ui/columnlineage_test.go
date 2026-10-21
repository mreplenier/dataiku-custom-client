package ui

import (
	"testing"

	"dku/internal/dss"
	"dku/internal/layout"
	"dku/internal/model"
)

// A recipe that could not be read is no box of its own: every column that runs
// into it gets a stub out of its row, amber and labelled with the recipe, and
// the recipe is counted once; a column born in its recipe is said on its row
// and not counted as an impasse.
func TestAColumnLineageDrawsWhereItStopped(t *testing.T) {
	graph := model.NewGraph("P", []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset, SubType: "Snowflake"},
		{ID: "b", Name: "b", Kind: model.KindDataset, SubType: "Snowflake"},
		{ID: "compute_a", Name: "compute_a", Kind: model.KindRecipe, SubType: "sql_query"},
		{ID: "compute_py", Name: "compute_py", Kind: model.KindRecipe, SubType: "python"},
	}, nil)
	l := &dss.DatasetLineage{
		Project: "P", Dataset: "a",
		Tables: []dss.LineageTable{
			{Name: "a", Columns: []dss.DatasetColumn{{Name: "x", Type: "bigint"}, {Name: "y"}, {Name: "d"}}},
			{Name: "b", Columns: []dss.DatasetColumn{{Name: "x"}}},
		},
		Links: []dss.TrailStep{{Recipe: "compute_a", FromDataset: "b", FromColumn: "x", ToDataset: "a", ToColumn: "x"}},
		Lost: []dss.LineageEnd{
			{LostEnd: dss.LostEnd{Dataset: "a", Column: "x", Recipe: "compute_py", Reason: "pas du SQL"}, Side: "down", Stop: true},
			{LostEnd: dss.LostEnd{Dataset: "a", Column: "y", Recipe: "compute_py", Reason: "pas du SQL"}, Side: "down", Stop: true},
			{LostEnd: dss.LostEnd{Dataset: "a", Column: "d", Recipe: "compute_a", Reason: "née ici", Origin: true}, Side: "up"},
		},
		Stops: []dss.LineageStop{{Recipe: "compute_py", Type: "python", Side: "down", Reason: "pas du SQL"}},
	}
	got := layoutLineage(l, graph, 1)

	for _, b := range got.Boxes {
		if b.ID == "compute_py" {
			t.Fatalf("la recipe illisible a une boîte: %+v", b)
		}
	}
	if len(got.Stops) != 1 || got.Stops[0].Label != "Python · non lu" || got.Stops[0].Columns != 2 || got.Stops[0].Table != "a" {
		t.Fatalf("recipe illisible = %+v", got.Stops)
	}
	a := got.Boxes[0]
	var cut int
	for _, link := range got.Links {
		if !link.Stop {
			continue
		}
		cut++
		var y float64
		for _, r := range a.Rows {
			if r.Name == link.FromCol {
				y = r.Y
			}
		}
		if link.Label != "Python · non lu" || link.X1 != a.X+a.W || link.X2 <= link.X1 || link.Y1 != y || link.Y2 != y {
			t.Errorf("fil d'impasse mal posé: %+v", link)
		}
	}
	if cut != 2 {
		t.Errorf("%d fils vers l'impasse, attendait 2", cut)
	}
	if got.Boxes[0].ID != "a" || len(got.Boxes[0].Ends["d"]) != 1 {
		t.Errorf("la colonne née dans sa recipe n'est pas dite sur sa ligne: %+v", got.Boxes[0].Ends)
	}
	if got.Summary != "2 tables · 1 lien · 1 impasse" {
		t.Errorf("résumé = %q", got.Summary)
	}
}

// The tables stand in the flow's lanes: a lane per colour their zones have,
// named and counted as the flow's header says it, and a table of another
// project in none. Each card names its own zone.
func TestAColumnLineageStandsInTheFlowsLanes(t *testing.T) {
	graph := model.NewGraph("P", []model.Node{
		{ID: "src_a", Name: "src_a", Kind: model.KindDataset},
		{ID: "src_b", Name: "src_b", Kind: model.KindDataset},
		{ID: "out", Name: "out", Kind: model.KindDataset},
		{ID: "other", Name: "other", Kind: model.KindDataset, ForeignProject: "Q"},
		{ID: "r1", Name: "r1", Kind: model.KindRecipe},
		{ID: "r2", Name: "r2", Kind: model.KindRecipe},
	}, []model.Edge{{From: "src_a", To: "r1"}, {From: "r1", To: "out"}, {From: "src_b", To: "r2"}, {From: "r2", To: "out"}})
	graph.AttachZones([]model.Zone{
		{ID: "z1", Name: "SRC_ONE", Color: "#2ab1ac"},
		{ID: "z2", Name: "SRC_TWO", Color: "#2AB1AC"},
		{ID: "z3", Name: "MART", Color: "#9e7cf2"},
	}, map[string]string{"src_a": "z1", "r1": "z1", "src_b": "z2", "r2": "z2", "out": "z3"})
	lanes := []layout.Lane{{Color: "#2ab1ac", Name: "SRC", Index: 0}, {Color: "#9e7cf2", Index: 1}}
	l := &dss.DatasetLineage{
		Project: "P", Dataset: "out",
		Tables: []dss.LineageTable{
			{Name: "out", Columns: []dss.DatasetColumn{{Name: "x"}, {Name: "y"}, {Name: "z"}}},
			{Name: "src_a", Columns: []dss.DatasetColumn{{Name: "x"}}},
			{Name: "src_b", Columns: []dss.DatasetColumn{{Name: "y"}}},
			{Name: "other", Columns: []dss.DatasetColumn{{Name: "z"}}},
		},
		Links: []dss.TrailStep{
			{Recipe: "r1", FromDataset: "src_a", FromColumn: "x", ToDataset: "out", ToColumn: "x"},
			{Recipe: "r2", FromDataset: "src_b", FromColumn: "y", ToDataset: "out", ToColumn: "y"},
			{Recipe: "r2", FromDataset: "other", FromColumn: "z", ToDataset: "out", ToColumn: "z"},
		},
	}
	got := layoutLineage(l, graph, 1, lanes...)
	if len(got.Lanes) != 2 {
		t.Fatalf("%d lanes, attendait 2: %+v", len(got.Lanes), got.Lanes)
	}
	if a := got.Lanes[0]; a.Name != "SRC" || a.Tables != 2 || a.Color != "#2ab1ac" {
		t.Errorf("premier lane = %+v", a)
	}
	if b := got.Lanes[1]; b.Index != 1 || b.Tables != 1 {
		t.Errorf("second lane = %+v", b)
	}
	at := map[string]LineageBox{}
	for _, b := range got.Boxes {
		at[b.ID] = b
	}
	if at["src_a"].X >= got.Lanes[1].X || at["out"].X < got.Lanes[1].X {
		t.Errorf("tables hors de leur lane: src_a x=%v, out x=%v, second lane x=%v", at["src_a"].X, at["out"].X, got.Lanes[1].X)
	}
	if at["src_a"].Sub != "SRC_ONE" || at["out"].Sub != "MART" || at["other"].Sub != "" {
		t.Errorf("zones des cartes: src_a=%q out=%q other=%q", at["src_a"].Sub, at["out"].Sub, at["other"].Sub)
	}
	if at["other"].X >= got.Lanes[0].X {
		t.Errorf("la table d'un autre projet devrait précéder les lanes: x=%v", at["other"].X)
	}
}

// A link by name reaches the page as one, and the count says how many of the
// links are only that.
func TestAColumnLineageCountsItsLinksByName(t *testing.T) {
	graph := model.NewGraph("P", []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset},
		{ID: "b", Name: "b", Kind: model.KindDataset},
		{ID: "compute_py", Name: "compute_py", Kind: model.KindRecipe, SubType: "python"},
	}, nil)
	l := &dss.DatasetLineage{
		Project: "P", Dataset: "a",
		Tables: []dss.LineageTable{
			{Name: "a", Columns: []dss.DatasetColumn{{Name: "x"}, {Name: "y"}}},
			{Name: "b", Columns: []dss.DatasetColumn{{Name: "x"}, {Name: "y"}}},
		},
		Links: []dss.TrailStep{
			{Recipe: "compute_py", FromDataset: "b", FromColumn: "x", ToDataset: "a", ToColumn: "x", ByName: true, Note: "≈ relié par le nom"},
			{Recipe: "compute_py", FromDataset: "b", FromColumn: "y", ToDataset: "a", ToColumn: "y"},
		},
	}
	got := layoutLineage(l, graph, 1)
	if !got.Links[0].ByName || got.Links[1].ByName {
		t.Errorf("liens = %+v", got.Links)
	}
	if got.Summary != "2 tables · 2 liens dont ≈ 1 par le nom" {
		t.Errorf("résumé = %q", got.Summary)
	}
}

// A table with no lineage at all still sends a list of links, empty.
func TestAColumnLineageWithoutLinksSendsAnEmptyList(t *testing.T) {
	graph := model.NewGraph("P", []model.Node{{ID: "a", Name: "a", Kind: model.KindDataset}}, nil)
	l := &dss.DatasetLineage{Project: "P", Dataset: "a", Tables: []dss.LineageTable{{Name: "a", Columns: []dss.DatasetColumn{{Name: "x"}}}}}
	if got := layoutLineage(l, graph, 1); got.Links == nil {
		t.Error("links = null : la page ne sait pas parcourir ça")
	}
}
