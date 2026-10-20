package layout

import (
	"fmt"
	"testing"
)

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

// A lane's header is written at a size that does not follow the zoom, so a
// lane narrower than its name cuts it off. Every lane stands at least as wide
// as the longest header asks for — the lanes of short names too, so that the
// headers stand at one pitch — and a project whose names are short is left as
// it was.
func TestEveryLaneIsAsWideAsTheLongestHeader(t *testing.T) {
	ids := []string{"SRC_A", "STG_A"}
	links := [][2]string{{"SRC_A", "STG_A"}}
	colours := map[string]string{"SRC_A": "#aa00aa", "STG_A": "#eecc00"}
	prev := "STG_A"
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("EXP_%d", i)
		ids = append(ids, id)
		links = append(links, [2]string{prev, id})
		colours[id] = "#00aa00"
		prev = id
	}
	run := func(names map[string]string) Result {
		g := zoneChains(ids, links)
		for i := range g.Zones {
			g.Zones[i].Color = colours[g.Zones[i].ID]
		}
		return Compute(g, Options{LaneNames: names})
	}
	pitches := func(r Result) []float64 {
		if len(r.Lanes) != 3 {
			t.Fatalf("want 3 lanes, got %d: %+v", len(r.Lanes), r.Lanes)
		}
		return []float64{r.Lanes[1].X - r.Lanes[0].X, r.Lanes[2].X - r.Lanes[1].X}
	}

	plain := run(nil)
	named := run(map[string]string{"#eecc00": "Rolling history"})
	before, after := pitches(plain), pitches(named)

	need := laneHeaderPx(&laneGroup{color: "#eecc00", index: 1, zones: []*zoneGroup{{name: "STG_A"}}},
		map[string]string{"#eecc00": "Rolling history"})
	// Asked for at the zoom the fit gives the width it ends up with; the width
	// moves a little as the pitch is found, hence the margin.
	want := 0.8 * need * named.Width / laneRefView
	for i, p := range after {
		if p < want {
			t.Errorf("lane %d stands %.0f before the next, want at least %.0f for a %.0f px header", i, p, want, need)
		}
	}
	if after[0] <= before[0] || after[1] <= before[1] {
		t.Errorf("the pitch is %v with the long name and %v without: the other lane did not widen with it", after, before)
	}
	// The last lane's header has no next one to run on to: its width is all it has.
	if last := named.Lanes[2]; last.W < want {
		t.Errorf("the last lane is %.0f wide, want at least %.0f", last.W, want)
	}
}

// A subflow keeps the lanes of the project it was cut from. Three zones of
// three colours make no lanes alone, and a single zone none at all; laid out
// under the project's lanes they keep their order, their names and their
// numbers, so the header still says which kind of zone the path is in.
func TestASubflowKeepsTheLanesOfItsProject(t *testing.T) {
	frame := []Lane{
		{Color: "#aa00aa", Name: "SRC", Index: 0},
		{Color: "#00aa00", Index: 1},
		{Color: "#eecc00", Name: "STG", Index: 2},
	}
	colours := map[string]string{"SRC_A": "#aa00aa", "BASE_B": "#00AA00", "STG_A": "#eecc00"}
	cut := func(ids ...string) Result {
		g := zoneChains(ids, nil)
		for i := range g.Zones {
			g.Zones[i].Color = colours[g.Zones[i].ID]
		}
		return Compute(g, Options{LaneFrame: frame})
	}

	r := cut("STG_A", "BASE_B")
	if len(r.Lanes) != 2 {
		t.Fatalf("two zones of two colours under a frame: want 2 lanes, got %+v", r.Lanes)
	}
	if r.Lanes[0].Index != 1 || r.Lanes[1].Index != 2 || r.Lanes[1].Name != "STG" {
		t.Errorf("the lanes lost their place or their name: %+v", r.Lanes)
	}
	// BASE_B alone shares a word with itself, which the project's lane, of other
	// names, does not: the header must not claim it.
	if r.Lanes[0].Name != "" {
		t.Errorf("the lane was named %q from a subset, the project's lane has no name", r.Lanes[0].Name)
	}
	if r.Lanes[0].X >= r.Lanes[1].X {
		t.Errorf("the project's order was not kept: %+v", r.Lanes)
	}

	one := cut("STG_A")
	if len(one.Lanes) != 1 || one.Lanes[0].Index != 2 || one.Lanes[0].Zones != 1 {
		t.Errorf("a single zone should keep its lane: %+v", one.Lanes)
	}
	for _, z := range one.Zones {
		if z.Y < one.Lanes[0].Y+DefaultOptions().LaneHead {
			t.Errorf("%s at y=%.0f reaches into the header's band", z.ID, z.Y)
		}
	}

	// Without a frame nothing changes: the same zones make no lane.
	g := zoneChains([]string{"STG_A", "BASE_B"}, nil)
	for i := range g.Zones {
		g.Zones[i].Color = colours[g.Zones[i].ID]
	}
	if r := Compute(g, Options{}); len(r.Lanes) != 0 {
		t.Errorf("no frame, no shared colour: got lanes %+v", r.Lanes)
	}
}
