package layout

import (
	"strings"
	"testing"
)

// Each zone is a band of its own, in the order asked for, with every one of
// its tables inside — also when the tables of two zones share a layer.
func TestZonesAreLanesThatDoNotOverlap(t *testing.T) {
	a1, a2 := colBox("a1", false, "x", "y"), colBox("a2", false, "x")
	b1, b2 := colBox("b1", false, "x", "y", "z"), colBox("b2", true, "x")
	a1.Zone, a2.Zone, b1.Zone, b2.Zone = "za", "za", "zb", "zb"
	wires := []ColWire{
		{From: "a1", FromCol: "x", To: "b2", ToCol: "x"},
		{From: "b1", FromCol: "z", To: "a2", ToCol: "x"},
	}
	l := LayoutColumnsIn([]ColBox{a1, b1, a2, b2}, wires, 1, []string{"za", "zb"})
	if len(l.Lanes) != 2 || l.Lanes[0].ID != "za" || l.Lanes[1].ID != "zb" {
		t.Fatalf("couloirs: %+v", l.Lanes)
	}
	if l.Lanes[0].Y+l.Lanes[0].H > l.Lanes[1].Y {
		t.Errorf("les couloirs se recouvrent: %+v", l.Lanes)
	}
	for _, p := range l.Boxes {
		lane := l.Lanes[0]
		if strings.HasPrefix(p.ID, "b") {
			lane = l.Lanes[1]
		}
		if p.Y < lane.Y || p.Y+p.H > lane.Y+lane.H || p.X < lane.X || p.X+p.W > lane.X+lane.W {
			t.Errorf("%s déborde de son couloir: %+v / %+v", p.ID, p, lane)
		}
	}
	if l.Height < l.Lanes[1].Y+l.Lanes[1].H || l.Width < l.Lanes[0].W {
		t.Errorf("la taille ne couvre pas les couloirs: %vx%v", l.Width, l.Height)
	}
	if plain := LayoutColumns([]ColBox{a1, b1, a2, b2}, wires, 1); len(plain.Lanes) != 0 {
		t.Errorf("sans zones demandées, pas de couloirs: %+v", plain.Lanes)
	}
}
