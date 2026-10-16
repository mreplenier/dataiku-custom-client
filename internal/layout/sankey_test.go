package layout

import (
	"fmt"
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

// A ribbon is thicker the more it carries, on one scale for the whole
// project: four times the dependencies, one unit more.
func TestARibbonIsThickerTheMoreItCarries(t *testing.T) {
	var links [][2]string
	links = append(links, [2]string{"s", "a"})
	for i := 0; i < 4; i++ {
		links = append(links, [2]string{"s", "b"})
	}
	for i := 0; i < 16; i++ {
		links = append(links, [2]string{"s", "c"})
	}
	r := Compute(zoneChains([]string{"s", "a", "b", "c"}, links), Options{})
	one, four, sixteen := ribbon(t, r, "s", "a"), ribbon(t, r, "s", "b"), ribbon(t, r, "s", "c")
	if four.Count != 4 || sixteen.Count != 16 {
		t.Fatalf("counts %d and %d, want 4 and 16", four.Count, sixteen.Count)
	}
	if d1, d2 := four.Width-one.Width, sixteen.Width-four.Width; d1 <= 0 || math.Abs(d1-d2) > 1e-6 || math.Abs(d1-one.Width) > 1e-6 {
		t.Errorf("ribbons of 1, 4 and 16 are %.1f, %.1f and %.1f thick", one.Width, four.Width, sixteen.Width)
	}
}

// The heaviest ribbon has a ceiling: two zones joined by two hundred
// dependencies are joined by a ribbon, not by a slab as tall as the boxes.
func TestTheHeaviestRibbonIsStillARibbon(t *testing.T) {
	var links [][2]string
	for i := 0; i < 200; i++ {
		links = append(links, [2]string{"s", "a"})
	}
	r := Compute(zoneChains([]string{"s", "a"}, links), Options{})
	w := ribbon(t, r, "s", "a").Width
	for _, z := range r.Zones {
		if w > z.H/2 {
			t.Errorf("a ribbon of two hundred is %.0f thick, on a box %.0f high", w, z.H)
		}
	}
}

// However many ribbons leave one side of a box, they fit on it: a zone feeding
// forty others by one dependency each grows to hold them rather than leaving
// by a band taller than itself — and the ribbons keep their thickness rather
// than thinning to fit, which made every ribbon of the project a hairline.
func TestTheRibbonsOfASideAlwaysFitOnIt(t *testing.T) {
	names := []string{"hub"}
	var links [][2]string
	for i := 0; i < 40; i++ {
		z := fmt.Sprintf("z%02d", i)
		names = append(names, z)
		links = append(links, [2]string{"hub", z})
	}
	links = append(links, [2]string{"z00", "z01"}, [2]string{"z00", "z01"}, [2]string{"z00", "z01"})
	r := Compute(zoneChains(names, links), Options{})
	boxes := map[string]ZoneBox{}
	for _, z := range r.Zones {
		boxes[z.ID] = z
	}
	type side struct {
		zone  string
		right bool
	}
	stacked := map[side]float64{}
	for _, l := range r.ZoneLinks {
		stacked[side{l.From, true}] += l.Width
		stacked[side{l.To, false}] += l.Width
	}
	for s, total := range stacked {
		if h := boxes[s.zone].H; total > h+1e-6 {
			t.Errorf("the ribbons on a side of %s stack %.0f high, on a box %.0f high", s.zone, total, h)
		}
	}
	thin, thick := ribbon(t, r, "hub", "z02"), ribbon(t, r, "z00", "z01")
	if thick.Width <= thin.Width {
		t.Errorf("a ribbon of three is %.1f thick, one of one %.1f", thick.Width, thin.Width)
	}
	if unit := (Options{}).withDefaults().ZoneRibbonUnit; thin.Width < unit-1e-6 {
		t.Errorf("a ribbon of one leaving a crowded side is %.1f thick, want %.0f", thin.Width, unit)
	}
}

// A column of forty small zones keeps the gaps a column of four has: the map
// of a large project is its boxes, not the space between them.
func TestAColumnOfManyZonesStaysTight(t *testing.T) {
	names := []string{"hub"}
	var links [][2]string
	for i := 0; i < 40; i++ {
		z := fmt.Sprintf("z%02d", i)
		names = append(names, z)
		links = append(links, [2]string{"hub", z})
	}
	r := Compute(zoneChains(names, links), Options{})
	var column []ZoneBox
	for _, z := range r.Zones {
		if z.ID != "hub" {
			column = append(column, z)
		}
	}
	sort.Slice(column, func(a, b int) bool { return column[a].Y < column[b].Y })
	gap := (Options{}).withDefaults().ZoneGapY
	for i := 1; i < len(column); i++ {
		if void := column[i].Y - column[i-1].Y - column[i-1].H; void > 2*gap {
			t.Errorf("%s and %s are %.0f apart, in a column whose gap is %.0f", column[i-1].ID, column[i].ID, void, gap)
		}
	}
}

// Ribbons skipping the same column side by side go through it as one band,
// touching, rather than spread across the gap as separate strands.
func TestRibbonsPassingAColumnTogetherTouch(t *testing.T) {
	g := zoneChains([]string{"s1", "s2", "m", "t"}, [][2]string{
		{"s1", "m"}, {"m", "t"}, {"s1", "t"}, {"s2", "t"}, {"s2", "t"}, {"s2", "t"}, {"s2", "t"},
	})
	r := Compute(g, Options{})
	a, b := ribbon(t, r, "s1", "t"), ribbon(t, r, "s2", "t")
	if len(a.Points) != 4 || len(b.Points) != 4 {
		t.Fatalf("both should cross m's column: %+v, %+v", a.Points, b.Points)
	}
	if room := math.Abs(a.Points[1].Y - b.Points[1].Y); math.Abs(room-(a.Width+b.Width)/2) > 1e-6 {
		t.Errorf("two ribbons crossing a column together are %.1f apart, widths %.1f and %.1f", room, a.Width, b.Width)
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

// The columns keep an even rhythm and stand on one axis: ribbons pull a zone
// towards running level, but not so far that its column opens voids between
// its boxes or drifts off to a corner of the map.
func TestColumnsStayEvenAndOnTheAxis(t *testing.T) {
	groups, links, opts := entrepotZones()
	layoutSankey(groups, links, opts)
	byRank := map[int][]*zoneGroup{}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, z := range groups {
		byRank[z.rank] = append(byRank[z.rank], z)
		lo, hi = math.Min(lo, z.y), math.Max(hi, z.y+z.height(opts))
	}
	axis := (lo + hi) / 2
	for r, column := range byRank {
		sort.Slice(column, func(a, b int) bool { return column[a].y < column[b].y })
		top, last := column[0], column[len(column)-1]
		if mid := (top.y + last.y + last.height(opts)) / 2; math.Abs(mid-axis) > opts.ZoneMinH {
			t.Errorf("column %d stands at %.0f, %.0f off the axis", r, mid, mid-axis)
		}
		for i := 1; i < len(column); i++ {
			void := column[i].y - column[i-1].y - column[i-1].height(opts)
			if void > 2*opts.ZoneGapY+opts.ZoneRibbonMax {
				t.Errorf("column %d opens %.0f between %s and %s", r, void, column[i-1].name, column[i].name)
			}
		}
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
