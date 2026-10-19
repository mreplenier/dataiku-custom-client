package layout

import "testing"

// The zones of one colour stand in one run of columns, whatever their depth in
// the zone graph: a staging zone fed straight from a source stands with the
// other staging zones, after the base tables, not beside them.
func TestZonesOfOneColourShareALane(t *testing.T) {
	g := zoneChains([]string{"SRC_A", "SRC_B", "STG_A", "BASE_B", "STG_B"}, [][2]string{
		{"SRC_A", "STG_A"}, {"SRC_B", "BASE_B"}, {"BASE_B", "STG_B"},
	})
	colours := map[string]string{
		"SRC_A": "#aa00aa", "SRC_B": "#AA00AA",
		"STG_A": "#eecc00", "STG_B": "#eecc00",
		"BASE_B": "#00aa00",
	}
	for i := range g.Zones {
		g.Zones[i].Color = colours[g.Zones[i].ID]
	}
	r := Compute(g, Options{})
	b := zoneBoxes(r)
	if b["STG_A"].X != b["STG_B"].X {
		t.Errorf("the two staging zones stand at x=%.0f and x=%.0f, not in one column", b["STG_A"].X, b["STG_B"].X)
	}
	if b["STG_A"].X <= b["BASE_B"].X {
		t.Errorf("staging at x=%.0f is not after the base lane at x=%.0f", b["STG_A"].X, b["BASE_B"].X)
	}
	if len(r.Lanes) != 3 {
		t.Fatalf("want 3 lanes, got %d: %+v", len(r.Lanes), r.Lanes)
	}
	want := []struct {
		name  string
		zones int
	}{{"SRC", 2}, {"BASE", 1}, {"STG", 2}}
	for i, l := range r.Lanes {
		if l.Name != want[i].name || l.Zones != want[i].zones {
			t.Errorf("lane %d is %q with %d zones, want %q with %d", i, l.Name, l.Zones, want[i].name, want[i].zones)
		}
	}
	// Lanes stand further apart than the columns inside one.
	o := DefaultOptions()
	src := r.Lanes[0]
	if gap := r.Lanes[1].X - (src.X + src.W); gap < o.ZoneGapX+o.LaneGapX {
		t.Errorf("the SRC and BASE lanes are %.0f apart, want at least %.0f", gap, o.ZoneGapX+o.LaneGapX)
	}
	// The headers have a band of their own above every box.
	for _, z := range r.Zones {
		if z.Y < r.Lanes[0].Y+DefaultOptions().LaneHead {
			t.Errorf("%s at y=%.0f reaches into the headers' band", z.ID, z.Y)
		}
	}
	assertNoOverlap(t, r.Zones)
}

// A colour per zone, or the same colour everywhere, does not sort the zones
// into kinds: no lanes, and the columns are the zone graph's ranks.
func TestColoursThatSortNothingMakeNoLanes(t *testing.T) {
	for _, same := range []bool{true, false} {
		g := zoneChains([]string{"a", "b", "c"}, [][2]string{{"a", "b"}, {"b", "c"}})
		for i := range g.Zones {
			g.Zones[i].Color = "#123456"
			if !same {
				g.Zones[i].Color = []string{"#111111", "#222222", "#333333"}[i]
			}
		}
		if r := Compute(g, Options{}); r.Lanes != nil {
			t.Errorf("same colour=%v: got lanes %+v", same, r.Lanes)
		}
	}
}
