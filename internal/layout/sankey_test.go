package layout

import (
	"math"
	"sort"
	"testing"
)

func ribbon(t *testing.T, r Result, from, to string) ZoneLink {
	t.Helper()
	for _, l := range r.ZoneLinks {
		if l.From == from && l.To == to {
			return l
		}
	}
	t.Fatalf("no ribbon %s→%s in %+v", from, to, r.ZoneLinks)
	return ZoneLink{}
}

// A ribbon between two zones that nothing stops from facing each other is
// level: the placement is made for the ribbons, so a chain of zones comes out
// as a straight line rather than as boxes centred on an axis with S-bends
// between them.
func TestARibbonThatCanRunLevelDoes(t *testing.T) {
	g := zoneChains([]string{"s", "a", "b", "c", "d"}, [][2]string{
		{"s", "a"}, {"a", "d"}, {"b", "c"}, {"c", "d"},
	})
	r := Compute(g, Options{})
	for _, pair := range [][2]string{{"s", "a"}, {"b", "c"}} {
		l := ribbon(t, r, pair[0], pair[1])
		first, last := l.Points[0], l.Points[len(l.Points)-1]
		if math.Abs(first.Y-last.Y) > 0.5 {
			t.Errorf("%s→%s leaves at y=%.1f and arrives at y=%.1f, with nothing in the way of running level",
				pair[0], pair[1], first.Y, last.Y)
		}
	}
	assertNoOverlap(t, r.Zones)
}

// The ribbons leaving one side of a box are stacked along it, touching and in
// the order of where they arrive: one band that opens into its branches,
// without crossing on the way out nor lying on top of each other.
func TestRibbonsLeavingASideAreStackedInTheOrderTheyArrive(t *testing.T) {
	g := zoneChains([]string{"hub", "a", "b", "c"}, [][2]string{
		{"hub", "a"}, {"hub", "b"}, {"hub", "b"}, {"hub", "c"},
	})
	r := Compute(g, Options{})
	type end struct{ out, in, w float64 }
	var ends []end
	for _, to := range []string{"a", "b", "c"} {
		l := ribbon(t, r, "hub", to)
		ends = append(ends, end{l.Points[0].Y, l.Points[len(l.Points)-1].Y, l.Width})
	}
	sort.Slice(ends, func(i, j int) bool { return ends[i].out < ends[j].out })
	for i := 1; i < len(ends); i++ {
		if ends[i].in < ends[i-1].in {
			t.Errorf("ribbons leave in one order and arrive in another, so they cross: %+v", ends)
		}
		if room := ends[i].out - ends[i-1].out; math.Abs(room-(ends[i].w+ends[i-1].w)/2) > 1e-6 {
			t.Errorf("two ribbons leaving the hub do not touch: centres %.1f apart, widths %.1f and %.1f",
				room, ends[i-1].w, ends[i].w)
		}
	}
}

// A ribbon skipping a column runs through it level, in a gap between its
// boxes made wide enough for it, rather than behind a box it would seem to
// leave from.
func TestARibbonSkippingAColumnPassesBetweenItsBoxes(t *testing.T) {
	g := zoneChains([]string{"s", "a", "x", "y", "b"}, [][2]string{
		{"s", "a"}, {"s", "x"}, {"s", "y"}, {"a", "b"}, {"x", "b"}, {"y", "b"}, {"s", "b"},
	})
	r := Compute(g, Options{})
	boxes := map[string]ZoneBox{}
	for _, z := range r.Zones {
		boxes[z.ID] = z
	}
	l := ribbon(t, r, "s", "b")
	if len(l.Points) != 4 {
		t.Fatalf("s→b crosses one column and should run level across it: %+v", l.Points)
	}
	in, out := l.Points[1], l.Points[2]
	if math.Abs(in.Y-out.Y) > 0.5 {
		t.Errorf("s→b is not level across the column it skips: %+v", l.Points)
	}
	top, bottom := in.Y-l.Width/2, in.Y+l.Width/2
	for _, id := range []string{"a", "x", "y"} {
		z := boxes[id]
		if math.Abs(z.X-in.X) > 0.5 {
			t.Errorf("%s is at x=%.0f, the passage enters its column at x=%.0f", id, z.X, in.X)
		}
		if top < z.Y+z.H && z.Y < bottom {
			t.Errorf("s→b crosses its column at y %.0f..%.0f, through %s at %.0f..%.0f", top, bottom, id, z.Y, z.Y+z.H)
		}
	}
	assertNoOverlap(t, r.Zones)
}

// A ribbon is as thick as what it carries, on one scale for the whole project.
func TestARibbonIsAsThickAsWhatItCarries(t *testing.T) {
	g := zoneChains([]string{"s", "a", "b"}, [][2]string{
		{"s", "a"}, {"s", "b"}, {"s", "b"}, {"s", "b"},
	})
	r := Compute(g, Options{})
	one, three := ribbon(t, r, "s", "a"), ribbon(t, r, "s", "b")
	if one.Count != 1 || three.Count != 3 {
		t.Fatalf("counts %d and %d, want 1 and 3", one.Count, three.Count)
	}
	if ratio := three.Width / one.Width; math.Abs(ratio-3) > 1e-6 {
		t.Errorf("a ribbon of three is %.2f times one of one, want 3", ratio)
	}
}

// The heaviest ribbon has a ceiling: two zones joined by forty dependencies
// are joined by a ribbon, not by a slab as tall as the boxes.
func TestTheHeaviestRibbonIsStillARibbon(t *testing.T) {
	var links [][2]string
	for i := 0; i < 40; i++ {
		links = append(links, [2]string{"s", "a"})
	}
	r := Compute(zoneChains([]string{"s", "a"}, links), Options{})
	ceiling := Options{}.withDefaults().ZoneRibbonMax
	if w := ribbon(t, r, "s", "a").Width; w > ceiling+1e-6 {
		t.Errorf("a ribbon of forty is %.0f thick", w)
	}
}

// entrepotZones is the zone graph of the demo's warehouse: a referential read
// by every core zone and by one mart past them, staging zones feeding one or
// two core zones each, and two marts. The barycentres alone put the
// referential in the middle of its column and cross two ribbons more than
// they have to.
func entrepotZones() ([]*zoneGroup, []zoneLink, Options) {
	g := zoneChains([]string{"ref", "sctr", "scli", "smvt", "cli", "ctr", "age", "epa", "cre", "pil", "reg"}, [][2]string{
		{"ref", "cli"}, {"ref", "cli"}, {"ref", "ctr"}, {"ref", "age"}, {"ref", "epa"}, {"ref", "cre"}, {"ref", "reg"},
		{"scli", "cli"}, {"sctr", "ctr"}, {"sctr", "epa"}, {"smvt", "epa"}, {"smvt", "cre"},
		{"age", "pil"}, {"epa", "pil"}, {"cre", "pil"}, {"cli", "pil"}, {"ctr", "pil"}, {"cre", "reg"},
	})
	opts := Options{}.withDefaults()
	groups, _, zoneOf := groupByZone(g)
	addProxies(g, groups, zoneOf)
	for _, z := range groups {
		z.res = layoutZone(g, z, zoneOf, opts)
	}
	links := zoneLinks(g, zoneOf)
	rankZones(groups, links)
	sizeTitles(groups, opts)
	return groups, links, opts
}

// The order of the zones in their columns crosses as few ribbons as any order
// could: checked against every arrangement of the two columns that can move.
func TestZoneOrderCrossesAsLittleAsPossible(t *testing.T) {
	groups, links, opts := entrepotZones()
	sk := layoutSankey(groups, links, opts)
	got := math.Floor(sk.crossings())

	best := math.Inf(1)
	var permute func(a []*skItem, k int, f func())
	permute = func(a []*skItem, k int, f func()) {
		if k == len(a) {
			f()
			return
		}
		for i := k; i < len(a); i++ {
			a[k], a[i] = a[i], a[k]
			permute(a, k+1, f)
			a[k], a[i] = a[i], a[k]
		}
	}
	permute(sk.cols[0], 0, func() {
		permute(sk.cols[1], 0, func() {
			for r := range sk.cols {
				sk.reindex(r)
			}
			best = math.Min(best, math.Floor(sk.crossings()))
		})
	})
	if got > best {
		t.Errorf("the zones are ordered with %.0f crossings, where %.0f is possible", got, best)
	}
}

func TestIsotonicFitsANonDecreasingSequence(t *testing.T) {
	got := isotonic([]float64{1, 3, 2, 2, 5}, []float64{1, 1, 1, 2, 1})
	want := []float64{1, 2.25, 2.25, 2.25, 5}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("isotonic = %v, want %v", got, want)
		}
	}
}
