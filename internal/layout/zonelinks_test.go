package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"dku/internal/model"
)

// warehouse is the shape a data warehouse gives its zones: a referential read
// by every zone downstream of it, staging zones each feeding one or two core
// zones, and a mart reading the referential directly, past the core column.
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

	for _, z := range []string{"ref", "stg_a", "stg_b", "stg_c", "core_1", "core_2", "core_3", "core_4", "core_5", "mart_1", "mart_2"} {
		zone(z)
	}
	for i := 1; i <= 5; i++ {
		feeds("ref", fmt.Sprintf("core_%d", i))
	}
	feeds("stg_a", "core_1")
	feeds("stg_a", "core_2")
	feeds("stg_b", "core_3")
	feeds("stg_c", "core_4")
	feeds("stg_c", "core_5")
	feeds("core_1", "mart_1")
	feeds("core_2", "mart_1")
	feeds("core_4", "mart_2")
	feeds("core_5", "mart_2")
	feeds("ref", "mart_2")

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)
	return g
}

// A link is level runs and vertical runs, and arrives level: its head then
// points straight into the side of the box it is drawn against.
func TestZoneLinksRunLevelOrUpright(t *testing.T) {
	r := Compute(warehouse(), Options{})
	if len(r.ZoneLinks) == 0 {
		t.Fatal("no zone link to check")
	}
	for _, l := range r.ZoneLinks {
		for i := 1; i < len(l.Points); i++ {
			a, b := l.Points[i-1], l.Points[i]
			if math.Abs(a.X-b.X) > 1e-6 && math.Abs(a.Y-b.Y) > 1e-6 {
				t.Errorf("link %s→%s runs at a slant from (%.0f,%.0f) to (%.0f,%.0f)", l.From, l.To, a.X, a.Y, b.X, b.Y)
			}
		}
		n := len(l.Points)
		if math.Abs(l.Points[n-2].Y-l.Points[n-1].Y) > 1e-6 {
			t.Errorf("link %s→%s does not arrive level: %v", l.From, l.To, l.Points[n-2:])
		}
	}
}

// Everything leaving a zone drops down one trunk and branches off it: a zone
// feeding five reads as one line with five branches, not as five lines.
func TestLinksLeavingAZoneShareOneTrunk(t *testing.T) {
	r := Compute(warehouse(), Options{})
	trunk := map[float64]bool{}
	count := 0
	for _, l := range r.ZoneLinks {
		if l.From != "ref" || l.To == "mart_2" || len(l.Points) < 3 {
			continue
		}
		trunk[l.Points[1].X] = true
		count++
	}
	if count < 2 {
		t.Fatalf("want several links from ref turning into a trunk, got %d", count)
	}
	if len(trunk) != 1 {
		t.Errorf("the links leaving ref turn down at %d different places, want one trunk: %v", len(trunk), trunk)
	}
}

// No link runs through a box: one passing behind a zone disappears and comes
// out the far side, which reads as a link starting there.
func TestAZoneLinkNeverCrossesABox(t *testing.T) {
	r := Compute(warehouse(), Options{})
	for _, l := range r.ZoneLinks {
		for i := 1; i < len(l.Points); i++ {
			a, b := l.Points[i-1], l.Points[i]
			for _, z := range r.Zones {
				if segmentEntersBox(a, b, z) {
					t.Errorf("link %s→%s runs through %s from (%.0f,%.0f) to (%.0f,%.0f)", l.From, l.To, z.ID, a.X, a.Y, b.X, b.Y)
				}
			}
		}
	}
}

// Two vertical runs in the same gap never lie on top of each other unless they
// are the same run: a source's trunk or a target's.
func TestLanesOfAGapAreApart(t *testing.T) {
	r := Compute(warehouse(), Options{})
	type run struct {
		x, lo, hi float64
		owner     string
	}
	var runs []run
	for _, l := range r.ZoneLinks {
		for i := 1; i < len(l.Points); i++ {
			a, b := l.Points[i-1], l.Points[i]
			if math.Abs(a.X-b.X) < 1e-6 && math.Abs(a.Y-b.Y) > 1e-6 {
				runs = append(runs, run{a.X, math.Min(a.Y, b.Y), math.Max(a.Y, b.Y), l.From + "→" + l.To})
			}
		}
	}
	for i := range runs {
		for j := i + 1; j < len(runs); j++ {
			a, b := runs[i], runs[j]
			if math.Abs(a.x-b.x) > 1e-6 || a.hi <= b.lo || b.hi <= a.lo {
				continue
			}
			// Shared on purpose when the two leave the same zone or reach it.
			if sameEnd(a.owner, b.owner) {
				continue
			}
			t.Errorf("%s and %s share a vertical run at x=%.0f", a.owner, b.owner, a.x)
		}
	}
}

func sameEnd(a, b string) bool {
	x, y := strings.Split(a, "→"), strings.Split(b, "→")
	return x[0] == y[0] || x[1] == y[1]
}

func segmentEntersBox(a, b Point, z ZoneBox) bool {
	x0, x1 := math.Min(a.X, b.X), math.Max(a.X, b.X)
	y0, y1 := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
	return x1 > z.X && x0 < z.X+z.W && y1 > z.Y && y0 < z.Y+z.H
}

// Two lanes whose corners face each other on one level draw a U, which reads as
// a line doubling back. Here the left lane turns right into y=10 at the foot of
// its run and the right one turns up out of y=10 at the foot of its own: placed
// in that order they meet as a U, and the other order is preferred.
func TestFacingCornersAreAvoided(t *testing.T) {
	down := &lane{key: "down", left: []float64{0}, right: []float64{5, 10}, lo: 0, hi: 10}
	up := &lane{key: "up", left: []float64{10}, right: []float64{5, 10}, lo: 5, hi: 10}
	got := fewestCrossings([]*lane{down, up})
	if got[0] != up {
		t.Errorf("want the lane rising out of y=10 placed first, got %s then %s", got[0].key, got[1].key)
	}
}

// A zone in focus shows its links routed among themselves: everything it feeds
// leaves by one trunk, everything feeding it arrives by one collector.
func TestAZoneInFocusHasOneTrunkAndOneCollector(t *testing.T) {
	r := Compute(warehouse(), Options{})
	trunk, collector := map[float64]bool{}, map[float64]bool{}
	for _, l := range r.ZoneLinks {
		// ref→mart_2 crosses the core column and may leave level past the trunk.
		if l.From == "ref" && l.To != "mart_2" && len(l.Out) >= 3 {
			trunk[l.Out[1].X] = true
		}
		if l.To == "mart_1" && len(l.In) >= 3 {
			collector[l.In[len(l.In)-2].X] = true
		}
		if len(l.Out) < 2 || len(l.In) < 2 {
			t.Errorf("link %s→%s has no route for one of its ends in focus", l.From, l.To)
		}
	}
	if len(trunk) != 1 {
		t.Errorf("ref in focus leaves by %d trunks, want one: %v", len(trunk), trunk)
	}
	if len(collector) != 1 {
		t.Errorf("mart_1 in focus is reached by %d collectors, want one: %v", len(collector), collector)
	}
}

// At rest a box says how many zones feed it and how many it feeds.
func TestZoneBoxCountsItsLinks(t *testing.T) {
	r := Compute(warehouse(), Options{})
	for _, z := range r.Zones {
		switch z.ID {
		case "ref":
			if z.LinksIn != 0 || z.LinksOut != 6 {
				t.Errorf("ref: %d in, %d out, want 0 and 6", z.LinksIn, z.LinksOut)
			}
		case "mart_1":
			if z.LinksIn != 2 || z.LinksOut != 0 {
				t.Errorf("mart_1: %d in, %d out, want 2 and 0", z.LinksIn, z.LinksOut)
			}
		}
	}
}
