package layout

// Zone links are bundled. Everything leaving a zone by the same side runs out
// of it as one level stroke and opens into its branches a little way out, and
// everything reaching a zone gathers into one level stroke before entering it.
// A zone feeding five then reads as one stroke that opens into five, the way a
// river opens into its delta, rather than as five curves leaving one point and
// lying on top of each other until they happen to part.
//
// The bundles stay level, at the height of the zone they belong to. Gathered at
// the mean height of their far ends instead, they pinch into a knot in the
// middle of the gap and still have to travel to their box afterwards.
//
// Every point a link passes through is a place where its curve runs level, and
// the renderer joins them with curves that leave and arrive level. A link
// therefore leaves its box on a short level run, and arrives on another: its
// arrowhead sits flat on a straight stretch, pointing exactly where the line
// does.
//
// In the gap between two columns a link passes, in order: the level run out of
// its box, the point where its source's bundle has gathered (if the source has
// several links that way), the point where its target's bundle gathers (if the
// target has several), and the level run into the target. A link skipping a
// column crosses it level, through the gap between two boxes.

import "math"

// The places along a gap, as shares of its width from the side the link comes
// from: where a link alone stops running level out of its box, where a bundle
// leaving a zone opens, where a bundle reaching a zone has gathered, and where a
// link alone starts running level into its box. A link alone still arrives on
// a level stretch, which is what its arrowhead lies on.
const (
	bundleLeave   = 0.1
	bundleSplit   = 0.28
	bundleGather  = 0.72
	bundleArrive  = 0.88
	bundleMinimum = 2 // links a bundle needs to be drawn as one
)

type bundleKey struct {
	zone, step int
}

// linkCourse is a link before its bundles are known: its two ends, and the
// columns it visits with the height it crosses each at.
type linkCourse struct {
	step       int
	start, end Point
	// cross holds, for each column crossed on the way, its near and far edge in
	// the direction of travel and the height the link crosses it at.
	cross []crossing
}

type crossing struct {
	near, far, y float64
}

// routeZoneLinks lays out every link at once, since a link's bundles depend on
// the others leaving its source and reaching its target: a zone with a single
// link that way has no bundle to open or gather. The result is indexed like
// links.
func routeZoneLinks(groups []*zoneGroup, links []zoneLink, byRank [][]*zoneGroup, opts Options) [][]Point {
	out := make([][]Point, len(links))
	courses := make([]*linkCourse, len(links))
	leaving := map[bundleKey]int{}
	reaching := map[bundleKey]int{}

	for i, l := range links {
		a, b := groups[l.from], groups[l.to]
		step := direction(a, b)
		if step == 0 {
			out[i] = []Point{anchor(a, b, opts), anchor(b, a, opts)}
			continue
		}
		c := &linkCourse{step: step, start: anchor(a, b, opts), end: anchor(b, a, opts)}
		if step < 0 {
			c.start.Y += math.Min(opts.ZoneBackShift, a.height(opts)/4)
			c.end.Y += math.Min(opts.ZoneBackShift, b.height(opts)/4)
		}
		for r := a.rank + step; r != b.rank; r += step {
			column := byRank[r]
			if len(column) == 0 {
				continue
			}
			left, right := columnEdges(column, opts)
			mid := (left + right) / 2
			want := c.start.Y + (c.end.Y-c.start.Y)*(mid-c.start.X)/(c.end.X-c.start.X)
			// Measured off the boxes as the ends are, so that a link passing a
			// column and one stopping at it see the same gap, and open or
			// gather at the same place.
			near, far := left-opts.ZoneLinkGap, right+opts.ZoneLinkGap
			if step < 0 {
				near, far = far, near
			}
			c.cross = append(c.cross, crossing{near: near, far: far, y: freeLane(column, want, opts)})
		}
		courses[i] = c
		leaving[bundleKey{l.from, step}]++
		reaching[bundleKey{l.to, step}]++
	}

	for i, c := range courses {
		if c == nil {
			continue
		}
		l := links[i]
		away := leaving[bundleKey{l.from, c.step}]
		into := reaching[bundleKey{l.to, c.step}]

		// The level stretches the link runs through, in order, and the gaps
		// between them. Each gap holds the link's vertical travel.
		type level struct{ from, to, y float64 }
		levels := []level{{c.start.X, c.start.X, c.start.Y}}
		for _, x := range c.cross {
			levels = append(levels, level{x.near, x.far, x.y})
		}
		levels = append(levels, level{c.end.X, c.end.X, c.end.Y})

		points := []Point{c.start}
		last := len(levels) - 2
		for k := 0; k <= last; k++ {
			x0, x1 := levels[k].to, levels[k+1].from
			at := func(share float64) float64 { return x0 + (x1-x0)*share }
			if k == 0 {
				// A bundle leaves level as far as where it opens; a link alone
				// only far enough to leave its box square.
				until := bundleLeave
				if away >= bundleMinimum {
					until = bundleSplit
				}
				points = append(points, Point{X: at(until), Y: c.start.Y})
			}
			if k == last {
				from := bundleArrive
				if into >= bundleMinimum {
					from = bundleGather
				}
				points = append(points, Point{X: at(from), Y: c.end.Y})
			} else {
				next := levels[k+1]
				points = append(points, Point{X: next.from, Y: next.y}, Point{X: next.to, Y: next.y})
			}
		}
		out[i] = append(points, c.end)
	}
	return out
}
