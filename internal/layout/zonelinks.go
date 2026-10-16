package layout

// Zone links are drawn the way a transit map draws its lines: level runs out of
// and into the boxes, vertical runs in the open space between two columns, and
// nothing else. A curve per link, which is what this replaced, gives every link
// its own slope; a dozen of them fanning out of one zone become a sheaf of
// near-parallel strokes, each landing on its box at a slightly different angle,
// and none of them can be followed by eye.
//
// Three things make the transit reading work.
//
// Links share their vertical runs where they share an end. Every link leaving a
// zone drops down one trunk in the gap next to it and branches off level at the
// height of its target, so a zone feeding six reads as one line with six
// branches — the way the project is actually shaped — and the link is drawn once
// where it is the same link. The same holds for the last gap before a target
// that several links reach from further away.
//
// The vertical runs of a gap are spaced evenly about its middle and ordered so
// as to cross each other's level runs as little as possible. The level runs
// either side are left long, which is where a link turns and where its head sits.
//
// Links crossing a column on their way somewhere else go through the gap between
// two boxes, each on its own level, so that two of them passing the same gap do
// not merge into what would read as one.

import (
	"fmt"
	"math"
	"sort"
)

// lane is one vertical run in the gap between two columns, and every level run
// that meets it.
type lane struct {
	key string
	// left and right are the heights of the level runs meeting it from the
	// column on its left and the one on its right.
	left, right []float64
	lo, hi      float64
	x           float64
}

// gap is the open space between two columns of zones, and the lanes in it.
type gap struct {
	lo, hi int // the ranks either side
	lanes  []*lane
	byKey  map[string]*lane
}

// linkPlan is a link before its lanes are placed: the columns it visits, the
// height it crosses each one at, and the lane taking it from one to the next.
type linkPlan struct {
	start, end Point
	cols       []int
	ys         []float64
	lanes      []*lane
}

// routeZoneLinks lays out every link at once, since each one's vertical runs
// depend on the others sharing its gaps. The result is indexed like links.
func routeZoneLinks(groups []*zoneGroup, links []zoneLink, byRank [][]*zoneGroup, opts Options) [][]Point {
	out := make([][]Point, len(links))
	plans := make([]*linkPlan, len(links))

	type through struct{ link, k int }
	tracks := map[[2]int][]through{}
	for i, l := range links {
		a, b := groups[l.from], groups[l.to]
		step := direction(a, b)
		if step == 0 {
			out[i] = stacked(a, b, opts)
			continue
		}
		p := &linkPlan{start: anchor(a, b, opts), end: anchor(b, a, opts)}
		if step < 0 {
			// Below the middle at both ends, so the link running back does not
			// lie on top of the one running forward between the same boxes.
			p.start.Y += math.Min(opts.ZoneReturnShift, a.height(opts)/4)
			p.end.Y += math.Min(opts.ZoneReturnShift, b.height(opts)/4)
		}
		p.cols = []int{a.rank}
		p.ys = []float64{p.start.Y}
		for r := a.rank + step; r != b.rank; r += step {
			column := byRank[r]
			if len(column) == 0 {
				continue
			}
			// Where the link would be as it reaches this column if it ran
			// straight, and the nearest gap between boxes that lets it through.
			left, right := columnEdges(column, opts)
			mid := (left + right) / 2
			want := p.start.Y + (p.end.Y-p.start.Y)*(mid-p.start.X)/(p.end.X-p.start.X)
			slot := nearestSlot(column, want, opts)
			tracks[[2]int{r, slot}] = append(tracks[[2]int{r, slot}], through{i, len(p.cols)})
			p.cols = append(p.cols, r)
			p.ys = append(p.ys, want)
		}
		p.cols = append(p.cols, b.rank)
		p.ys = append(p.ys, p.end.Y)
		plans[i] = p
	}

	// Each link through the same gap between two boxes gets its own level,
	// stacked in the order of where they are going so they leave it uncrossed.
	keys := make([][2]int, 0, len(tracks))
	for k := range tracks {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	for _, key := range keys {
		list := tracks[key]
		centre, room := slotSpan(byRank[key[0]], key[1], opts)
		sort.SliceStable(list, func(i, j int) bool {
			pi, pj := plans[list[i].link], plans[list[j].link]
			if pi.end.Y != pj.end.Y {
				return pi.end.Y < pj.end.Y
			}
			return pi.start.Y < pj.start.Y
		})
		spacing := math.Min(opts.ZoneLaneStep, room/float64(len(list)+1))
		for j, t := range list {
			plans[t.link].ys[t.k] = centre + (float64(j)-float64(len(list)-1)/2)*spacing
		}
	}

	// How many links leave each zone by the same gap, and reach each zone by
	// the same gap: what decides whose vertical run a link uses.
	gapOf := func(p *linkPlan, k int) (lo, hi int, forward bool) {
		lo, hi = p.cols[k], p.cols[k+1]
		if lo < hi {
			return lo, hi, true
		}
		return hi, lo, false
	}
	type end struct {
		zone, lo, hi int
		forward      bool
	}
	leaving, arriving := map[end]int{}, map[end]int{}
	for i, p := range plans {
		if p == nil {
			continue
		}
		lo, hi, fw := gapOf(p, 0)
		leaving[end{links[i].from, lo, hi, fw}]++
		lo, hi, fw = gapOf(p, len(p.cols)-2)
		arriving[end{links[i].to, lo, hi, fw}]++
	}

	gaps := map[[2]int]*gap{}
	var order []*gap
	for i, p := range plans {
		if p == nil {
			continue
		}
		l := links[i]
		last := len(p.cols) - 2
		p.lanes = make([]*lane, len(p.cols)-1)
		for k := 0; k+1 < len(p.cols); k++ {
			lo, hi, forward := gapOf(p, k)
			g := gaps[[2]int{lo, hi}]
			if g == nil {
				g = &gap{lo: lo, hi: hi, byKey: map[string]*lane{}}
				gaps[[2]int{lo, hi}] = g
				order = append(order, g)
			}
			// The first run is the source's trunk, shared by everything leaving
			// it this way; the last is the target's, shared by everything
			// arriving. A run between the two is the link's own. A link
			// crossing a single gap has one run for both, and takes it from
			// whichever end it shares with more links: one zone feeding five
			// is one trunk, and five feeding one are one collector.
			from := fmt.Sprintf("from %d %v", l.from, forward)
			to := fmt.Sprintf("to %d %v", l.to, forward)
			var key string
			switch {
			case k == 0 && k == last:
				key = from
				if arriving[end{l.to, lo, hi, forward}] > leaving[end{l.from, lo, hi, forward}] {
					key = to
				}
			case k == 0:
				key = from
			case k == last:
				key = to
			default:
				key = fmt.Sprintf("link %d", i)
			}
			ln := g.byKey[key]
			if ln == nil {
				ln = &lane{key: key}
				g.byKey[key] = ln
				g.lanes = append(g.lanes, ln)
			}
			if forward {
				ln.left = append(ln.left, p.ys[k])
				ln.right = append(ln.right, p.ys[k+1])
			} else {
				ln.right = append(ln.right, p.ys[k])
				ln.left = append(ln.left, p.ys[k+1])
			}
			p.lanes[k] = ln
		}
	}
	for _, g := range order {
		placeLanes(g, byRank, opts)
	}

	for i, p := range plans {
		if p == nil {
			continue
		}
		pts := []Point{p.start}
		for k, ln := range p.lanes {
			pts = append(pts, Point{X: ln.x, Y: p.ys[k]}, Point{X: ln.x, Y: p.ys[k+1]})
		}
		out[i] = straighten(append(pts, p.end))
	}
	return out
}

// zoneFocusRoutes routes, for every zone, its own links among themselves only:
// the path each link takes when its source is in focus, and when its target is.
func zoneFocusRoutes(groups []*zoneGroup, links []zoneLink, byRank [][]*zoneGroup, opts Options) (out, in [][]Point) {
	out = make([][]Point, len(links))
	in = make([][]Point, len(links))
	for _, z := range groups {
		var subset []zoneLink
		var index []int
		for i, l := range links {
			if l.from == z.idx || l.to == z.idx {
				subset = append(subset, l)
				index = append(index, i)
			}
		}
		if len(subset) == 0 {
			continue
		}
		for j, points := range routeZoneLinks(groups, subset, byRank, opts) {
			i := index[j]
			if links[i].from == z.idx {
				out[i] = points
			} else {
				in[i] = points
			}
		}
	}
	return out, in
}

// placeLanes gives each lane of a gap its x: evenly spaced about the middle of
// the gap, in the order that crosses the fewest level runs.
func placeLanes(g *gap, byRank [][]*zoneGroup, opts Options) {
	_, x0 := columnEdges(byRank[g.lo], opts)
	x1, _ := columnEdges(byRank[g.hi], opts)
	x0 += opts.ZoneLinkGap
	x1 -= opts.ZoneLinkGap
	mid := (x0 + x1) / 2

	var moving []*lane
	for _, ln := range g.lanes {
		ln.left, ln.right = distinct(ln.left), distinct(ln.right)
		ln.lo, ln.hi = math.Inf(1), math.Inf(-1)
		for _, y := range append(append([]float64{}, ln.left...), ln.right...) {
			ln.lo, ln.hi = math.Min(ln.lo, y), math.Max(ln.hi, y)
		}
		// A lane that never changes level has no vertical run to place: the
		// link goes straight across the gap.
		if ln.hi-ln.lo < 0.5 {
			ln.x = mid
			continue
		}
		moving = append(moving, ln)
	}
	sort.SliceStable(moving, func(i, j int) bool {
		return moving[i].lo+moving[i].hi < moving[j].lo+moving[j].hi
	})
	moving = fewestCrossings(moving)

	// The lanes keep to the middle half of the gap: the level runs on either
	// side are where a link turns into its lane and out of it, and where its
	// arrowhead sits.
	n := len(moving)
	spacing := opts.ZoneLaneStep
	if n > 1 {
		spacing = math.Min(spacing, (x1-x0)/2/float64(n-1))
	}
	for j, ln := range moving {
		ln.x = mid + (float64(j)-float64(n-1)/2)*spacing
	}
}

// fewestCrossings orders the lanes of a gap, left to right. A gap holds a
// handful, so every order is tried up to seven; past that, neighbours are
// swapped for as long as it helps.
func fewestCrossings(lanes []*lane) []*lane {
	if len(lanes) < 2 {
		return lanes
	}
	best := append([]*lane{}, lanes...)
	bestN := laneCrossings(best)
	if len(lanes) <= 7 {
		cur := append([]*lane{}, lanes...)
		var permute func(k int)
		permute = func(k int) {
			if bestN == 0 {
				return
			}
			if k == len(cur) {
				if n := laneCrossings(cur); n < bestN {
					bestN = n
					copy(best, cur)
				}
				return
			}
			for i := k; i < len(cur); i++ {
				cur[k], cur[i] = cur[i], cur[k]
				permute(k + 1)
				cur[k], cur[i] = cur[i], cur[k]
			}
		}
		permute(0)
		return best
	}
	for improved := true; improved; {
		improved = false
		for i := 0; i+1 < len(best); i++ {
			best[i], best[i+1] = best[i+1], best[i]
			if n := laneCrossings(best); n < bestN {
				bestN, improved = n, true
			} else {
				best[i], best[i+1] = best[i+1], best[i]
			}
		}
	}
	return best
}

// laneCrossings scores an order of lanes, left to right: one for each level run
// cutting through a vertical run, and more for two lanes whose ends face each
// other on the same level. A run arriving from the left reaches its lane
// across every lane before it, and one leaving to the right crosses every lane
// after it.
//
// The facing ends are the worse fault. When a lane turns right into a level run
// that the lane after it turns left out of, and both go on the same way from
// there, the two rounded corners meet as a U: it reads as one line doubling
// back on itself, which no link in the project does.
func laneCrossings(order []*lane) int {
	const facing = 3
	n := 0
	for i := range order {
		for j := i + 1; j < len(order); j++ {
			a, b := order[i], order[j]
			for _, y := range b.left {
				if y > a.lo && y < a.hi {
					n++
				}
			}
			for _, y := range a.right {
				if y > b.lo && y < b.hi {
					n++
				}
				for _, w := range b.left {
					if w == y && ((y == a.lo && y == b.lo) || (y == a.hi && y == b.hi)) {
						n += facing
					}
				}
			}
		}
	}
	return n
}

// nearestSlot is the gap between boxes of a column closest to a height: 0 above
// the first box, i between box i-1 and box i, len(column) below the last.
func nearestSlot(column []*zoneGroup, want float64, opts Options) int {
	best, closest := 0, math.Inf(1)
	for s := 0; s <= len(column); s++ {
		centre, _ := slotSpan(column, s, opts)
		if d := math.Abs(centre - want); d < closest {
			best, closest = s, d
		}
	}
	return best
}

// slotSpan is the middle of a slot and the height it offers.
func slotSpan(column []*zoneGroup, s int, opts Options) (centre, room float64) {
	switch {
	case s == 0:
		return column[0].y - opts.ZoneGapY/2, opts.ZoneGapY
	case s == len(column):
		last := column[len(column)-1]
		return last.y + last.height(opts) + opts.ZoneGapY/2, opts.ZoneGapY
	}
	above, below := column[s-1], column[s]
	top := above.y + above.height(opts)
	return (top + below.y) / 2, below.y - top
}

// stacked joins two zones of the same column, from the bottom of the upper one
// to the top of the lower: down, across if they are not centred alike, down.
func stacked(a, b *zoneGroup, opts Options) []Point {
	from, to := anchor(a, b, opts), anchor(b, a, opts)
	if math.Abs(from.X-to.X) < 0.5 {
		return []Point{from, to}
	}
	mid := (from.Y + to.Y) / 2
	return []Point{from, {X: from.X, Y: mid}, {X: to.X, Y: mid}, to}
}

// straighten drops the points of a path that do not turn it: repeats, and the
// middle of two runs going the same way.
func straighten(pts []Point) []Point {
	out := make([]Point, 0, len(pts))
	for _, p := range pts {
		if n := len(out); n > 0 && math.Abs(out[n-1].X-p.X) < 1e-6 && math.Abs(out[n-1].Y-p.Y) < 1e-6 {
			continue
		}
		if n := len(out); n >= 2 {
			a, b := out[n-2], out[n-1]
			level := math.Abs(a.Y-b.Y) < 1e-6 && math.Abs(b.Y-p.Y) < 1e-6
			upright := math.Abs(a.X-b.X) < 1e-6 && math.Abs(b.X-p.X) < 1e-6
			if level || upright {
				out[n-1] = p
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

func distinct(ys []float64) []float64 {
	sort.Float64s(ys)
	out := ys[:0]
	for _, y := range ys {
		if len(out) == 0 || math.Abs(y-out[len(out)-1]) > 1e-6 {
			out = append(out, y)
		}
	}
	return out
}
