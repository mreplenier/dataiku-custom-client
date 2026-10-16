package layout

import (
	"fmt"
	"sort"
	"testing"

	"dku/internal/model"
)

// warehouse is the shape a data warehouse gives its zones: a referential read
// by every core zone, staging zones each feeding one or two of them, and a mart
// reading the referential directly, past the core column. weight multiplies the
// dependencies between ref and core_1, to tell a heavy link from a light one.
func warehouse(weight int) *model.Graph {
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
	for i := 1; i < weight; i++ {
		id := fmt.Sprintf("ref_extra_%d", i)
		nodes = append(nodes, model.Node{ID: id, Name: id, Kind: model.KindDataset})
		byRef[id] = "ref"
		edges = append(edges, model.Edge{From: id, To: "core_1_r"})
	}
	feeds("stg_a", "core_1")
	feeds("stg_a", "core_2")
	feeds("stg_b", "core_3")
	feeds("stg_b", "core_4")
	feeds("core_1", "mart")
	feeds("core_4", "mart")
	feeds("ref", "mart")

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)
	return g
}

// The ribbons on one side of a box lie side by side: two drawn over each other
// would read as one.
func TestRibbonsOnASideDoNotOverlap(t *testing.T) {
	r := Compute(warehouse(1), Options{})
	type end struct{ lo, hi float64 }
	sides := map[string][]end{}
	add := func(zone string, p Point, w float64) {
		key := fmt.Sprintf("%s@%.3f", zone, p.X)
		sides[key] = append(sides[key], end{p.Y - w/2, p.Y + w/2})
	}
	for _, l := range r.ZoneLinks {
		add(l.From, l.Points[0], l.Width)
		add(l.To, l.Points[len(l.Points)-1], l.Width)
	}
	for key, ends := range sides {
		sort.Slice(ends, func(i, j int) bool { return ends[i].lo < ends[j].lo })
		for i := 1; i < len(ends); i++ {
			if ends[i].lo < ends[i-1].hi-1e-6 {
				t.Errorf("%s: ribbons overlap, [%.0f,%.0f] and [%.0f,%.0f]", key, ends[i-1].lo, ends[i-1].hi, ends[i].lo, ends[i].hi)
			}
		}
	}
}

// A ribbon is as thick as what it carries.
func TestARibbonGrowsWithWhatItCarries(t *testing.T) {
	r := Compute(warehouse(9), Options{})
	var heavy, light float64
	for _, l := range r.ZoneLinks {
		if l.From == "ref" && l.To == "core_1" {
			heavy = l.Width
		}
		if l.From == "ref" && l.To == "core_2" {
			light = l.Width
		}
	}
	if light <= 0 || heavy < 2.5*light {
		t.Errorf("a link carrying nine is %.1f wide and one carrying one %.1f: want the first about three times the second", heavy, light)
	}
}

// The ribbons leaving a box are stacked in the order of where they go, so that
// they fan out without crossing each other on the way.
func TestRibbonsLeaveInTheOrderOfTheirTargets(t *testing.T) {
	r := Compute(warehouse(1), Options{})
	middle := map[string]float64{}
	for _, z := range r.Zones {
		middle[z.ID] = z.Y + z.H/2
	}
	var out []ZoneLink
	for _, l := range r.ZoneLinks {
		if l.From == "ref" && l.To != "mart" {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Points[0].Y < out[j].Points[0].Y })
	for i := 1; i < len(out); i++ {
		if middle[out[i].To] < middle[out[i-1].To] {
			t.Errorf("ribbon to %s leaves below the one to %s, which goes lower", out[i-1].To, out[i].To)
		}
	}
}

// A ribbon skipping a column crosses it between two boxes, its whole width
// clear of both.
func TestASkippingRibbonPassesBetweenBoxes(t *testing.T) {
	r := Compute(warehouse(1), Options{})
	found := false
	for _, l := range r.ZoneLinks {
		if l.From != "ref" || l.To != "mart" {
			continue
		}
		found = true
		for i := 1; i < len(l.Points)-1; i++ {
			p := l.Points[i]
			for _, z := range r.Zones {
				if p.X >= z.X && p.X <= z.X+z.W && p.Y+l.Width/2 > z.Y && p.Y-l.Width/2 < z.Y+z.H {
					t.Errorf("ref→mart crosses the core column through %s at y=%.0f", z.ID, p.Y)
				}
			}
		}
	}
	if !found {
		t.Fatal("no ref→mart ribbon to check")
	}
}
