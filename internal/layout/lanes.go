package layout

// The zones' columns grouped into lanes by colour.
//
// A colour is the one thing a DSS project's authors set on a zone to say what
// kind of zone it is — sources, staging, entities, aggregates — and a project of
// thirty zones reads by those kinds before it reads by zone. Ranked alone, the
// zone graph scatters a kind across whatever depths its zones happen to have: a
// staging zone fed straight from a source stands beside the base tables, and
// the others two columns on. A lane gives each colour a run of adjacent columns
// of its own, under one header, so the project reads left to right as its kinds
// and then, inside a lane, as the chain its zones form.
//
// Lanes only replace ranks: once a zone's rank is its column across all lanes,
// ordering, placement and link routing run exactly as they do without them.

import (
	"math"
	"sort"
	"strings"
)

// Lane is one colour's run of columns, in flow space. X and W span its boxes;
// Y is the top of the band its header is written in, above every box, and H
// runs from there to the bottom of the arrangement.
type Lane struct {
	Color string `json:"color,omitempty"`
	// Name is the word every one of the lane's zone names starts with —
	// SRC_SPI and SRC_ULIS make SRC — or "" when they do not share one. DSS has
	// no name for a colour; this is read off the names, never invented.
	Name  string  `json:"name,omitempty"`
	Zones int     `json:"zones"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

type laneGroup struct {
	color string
	zones []*zoneGroup
	first int     // the shallowest rank among its zones
	mean  float64 // their average rank, which breaks ties on first
}

// laneZones groups the zones into lanes and rewrites every zone's rank as its
// column across all of them, or leaves the ranks alone and returns nil when the
// colours do not sort the zones into kinds: one colour for the whole project,
// or a colour per zone, says nothing a lane could show.
func laneZones(groups []*zoneGroup, links []zoneLink) []*laneGroup {
	byColor := map[string]*laneGroup{}
	var lanes []*laneGroup
	shared := false
	for _, z := range groups {
		key := strings.ToLower(z.color)
		l := byColor[key]
		if l == nil {
			l = &laneGroup{color: z.color, first: math.MaxInt}
			byColor[key] = l
			lanes = append(lanes, l)
		} else {
			shared = true
		}
		l.zones = append(l.zones, z)
	}
	if len(lanes) < 2 || !shared {
		return nil
	}

	// Lanes in the order their earliest zone comes in the zone graph: the
	// sources' lane is the one that starts first.
	for _, l := range lanes {
		for _, z := range l.zones {
			l.first = min(l.first, z.rank)
			l.mean += float64(z.rank)
		}
		l.mean /= float64(len(l.zones))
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
			z.lane = i
		}
	}

	// Inside a lane a zone stands one column past the deepest zone of the same
	// lane it depends on. Only links going down the zone graph count: the ones
	// rankZones dropped to break a cycle would make one here too.
	within := map[*zoneGroup][]*zoneGroup{}
	for _, k := range links {
		a, b := groups[k.from], groups[k.to]
		if laneOf[a] == laneOf[b] && a.rank < b.rank {
			within[b] = append(within[b], a)
		}
	}
	local := map[*zoneGroup]int{}
	offset := 0
	for _, l := range lanes {
		zs := append([]*zoneGroup(nil), l.zones...)
		sort.SliceStable(zs, func(a, b int) bool { return zs[a].rank < zs[b].rank })
		last := 0
		for _, z := range zs {
			for _, up := range within[z] {
				local[z] = max(local[z], local[up]+1)
			}
			last = max(last, local[z])
		}
		for _, z := range l.zones {
			z.rank = offset + local[z]
		}
		offset += last + 1
	}
	return lanes
}

// laneBoxes measures the lanes once the boxes are placed, the arrangement having
// been moved down by LaneHead to leave their headers a band of their own.
func laneBoxes(lanes []*laneGroup, height float64, opts Options) []Lane {
	out := make([]Lane, 0, len(lanes))
	for _, l := range lanes {
		x0, x1 := math.Inf(1), math.Inf(-1)
		for _, z := range l.zones {
			x0 = math.Min(x0, z.x)
			x1 = math.Max(x1, z.x+z.width(opts))
		}
		out = append(out, Lane{
			Color: l.color, Name: laneName(l.zones), Zones: len(l.zones),
			X: x0, Y: 0, W: x1 - x0, H: height,
		})
	}
	return out
}

// laneName is the first word every zone name of the lane starts with, the
// separators DSS names are written with marking where a word ends.
func laneName(zones []*zoneGroup) string {
	name := ""
	for i, z := range zones {
		word := z.name
		if cut := strings.IndexAny(word, "_- ."); cut >= 0 {
			word = word[:cut]
		}
		if word == "" {
			return ""
		}
		if i == 0 {
			name = word
		} else if !strings.EqualFold(word, name) {
			return ""
		}
	}
	return name
}
