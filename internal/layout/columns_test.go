package layout

import (
	"strings"
	"testing"
)

func colBox(id string, focus bool, cols ...string) ColBox {
	b := ColBox{ID: id, Title: id, Focus: focus}
	for _, c := range cols {
		b.Columns = append(b.Columns, ColCell{Name: c, Type: "string"})
	}
	return b
}

func placed(l *ColLayout, id string) ColPlacedBox {
	for _, b := range l.Boxes {
		if b.ID == id {
			return b
		}
	}
	return ColPlacedBox{}
}

func rowNames(b ColPlacedBox) string {
	var names []string
	for _, r := range b.Rows {
		names = append(names, r.Name)
	}
	return strings.Join(names, ",")
}

// Upstream on the left, downstream on the right, the table asked about in its
// own schema's order, and every other one ordered to face it.
func TestAColumnLineageFacesTheTableAskedAbout(t *testing.T) {
	boxes := []ColBox{
		colBox("mid", true, "a", "b", "c"),
		colBox("src", false, "z_c", "y_b", "x_a"),
		colBox("out", false, "c2", "a2"),
	}
	wires := []ColWire{
		{From: "src", FromCol: "x_a", To: "mid", ToCol: "a"},
		{From: "src", FromCol: "y_b", To: "mid", ToCol: "b"},
		{From: "src", FromCol: "z_c", To: "mid", ToCol: "c"},
		{From: "mid", FromCol: "a", To: "out", ToCol: "a2"},
		{From: "mid", FromCol: "c", To: "out", ToCol: "c2"},
	}
	l := LayoutColumns(boxes, wires, 1)
	src, mid, out := placed(l, "src"), placed(l, "mid"), placed(l, "out")
	if !(src.X+src.W < mid.X && mid.X+mid.W < out.X) {
		t.Fatalf("pas de gauche à droite: src %v, mid %v, out %v", src.X, mid.X, out.X)
	}
	if got := rowNames(mid); got != "a,b,c" {
		t.Errorf("la table demandée a changé d'ordre: %s", got)
	}
	if got := rowNames(src); got != "x_a,y_b,z_c" {
		t.Errorf("l'amont ne fait pas face: %s", got)
	}
	if got := rowNames(out); got != "a2,c2" {
		t.Errorf("l'aval ne fait pas face: %s", got)
	}
	// Each wire leaves the right edge of its row and enters the left edge of
	// the other.
	w := l.Wires[0]
	if w.X1 != src.X+src.W || w.Y1 != src.Rows[0].Y || w.X2 != mid.X || w.Y2 != mid.Rows[0].Y {
		t.Errorf("fil mal posé: %+v", w)
	}
}

// Two tables of one layer never overlap, and a header is a flow card's height.
func TestColumnTablesOfOneLayerDoNotOverlap(t *testing.T) {
	boxes := []ColBox{colBox("mid", true, "a", "b")}
	var wires []ColWire
	for _, id := range []string{"s1", "s2", "s3"} {
		boxes = append(boxes, colBox(id, false, "a", "b", "c", "d"))
		wires = append(wires, ColWire{From: id, FromCol: "a", To: "mid", ToCol: "a"})
	}
	l := LayoutColumns(boxes, wires, 1)
	var layer []ColPlacedBox
	for _, b := range l.Boxes {
		if b.Layer == 0 {
			layer = append(layer, b)
		}
	}
	if len(layer) != 3 {
		t.Fatalf("%d tables en amont, attendait 3", len(layer))
	}
	for i := range layer {
		for j := range layer {
			a, b := layer[i], layer[j]
			if i != j && a.Y < b.Y && a.Y+a.H+colGap > b.Y+0.001 {
				t.Errorf("%s et %s se chevauchent", a.ID, b.ID)
			}
		}
	}
	if mid := placed(l, "mid"); mid.Rows[0].Y-mid.Y != colHeader+colRow/2 {
		t.Errorf("la première ligne n'est pas sous un en-tête de carte")
	}
}

// A wire to a box the layout was not given keeps its place in the list, so
// that the caller can still match wires to links by index.
func TestAWireToNoBoxKeepsItsPlace(t *testing.T) {
	boxes := []ColBox{colBox("mid", true, "a", "b"), colBox("up", false, "a")}
	l := LayoutColumns(boxes, []ColWire{
		{From: "mid", FromCol: "a", To: "compute_x"},
		{From: "up", FromCol: "a", To: "mid", ToCol: "a"},
	}, 1)
	if len(l.Wires) != 2 || l.Wires[0] != (ColPlacedWire{}) || l.Wires[1].X2 != placed(l, "mid").X {
		t.Errorf("fils = %+v", l.Wires)
	}
}
