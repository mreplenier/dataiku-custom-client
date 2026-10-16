package layout

import (
	"fmt"
	"math"
	"testing"

	"dku/internal/model"
)

// warehouse is the shape a data warehouse gives its zones: a referential read
// by every core zone, staging zones each feeding one or two of them, and a mart
// reading the core column and, past it, the referential.
func warehouse() *model.Graph {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	var zones []model.Zone
	zone := func(id string) {
		zones = append(zones, model.Zone{ID: id, Name: id})
		for _, s := range []string{"_in", "_r", "_out"} {
			kind := model.KindDataset
			if s == "_r" {
				kind = model.KindRecipe
			}
			nodes = append(nodes, model.Node{ID: id + s, Name: id + s, Kind: kind})
			byRef[id+s] = id
		}
		edges = append(edges, model.Edge{From: id + "_in", To: id + "_r"}, model.Edge{From: id + "_r", To: id + "_out"})
	}
	feeds := func(from, to string) {
		edges = append(edges, model.Edge{From: from + "_out", To: to + "_r"})
	}
	for _, z := range []string{"ref", "stg_a", "stg_b", "core_1", "core_2", "core_3", "core_4", "mart"} {
		zone(z)
	}
	for i := 1; i <= 4; i++ {
		feeds("ref", fmt.Sprintf("core_%d", i))
	}
	feeds("stg_a", "core_1")
	feeds("stg_b", "core_3")
	feeds("core_1", "mart")
	feeds("core_2", "mart")
	feeds("core_4", "mart")
	feeds("ref", "mart")

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)
	return g
}

// Everything leaving a zone runs out of it as one stroke before opening into
// its branches: the links share their first stretch.
func TestLinksLeavingAZoneShareTheirFirstStretch(t *testing.T) {
	r := Compute(warehouse(), Options{})
	var first []Point
	n := 0
	for _, l := range r.ZoneLinks {
		if l.From != "ref" {
			continue
		}
		n++
		if first == nil {
			first = l.Points[:2]
			continue
		}
		if l.Points[0] != first[0] || l.Points[1] != first[1] {
			t.Errorf("ref→%s leaves by %v, the others by %v", l.To, l.Points[:2], first)
		}
	}
	if n < 2 {
		t.Fatalf("want several links leaving ref, got %d", n)
	}
	if first[1].Y != first[0].Y || first[1].X-first[0].X < 1 {
		t.Errorf("the shared stretch out of ref is not a level run: %v", first)
	}
}

// Everything reaching a zone gathers into one stroke before entering it.
func TestLinksReachingAZoneShareTheirLastStretch(t *testing.T) {
	r := Compute(warehouse(), Options{})
	var last []Point
	n := 0
	for _, l := range r.ZoneLinks {
		if l.To != "mart" {
			continue
		}
		n++
		tail := l.Points[len(l.Points)-2:]
		if last == nil {
			last = tail
			continue
		}
		if tail[0] != last[0] || tail[1] != last[1] {
			t.Errorf("%s→mart arrives by %v, the others by %v", l.From, tail, last)
		}
	}
	if n < 2 {
		t.Fatalf("want several links reaching mart, got %d", n)
	}
}

// Every link arrives on a level stretch, which is what its arrowhead lies on,
// and goes one way along the columns, never doubling back on itself.
func TestALinkArrivesLevelAndNeverDoublesBack(t *testing.T) {
	r := Compute(warehouse(), Options{})
	for _, l := range r.ZoneLinks {
		n := len(l.Points)
		if math.Abs(l.Points[n-1].Y-l.Points[n-2].Y) > 1e-6 || math.Abs(l.Points[n-1].X-l.Points[n-2].X) < 1 {
			t.Errorf("%s→%s does not arrive on a level stretch: %v", l.From, l.To, l.Points[n-2:])
		}
		dir := math.Copysign(1, l.Points[n-1].X-l.Points[0].X)
		for i := 1; i < n; i++ {
			if (l.Points[i].X-l.Points[i-1].X)*dir < -1e-6 {
				t.Errorf("%s→%s turns back between %v and %v", l.From, l.To, l.Points[i-1], l.Points[i])
			}
		}
	}
}

// A link skipping a column crosses it level, between two boxes.
func TestASkippingLinkPassesBetweenBoxes(t *testing.T) {
	r := Compute(warehouse(), Options{})
	for _, l := range r.ZoneLinks {
		if l.From != "ref" || l.To != "mart" {
			continue
		}
		for i := 1; i < len(l.Points)-1; i++ {
			p := l.Points[i]
			for _, z := range r.Zones {
				if p.X > z.X && p.X < z.X+z.W && p.Y > z.Y && p.Y < z.Y+z.H {
					t.Errorf("ref→mart passes through %s at (%.0f,%.0f)", z.ID, p.X, p.Y)
				}
			}
		}
		return
	}
	t.Fatal("no ref→mart link to check")
}
