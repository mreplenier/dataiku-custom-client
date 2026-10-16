package layout

// Zone links are drawn as ribbons, the way a Sankey diagram draws flows: each
// one a band whose thickness says how much runs through it, leaving its source
// box from a slot of its own along the side and arriving in a slot of its own on
// the target. A zone feeding five then reads as five bands fanning out of one
// edge, side by side, rather than as five lines leaving a single point and
// lying on top of each other until they part. The direction needs no arrowhead:
// the columns run left to right, and so does everything between them.
//
// The ribbons on one side of a box are stacked in the order of where their far
// ends are, so that two of them leaving the same box do not cross on the way
// out. A ribbon skipping a column crosses it through the gap between two boxes,
// stacked there with any other passing the same gap.

import (
	"math"
	"sort"
)

type ribbonPlan struct {
	a, b       *zoneGroup
	width      float64
	back       bool
	start, end Point
	// The columns crossed on the way, the gap between boxes taken in each,
	// and the height the ribbon's centre crosses at.
	ranks []int
	slots []int
	ys    []float64
}

// sideEnd is one ribbon end on one side of a box: which ribbon, whether it is
// the start of it, and where its far end is, which is what orders a stack.
type sideEnd struct {
	plan  int
	start bool
	far   float64
	rank  int
}

func routeRibbons(groups []*zoneGroup, links []zoneLink, byRank [][]*zoneGroup, opts Options) []ZoneLink {
	plans := make([]*ribbonPlan, len(links))
	for i, l := range links {
		a, b := groups[l.from], groups[l.to]
		plans[i] = &ribbonPlan{a: a, b: b, back: b.rank < a.rank}
	}

	// One scale for the whole project, so that two ribbons of the same width
	// carry the same amount wherever they are: the widest the options allow,
	// or narrower if that is what it takes for the most crowded side to fit.
	type side struct {
		zone  int
		right bool
	}
	sides := map[side][]sideEnd{}
	for i, p := range plans {
		if p.a.rank == p.b.rank {
			continue
		}
		forward := !p.back
		sides[side{p.a.idx, forward}] = append(sides[side{p.a.idx, forward}],
			sideEnd{plan: i, start: true, far: p.b.middle(opts), rank: p.b.rank})
		sides[side{p.b.idx, !forward}] = append(sides[side{p.b.idx, !forward}],
			sideEnd{plan: i, start: false, far: p.a.middle(opts), rank: p.a.rank})
	}
	unit := opts.ZoneRibbonUnit
	for s, ends := range sides {
		sum := 0.0
		for _, e := range ends {
			sum += math.Sqrt(float64(links[e.plan].weight))
		}
		room := groups[s.zone].height(opts)*opts.ZoneRibbonShare - opts.ZoneRibbonGap*float64(len(ends)-1)
		if room > 0 && sum > 0 {
			unit = math.Min(unit, room/sum)
		}
	}
	for i, p := range plans {
		p.width = unit * math.Sqrt(float64(links[i].weight))
	}

	// Each side's stack, centred on the middle of the side.
	keys := make([]side, 0, len(sides))
	for s := range sides {
		keys = append(keys, s)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].zone != keys[j].zone {
			return keys[i].zone < keys[j].zone
		}
		return !keys[i].right && keys[j].right
	})
	for _, s := range keys {
		ends := sides[s]
		sort.SliceStable(ends, func(i, j int) bool {
			if ends[i].far != ends[j].far {
				return ends[i].far < ends[j].far
			}
			if ends[i].rank != ends[j].rank {
				// Of two ends going to the same height, the one going further
				// sits on the outside of the bend.
				return ends[i].rank > ends[j].rank
			}
			return ends[i].plan < ends[j].plan
		})
		z := groups[s.zone]
		x := z.x
		if s.right {
			x += z.width(opts)
		}
		for _, p := range stack(ends, plans, z.middle(opts), opts) {
			pt := Point{X: x, Y: p.y}
			if p.end.start {
				plans[p.end.plan].start = pt
			} else {
				plans[p.end.plan].end = pt
			}
		}
	}

	// The columns a ribbon crosses, and the gap it takes through each.
	type track struct{ plan, k int }
	tracks := map[[2]int][]track{}
	for i, p := range plans {
		step := direction(p.a, p.b)
		if step == 0 {
			continue
		}
		for r := p.a.rank + step; r != p.b.rank; r += step {
			column := byRank[r]
			if len(column) == 0 {
				continue
			}
			left, right := columnEdges(column, opts)
			mid := (left + right) / 2
			want := p.start.Y + (p.end.Y-p.start.Y)*(mid-p.start.X)/(p.end.X-p.start.X)
			slot := nearestSlot(column, want, opts)
			key := [2]int{r, slot}
			tracks[key] = append(tracks[key], track{i, len(p.ranks)})
			p.ranks = append(p.ranks, r)
			p.slots = append(p.slots, slot)
			p.ys = append(p.ys, want)
		}
	}
	trackKeys := make([][2]int, 0, len(tracks))
	for k := range tracks {
		trackKeys = append(trackKeys, k)
	}
	sort.Slice(trackKeys, func(i, j int) bool {
		if trackKeys[i][0] != trackKeys[j][0] {
			return trackKeys[i][0] < trackKeys[j][0]
		}
		return trackKeys[i][1] < trackKeys[j][1]
	})
	for _, key := range trackKeys {
		list := tracks[key]
		ends := make([]sideEnd, len(list))
		for j, t := range list {
			p := plans[t.plan]
			ends[j] = sideEnd{plan: t.plan, far: p.start.Y + p.end.Y}
		}
		order := make([]int, len(list))
		for j := range order {
			order[j] = j
		}
		sort.SliceStable(order, func(i, j int) bool { return ends[order[i]].far < ends[order[j]].far })
		sorted := make([]sideEnd, len(list))
		for j, o := range order {
			sorted[j] = ends[o]
		}
		centre, _ := slotSpan(byRank[key[0]], key[1], opts)
		for j, s := range stack(sorted, plans, centre, opts) {
			t := list[order[j]]
			plans[t.plan].ys[t.k] = s.y
		}
	}

	out := make([]ZoneLink, 0, len(links))
	for i, p := range plans {
		var points []Point
		if p.a.rank == p.b.rank {
			points = []Point{anchor(p.a, p.b, opts), anchor(p.b, p.a, opts)}
		} else {
			points = []Point{p.start}
			for k, r := range p.ranks {
				left, right := columnEdges(byRank[r], opts)
				if p.back {
					left, right = right, left
				}
				points = append(points, Point{X: left, Y: p.ys[k]}, Point{X: right, Y: p.ys[k]})
			}
			points = append(points, p.end)
		}
		out = append(out, ZoneLink{
			From: p.a.id, To: p.b.id, Count: links[i].weight,
			Points: points, Width: p.width, Back: p.back,
		})
	}
	return out
}

type stacked struct {
	end sideEnd
	y   float64
}

// stack lays ribbons side by side, in the order given, centred on a height,
// and says where each one's centre falls.
func stack(ends []sideEnd, plans []*ribbonPlan, centre float64, opts Options) []stacked {
	total := opts.ZoneRibbonGap * float64(len(ends)-1)
	for _, e := range ends {
		total += plans[e.plan].width
	}
	y := centre - total/2
	out := make([]stacked, len(ends))
	for i, e := range ends {
		w := plans[e.plan].width
		out[i] = stacked{end: e, y: y + w/2}
		y += w + opts.ZoneRibbonGap
	}
	return out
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
