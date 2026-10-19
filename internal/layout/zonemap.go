package layout

// The project drawn as its zones alone: the overview a zoned project opens on.
//
// The flow places each zone as a box around its own sub-flow, and a box is as
// big as what it holds. Pulled back far enough to see a project of forty zones,
// those boxes are a wall of rectangles whose sizes say how much a zone holds and
// nothing about how the project runs. So the overview is its own layout, made
// for the zone graph alone: every zone a small card carrying its name, placed as
// a node of a layered graph, with one line for each pair of zones that exchange
// data.
//
// Its columns are grouped into lanes by the zones' colours. A colour is the one
// thing a DSS project's authors set on a zone to say what kind of zone it is —
// sources, entities, aggregates — and a lane is that kind given a place of its
// own on the page: every zone of one colour in a run of adjacent columns, under
// one header. Inside a lane the zones are layered by the links between them, so
// a chain of five summaries reads left to right as the chain it is.

import (
	"math"
	"sort"
	"strings"
)

// ZoneMap is the overview. Its coordinates are its own, not the flow's: the
// renderer draws it with a camera of its own and switches between the two.
type ZoneMap struct {
	Zones  []MapZone  `json:"zones"`
	Lanes  []MapLane  `json:"lanes"`
	Links  []ZoneLink `json:"links"`
	Width  float64    `json:"width"`
	Height float64    `json:"height"`
}

// MapZone is one zone's card on the overview.
type MapZone struct {
	ID   string  `json:"id"`
	Lane int     `json:"lane"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

// MapLane is one colour's run of columns, and where its header is written:
// X,Y is the header's baseline start, W the run's width.
type MapLane struct {
	Color string  `json:"color"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	Zones int     `json:"zones"`
}

// The overview's measures, in its own units — the renderer draws a card's name
// at MapFont, so a card is sized for its name at that size.
const (
	MapFont     = 11.0
	mapChipH    = 22.0
	mapChipGrow = 10.0 // how much taller the fullest zone's card is
	mapChipPad  = 36.0 // the colour square, its gap, and the two margins
	mapChipMinW = 64.0
	mapChipMaxW = 190.0
	mapRowGap   = 12.0
	mapColGap   = 96.0
	mapLaneGap  = 48.0
	mapHeadGap  = 26.0 // from a lane's header baseline to the highest card
)

// zoneMap lays the overview out, from zones that rankZones and orderZones have
// placed in the zone graph (a project of one zone has nothing to rank, and its
// zone stays at rank 0).
func zoneMap(groups, empties []*zoneGroup, links []zoneLink, opts Options) *ZoneMap {
	all := append(append([]*zoneGroup(nil), groups...), empties...)
	if len(all) == 0 {
		return nil
	}
	// Lanes: one per colour, in the order their earliest zone comes in the
	// zone graph, the average depth breaking ties.
	type lane struct {
		color      string
		zones      []*zoneGroup
		first      int
		mean       float64
		cols       [][]*zoneGroup
		x, w, maxH float64
	}
	byColor := map[string]*lane{}
	var lanes []*lane
	for _, z := range all {
		key := strings.ToLower(z.color)
		l := byColor[key]
		if l == nil {
			l = &lane{color: z.color, first: math.MaxInt}
			byColor[key] = l
			lanes = append(lanes, l)
		}
		l.zones = append(l.zones, z)
	}
	empty := map[*zoneGroup]bool{}
	for _, z := range empties {
		empty[z] = true
	}
	for _, l := range lanes {
		n := 0
		for _, z := range l.zones {
			if empty[z] {
				continue
			}
			l.first = min(l.first, z.rank)
			l.mean += float64(z.rank)
			n++
		}
		if n > 0 {
			l.mean /= float64(n)
		} else {
			l.mean = math.MaxFloat64
		}
	}
	sort.SliceStable(lanes, func(a, b int) bool {
		if lanes[a].first != lanes[b].first {
			return lanes[a].first < lanes[b].first
		}
		return lanes[a].mean < lanes[b].mean
	})
	laneOf := map[*zoneGroup]int{}
	for i, l := range lanes {
		for _, z := range l.zones {
			laneOf[z] = i
		}
	}

	// Inside a lane, a zone stands one column past the deepest zone of the
	// same lane it depends on. Only links that go down the zone graph count:
	// the ones rankZones dropped to break a cycle would make one here too.
	local := make(map[*zoneGroup]int, len(all))
	inLane := make(map[*zoneGroup][]*zoneGroup)
	for _, k := range links {
		a, b := groups[k.from], groups[k.to]
		if laneOf[a] == laneOf[b] && a.rank < b.rank {
			inLane[b] = append(inLane[b], a)
		}
	}
	for _, l := range lanes {
		zs := append([]*zoneGroup(nil), l.zones...)
		sort.SliceStable(zs, func(a, b int) bool { return zs[a].rank < zs[b].rank })
		last := 0
		for _, z := range zs {
			for _, up := range inLane[z] {
				local[z] = max(local[z], local[up]+1)
			}
			last = max(last, local[z])
		}
		l.cols = make([][]*zoneGroup, last+1)
		for _, z := range l.zones {
			l.cols[local[z]] = append(l.cols[local[z]], z)
		}
	}

	// Every column of every lane, left to right, ordered top to bottom by the
	// barycentre of what each zone exchanges with — the empty zones, which
	// exchange nothing, at the bottom of their column.
	var columns [][]*zoneGroup
	for _, l := range lanes {
		columns = append(columns, l.cols...)
	}
	colLen := make(map[*zoneGroup]float64, len(all))
	for _, c := range columns {
		for _, z := range c {
			colLen[z] = float64(len(c))
		}
	}
	place := make(map[*zoneGroup]float64, len(all))
	for _, c := range columns {
		sort.SliceStable(c, func(a, b int) bool { return c[a].order < c[b].order })
		for i, z := range c {
			place[z] = float64(i)
		}
	}
	near := make(map[*zoneGroup][]*zoneGroup)
	for _, k := range links {
		a, b := groups[k.from], groups[k.to]
		near[a] = append(near[a], b)
		near[b] = append(near[b], a)
	}
	for pass := 0; pass < 6; pass++ {
		for ci := range columns {
			c := columns[ci]
			if pass%2 == 1 {
				c = columns[len(columns)-1-ci]
			}
			key := make(map[*zoneGroup]float64, len(c))
			for i, z := range c {
				key[z] = float64(i)
				if empty[z] {
					key[z] = math.MaxFloat64
					continue
				}
				if ns := near[z]; len(ns) > 0 {
					sum := 0.0
					for _, n := range ns {
						sum += place[n] / colLen[n]
					}
					// Compared as a share of the column's height, so a tall
					// column and a short one meet in the middle.
					key[z] = sum / float64(len(ns)) * float64(len(c))
				}
			}
			sort.SliceStable(c, func(a, b int) bool { return key[c[a]] < key[c[b]] })
			for i, z := range c {
				place[z] = float64(i)
			}
		}
	}

	// Sizes. A card is as wide as its name and a little taller the more its
	// zone holds, so a glance tells the big zones from the small ones.
	most := 1
	for _, z := range all {
		most = max(most, len(z.nodes))
	}
	size := func(z *zoneGroup) (w, h float64) {
		name := z.name
		if name == "" {
			name = z.id
		}
		if name == "" {
			name = "Zone par défaut"
		}
		w = mapChipPad + LabelWidth(name, opts.CharScale)*1.06*MapFont/12
		w = math.Min(math.Max(w, mapChipMinW), mapChipMaxW)
		h = mapChipH + mapChipGrow*math.Sqrt(float64(len(z.nodes))/float64(most))
		return math.Round(w), math.Round(h)
	}

	m := &ZoneMap{}
	type box struct{ x, y, w, h float64 }
	boxes := make(map[*zoneGroup]*box, len(all))
	heights := make([]float64, len(columns))
	tallest := 0.0
	for ci, c := range columns {
		for i, z := range c {
			w, h := size(z)
			boxes[z] = &box{w: w, h: h}
			if i > 0 {
				heights[ci] += mapRowGap
			}
			heights[ci] += h
		}
		tallest = math.Max(tallest, heights[ci])
	}
	x, ci := 0.0, 0
	for li, l := range lanes {
		if li > 0 {
			x += mapLaneGap
		}
		l.x = x
		for _, c := range l.cols {
			w := 0.0
			for _, z := range c {
				w = math.Max(w, boxes[z].w)
			}
			y := mapHeadGap + (tallest-heights[ci])/2
			for _, z := range c {
				b := boxes[z]
				b.x, b.y = x, y
				y += b.h + mapRowGap
			}
			x += w + mapColGap
			ci++
		}
		l.w = x - mapColGap - l.x
	}
	m.Width = x - mapColGap
	m.Height = mapHeadGap + tallest

	for _, l := range lanes {
		m.Lanes = append(m.Lanes, MapLane{Color: l.color, X: l.x, Y: 0, W: l.w, Zones: len(l.zones)})
	}
	for _, z := range all {
		b := boxes[z]
		m.Zones = append(m.Zones, MapZone{ID: z.id, Lane: laneOf[z], X: b.x, Y: b.y, W: b.w, H: b.h})
	}

	// One line per pair, from the side of one card facing the other. A link
	// running back up the project leaves by the left and arrives by the right,
	// so it still meets each card on the side it comes from.
	for _, k := range links {
		a, b := boxes[groups[k.from]], boxes[groups[k.to]]
		var from, to Point
		if b.x >= a.x+a.w {
			from, to = Point{X: a.x + a.w, Y: a.y + a.h/2}, Point{X: b.x, Y: b.y + b.h/2}
		} else {
			from, to = Point{X: a.x, Y: a.y + a.h/2}, Point{X: b.x + b.w, Y: b.y + b.h/2}
		}
		m.Links = append(m.Links, ZoneLink{
			From: groups[k.from].id, To: groups[k.to].id, Count: k.weight,
			Points: []Point{from, to},
		})
	}
	return m
}
