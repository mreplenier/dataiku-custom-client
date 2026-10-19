package layout

import (
	"testing"

	"dku/internal/model"
)

// Two sources feed two entities, which feed a chain of two summaries. The
// overview gives each colour its run of columns, in the order the project
// runs in, and lays the summaries' chain out left to right inside its lane.
func TestZoneMapGroupsZonesIntoLanesByColour(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	zoneOf := map[string]string{}
	add := func(id, kind, zone string) {
		k := model.KindDataset
		if kind == "r" {
			k = model.KindRecipe
		}
		nodes = append(nodes, model.Node{ID: id, Name: id, Kind: k, Zone: zone})
		zoneOf[id] = zone
	}
	link := func(from, to string) { edges = append(edges, model.Edge{From: from, To: to}) }
	add("s1", "d", "src1")
	add("s2", "d", "src2")
	for _, e := range []string{"e1", "e2"} {
		add("r_"+e, "r", e)
		add(e, "d", e)
		link("r_"+e, e)
	}
	link("s1", "r_e1")
	link("s2", "r_e1")
	link("s2", "r_e2")
	add("r_y1", "r", "y1")
	add("y1", "d", "y1")
	link("e1", "r_y1")
	link("e2", "r_y1")
	link("r_y1", "y1")
	add("r_y2", "r", "y2")
	add("y2", "d", "y2")
	link("y1", "r_y2")
	link("r_y2", "y2")

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{
		{ID: "y2", Name: "Y2", Color: "#e08a1e"},
		{ID: "e1", Name: "E1", Color: "#4c6fd8"},
		{ID: "src1", Name: "S1", Color: "#b05cc8"},
		{ID: "y1", Name: "Y1", Color: "#E08A1E"},
		{ID: "e2", Name: "E2", Color: "#4c6fd8"},
		{ID: "src2", Name: "S2", Color: "#b05cc8"},
	}, zoneOf)

	m := Compute(g, Options{}).ZoneMap
	if m == nil {
		t.Fatal("no overview for a zoned project")
	}
	if len(m.Lanes) != 3 {
		t.Fatalf("want 3 lanes, one per colour (case aside), got %d", len(m.Lanes))
	}
	at := map[string]MapZone{}
	for _, z := range m.Zones {
		at[z.ID] = z
	}
	for want, ids := range [][]string{{"src1", "src2"}, {"e1", "e2"}, {"y1", "y2"}} {
		for _, id := range ids {
			if at[id].Lane != want {
				t.Errorf("zone %s in lane %d, want %d", id, at[id].Lane, want)
			}
		}
	}
	for i := 1; i < len(m.Lanes); i++ {
		a, b := m.Lanes[i-1], m.Lanes[i]
		if a.X+a.W >= b.X {
			t.Errorf("lane %d ends at %.0f, past where lane %d starts (%.0f)", i-1, a.X+a.W, i, b.X)
		}
	}
	if at["y1"].X+at["y1"].W >= at["y2"].X {
		t.Errorf("the chain inside a lane should run left to right: y1 ends at %.0f, y2 starts at %.0f",
			at["y1"].X+at["y1"].W, at["y2"].X)
	}
	if at["src1"].X != at["src2"].X || at["e1"].X != at["e2"].X {
		t.Error("zones of one lane with nothing between them should share a column")
	}
	if len(m.Links) != 6 {
		t.Errorf("want one link per pair of zones exchanging data (6), got %d", len(m.Links))
	}
}
