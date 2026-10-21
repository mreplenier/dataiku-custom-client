package ui

import (
	"testing"

	"dku/internal/dss"
	"dku/internal/model"
)

// A recipe that could not be read is a box of its own, wired to every column
// that runs into it, and counted once; a column born in its recipe is said on
// its row and not counted as an impasse.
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

	var stop *LineageBox
	for i := range got.Boxes {
		if got.Boxes[i].Kind == "stop" {
			stop = &got.Boxes[i]
		}
	}
	if stop == nil || stop.ID != "compute_py" || stop.Sub != "Python · non lu" {
		t.Fatalf("pas de boîte pour la recipe illisible: %+v", got.Boxes)
	}
	var cut int
	for _, link := range got.Links {
		if link.Stop {
			cut++
			if link.To != "compute_py" || link.X2 != stop.X {
				t.Errorf("fil d'impasse mal posé: %+v", link)
			}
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
