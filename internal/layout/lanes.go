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
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Lane is one colour's run of columns, in flow space. X and W span its boxes;
// Y is the top of the band its header is written in, above every box, and H
// runs from there to the bottom of the arrangement.
type Lane struct {
	Color string `json:"color,omitempty"`
	// Name is the word every one of the lane's zone names starts with —
	// SRC_SPI and SRC_ULIS make SRC — or "" when they do not share one. DSS has
	// no name for a colour; this is read off the names, never invented.
	Name string `json:"name,omitempty"`
	// Index is the lane's place among the project's lanes. A subflow keeps only
	// the lanes it crosses, and the default header ("Étape 3") has to go on
	// saying 3 there rather than count again from 1.
	Index int     `json:"index"`
	Zones int     `json:"zones"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

type laneGroup struct {
	color string
	index int    // the lane's place among the project's lanes
	name  string // what the project's lane is called, when a frame says
	named bool   // the frame spoke: name is final, empty or not
	zones []*zoneGroup
	first int     // the shallowest rank among its zones
	mean  float64 // their average rank, which breaks ties on first
}

// laneZones groups the zones into lanes and rewrites every zone's rank as its
// column across all of them, or leaves the ranks alone and returns nil when the
// colours do not sort the zones into kinds: one colour for the whole project,
// or a colour per zone, says nothing a lane could show.
//
// A subflow is laid out with the lanes of the project it was cut from
// (Options.LaneFrame) rather than asked again: three zones of three colours are
// no kinds on their own, but they are still the sources, the staging and the
// entities of the project they came from, and the headers say so.
func laneZones(groups []*zoneGroup, links []zoneLink, frame []Lane) []*laneGroup {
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
	if len(frame) == 0 && (len(lanes) < 2 || !shared) {
		return nil
	}
	if len(frame) > 0 {
		framed := map[string]int{}
		for i, f := range frame {
			framed[strings.ToLower(f.Color)] = i
		}
		unknown := len(frame)
		for _, l := range lanes {
			if i, ok := framed[strings.ToLower(l.color)]; ok {
				l.index, l.name, l.named = i, frame[i].Name, true
			} else {
				// A colour the project's lanes do not know, which only a
				// graph changed since can bring: it stands after them.
				l.index = unknown
				unknown++
			}
		}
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
		if len(frame) > 0 && lanes[a].index != lanes[b].index {
			return lanes[a].index < lanes[b].index
		}
		if lanes[a].first != lanes[b].first {
			return lanes[a].first < lanes[b].first
		}
		return lanes[a].mean < lanes[b].mean
	})
	laneOf := map[*zoneGroup]int{}
	for i, l := range lanes {
		if len(frame) == 0 {
			l.index = i
		}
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
	for i, l := range lanes {
		x0, x1 := math.Inf(1), math.Inf(-1)
		for _, z := range l.zones {
			x0 = math.Min(x0, z.x)
			x1 = math.Max(x1, z.x+z.width(opts))
		}
		// The last lane has no next header to run on to, so its own width is
		// all its header gets.
		w := x1 - x0
		if i == len(lanes)-1 {
			w = math.Max(w, opts.laneMin)
		}
		name := l.name
		if !l.named {
			name = laneName(l.zones)
		}
		out = append(out, Lane{
			Color: l.color, Name: name, Index: l.index, Zones: len(l.zones),
			X: x0, Y: 0, W: w, H: height,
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

// What flow.js's _drawLanes writes, in screen pixels: the header is set in the
// mono at laneFont with laneTrack of letter-spacing, a marker and a gap before
// the name, the count after it, and the next header LANE.GAP further on. A
// change to LANE there belongs here.
const (
	laneFont     = 11.0
	laneTrack    = 0.06
	laneMarker   = 6.0 + 8.0
	laneCountGap = 12.0
	laneGap      = 16.0
	// laneRefView is the window width the fit is assumed to draw the project
	// in: the headers keep their size on screen while a lane's width shrinks
	// with the zoom, so a width in flow units has to be asked for at some zoom.
	laneRefView = 1600.0
	// laneBudget is the share of that window the headers may take between
	// them. Past it the pitch asked for grows faster than the window it is
	// asked in, and nothing is asked.
	laneBudget = 0.85
)

// laneHeaderPx is the room the header of lane i asks for on screen: the name
// the user gave the lane, the word its zones share or, failing both, the place
// flow.js gives it (laneName there), then the count and the gap to the next header.
func laneHeaderPx(l *laneGroup, given map[string]string) float64 {
	name := given[strings.ToLower(l.color)]
	if name == "" && l.named {
		name = l.name
	}
	if name == "" && !l.named {
		name = laneName(l.zones)
	}
	if name == "" {
		name = fmt.Sprintf("Étape %d", l.index+1)
	}
	em := laneFont * (0.61 + laneTrack)
	chars := utf8.RuneCountInString(name) + len(strconv.Itoa(len(l.zones)))
	return laneMarker + laneCountGap + laneGap + float64(chars)*em
}

// fitLaneHeaders widens the lanes' pitch until the longest header fits in a
// lane at the fitted zoom, and returns that pitch. It is one width for every
// lane — the headers stand in a row, and lanes of unequal width under names of
// the same size read as a mistake — and it only ever pushes a lane's successor
// further, never changes a box.
//
// The fit zoom depends on the width the pitch widens, so the width is asked
// for again at the zoom the last one gave, a few times over. Where the headers
// alone would take most of the window (laneBudget) nothing is asked: that is no lane
// layout, and the pitch would grow without end.
func fitLaneHeaders(lanes []*laneGroup, groups []*zoneGroup, opts Options) float64 {
	need := 0.0
	for _, l := range lanes {
		need = math.Max(need, laneHeaderPx(l, opts.LaneNames))
	}
	if need*float64(len(lanes)) >= laneBudget*laneRefView {
		return 0
	}
	extent := func() float64 {
		w := 0.0
		for _, z := range groups {
			w = math.Max(w, z.x+z.width(opts))
		}
		return w
	}
	// Each pass closes a share of the gap that is the headers' share of the
	// window, so the nearer the budget the more passes: until it moves by less
	// than a percent.
	for range 24 {
		want := need * extent() / laneRefView
		settled := math.Abs(want-opts.laneMin) < 0.01*want
		opts.laneMin = want
		placeZones(groups, opts)
		if settled {
			break
		}
	}
	return opts.laneMin
}
