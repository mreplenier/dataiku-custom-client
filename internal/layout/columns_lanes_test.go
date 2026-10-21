package layout

import "testing"

// A lane is a run of columns of its own: a table of the second lane stands
// right of every table of the first, whatever its layer, and the layers a lane
// does not use leave no empty column in it.
func TestColumnLanesAreRunsOfColumns(t *testing.T) {
	boxes := []ColBox{
		{ID: "src", Columns: []ColCell{{Name: "a"}}, Lane: 1},
		{ID: "stg", Columns: []ColCell{{Name: "a"}}, Lane: 2},
		{ID: "mid", Columns: []ColCell{{Name: "a"}}, Lane: 2},
		{ID: "late_src", Columns: []ColCell{{Name: "b"}}, Lane: 1},
		{ID: "out", Columns: []ColCell{{Name: "a"}, {Name: "b"}}, Lane: 2, Focus: true},
	}
	wires := []ColWire{
		{From: "src", FromCol: "a", To: "stg", ToCol: "a"},
		{From: "stg", FromCol: "a", To: "mid", ToCol: "a"},
		{From: "mid", FromCol: "a", To: "out", ToCol: "a"},
		{From: "late_src", FromCol: "b", To: "out", ToCol: "b"},
	}
	got := LayoutColumns(boxes, wires, 1)
	at := map[string]ColPlacedBox{}
	for _, b := range got.Boxes {
		at[b.ID] = b
	}
	// late_src feeds the last layer, but it is a source of the first lane.
	if at["late_src"].X >= at["stg"].X {
		t.Errorf("late_src at x=%v should stand left of stg at x=%v", at["late_src"].X, at["stg"].X)
	}
	// Its layers 0 and 2 keep their order and close up: the next column, at
	// the usual gap, and not one further on.
	if gap := at["late_src"].X - (at["src"].X + at["src"].W); gap != colLayerGap {
		t.Errorf("late_src %v after src, want the gap between two columns, %v", gap, colLayerGap)
	}
	if len(got.Lanes) != 2 {
		t.Fatalf("want 2 lanes, got %+v", got.Lanes)
	}
	l1, l2 := got.Lanes[0], got.Lanes[1]
	if l1.Tables != 2 || l2.Tables != 3 {
		t.Errorf("tables per lane: %d and %d, want 2 and 3", l1.Tables, l2.Tables)
	}
	if l2.X-(l1.X+l1.W) < colLaneGap-1 {
		t.Errorf("lanes %v apart, want at least %v", l2.X-(l1.X+l1.W), colLaneGap)
	}
	// The headers have a band of their own above every table.
	for _, b := range got.Boxes {
		if b.Y < colLaneHead-0.01 {
			t.Errorf("%s at y=%v, in the headers' band", b.ID, b.Y)
		}
	}
	// The layer the wave goes by is the lineage's, not the column's.
	if at["late_src"].Layer != 2 {
		t.Errorf("late_src keeps layer 2 for the wave, got %d", at["late_src"].Layer)
	}
}

// Without lanes nothing moves: no band, no lanes, a column per layer.
func TestColumnLayoutWithoutLanesIsUnchanged(t *testing.T) {
	boxes := []ColBox{{ID: "a", Columns: []ColCell{{Name: "x"}}}, {ID: "b", Columns: []ColCell{{Name: "x"}}}}
	got := LayoutColumns(boxes, []ColWire{{From: "a", FromCol: "x", To: "b", ToCol: "x"}}, 1)
	if len(got.Lanes) != 0 {
		t.Errorf("lanes without lanes: %+v", got.Lanes)
	}
	for _, b := range got.Boxes {
		if b.Y != 0 {
			t.Errorf("%s at y=%v, want 0", b.ID, b.Y)
		}
	}
}
