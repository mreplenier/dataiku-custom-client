package layout

import (
	"fmt"
	"math"
	"testing"
)

// A table read whole by the next one, and so on: the wires between them run
// straight across, whatever pulls on the chain's two ends. A barycentre taken
// over both sides makes such a chain a ramp from one end to the other, a step
// down or up at every table.
func TestAChainOfTablesRunsStraight(t *testing.T) {
	cols := func(p string, n int) []string {
		var out []string
		for i := 0; i < n; i++ {
			out = append(out, fmt.Sprintf("%s%d", p, i))
		}
		return out
	}
	boxes := []ColBox{
		colBox("big", false, cols("b", 12)...),
		colBox("s", false, cols("k", 4)...),
		colBox("c1", false, cols("k", 4)...),
		colBox("c2", false, cols("k", 4)...),
		colBox("c3", false, cols("k", 4)...),
		colBox("f", true, append(cols("k", 4), cols("e", 6)...)...),
		colBox("x1", false, cols("e", 6)...),
		colBox("x2", false, cols("e", 6)...),
	}
	var wires []ColWire
	link := func(from, to string, names []string) {
		for _, c := range names {
			wires = append(wires, ColWire{From: from, FromCol: c, To: to, ToCol: c})
		}
	}
	// The chain's first table hangs under a tall one it is also fed by, and the
	// last one meets a focus pulled up by a second branch.
	link("big", "c1", cols("b", 12)[8:])
	link("s", "c1", cols("k", 4))
	link("c1", "c2", cols("k", 4))
	link("c2", "c3", cols("k", 4))
	link("c3", "f", cols("k", 4))
	link("x1", "x2", cols("e", 6))
	link("x2", "f", cols("e", 6))
	l := LayoutColumns(boxes, wires, 1)
	for _, p := range [][2]string{{"c1", "c2"}, {"c2", "c3"}} {
		a, b := placed(l, p[0]), placed(l, p[1])
		if d := math.Abs(a.Y - b.Y); d > 0.5 {
			t.Errorf("%s → %s : une marche de %.0f entre deux tables qui se lisent ligne à ligne", p[0], p[1], d)
		}
	}
}
