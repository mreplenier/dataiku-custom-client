package ui

import (
	"testing"

	"dku/internal/dss"
	"dku/internal/model"
)

// The flow's zones come with the lineage as lanes, in the order DSS lists them,
// named and coloured as the flow shows them; the default zone has no name of
// its own and is called what the flow calls it. A project without zones sends
// none.
func TestAColumnLineageIsLaidOutInTheFlowsZones(t *testing.T) {
	graph := model.NewGraph("P", []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset, SubType: "Snowflake", Zone: "z-b"},
		{ID: "b", Name: "b", Kind: model.KindDataset, SubType: "Snowflake", Zone: model.DefaultZoneID},
	}, nil)
	l := &dss.DatasetLineage{
		Project: "P", Dataset: "a",
		Tables: []dss.LineageTable{
			{Name: "a", Columns: []dss.DatasetColumn{{Name: "x"}}},
			{Name: "b", Columns: []dss.DatasetColumn{{Name: "x"}}},
		},
		Links: []dss.TrailStep{{Recipe: "r", FromDataset: "b", FromColumn: "x", ToDataset: "a", ToColumn: "x"}},
	}

	graph.Zones = []model.Zone{
		{ID: "z-b", Name: "Reporting", Color: "#e86a8c"},
		{ID: model.DefaultZoneID},
	}
	got := layoutLineage(l, graph, 1)
	if len(got.Lanes) != 2 || got.Lanes[0].Name != "Reporting" || got.Lanes[0].Color != "#e86a8c" ||
		got.Lanes[1].Name != "Zone par défaut" {
		t.Fatalf("couloirs: %+v", got.Lanes)
	}
	if got.Lanes[0].Y+got.Lanes[0].H > got.Lanes[1].Y {
		t.Errorf("les couloirs se recouvrent: %+v", got.Lanes)
	}

	graph.Zones = nil
	if got := layoutLineage(l, graph, 1); len(got.Lanes) != 0 {
		t.Errorf("un projet sans zones n'a pas de couloirs: %+v", got.Lanes)
	}
}
