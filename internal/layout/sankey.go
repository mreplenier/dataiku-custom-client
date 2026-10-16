package layout

// The zones are placed, and what runs between them drawn, the way a Sankey
// diagram is: each link a ribbon as thick as what it carries, leaving its zone
// from a slot of its own along the side and reaching the next in another.
//
// A ribbon is only clean if the placement is made for it. Drawn between boxes
// placed for some other reason, ribbons fan out of one zone at slopes nothing
// chose, cross each other right where they leave, and one skipping a column
// squeezes through whatever gap happens to be there. So the placement here is
// the ribbons' own, in the three steps a layered drawing takes:
//
//	order   which zone stands above which in a column, chosen with the
//	        ribbons skipping that column among them, to cross as little as
//	        possible;
//	place   how high each one stands: as near level with what it exchanges
//	        with as the boxes around it allow — exactly, as a least-squares
//	        problem, not by nudging;
//	widen   how far apart the columns are: as far as the steepest ribbon
//	        between them needs to turn without standing on end.
//
// A ribbon skipping a column is a passage there: an item of that column like a
// box, as tall as the ribbon, ordered and placed with the boxes. The gap it
// runs through is then made for it, rather than looked for afterwards.

import (
	"math"
	"sort"
)

// skItem is one thing standing in a column: a zone's box, or a ribbon passing
// through.
type skItem struct {
	zone *zoneGroup // nil for a passage
	rank int
	h, y float64
	pos  float64 // ordering key while ordering, index in the column after
	mid  float64 // the index of the middle of its column
	segs []*skSeg
}

// skSeg is a ribbon's run between two adjacent columns, from u to v in its
// direction of travel. offU and offV are where its centre meets each end,
// relative to that item's top.
type skSeg struct {
	ribbon     *skRibbon
	u, v       *skItem
	w          float64
	offU, offV float64
}

type skRibbon struct {
	link  zoneLink
	width float64
	back  bool
	chain []*skItem
}

type sankey struct {
	opts    Options
	cols    [][]*skItem
	ribbons []*skRibbon
	level   []*skRibbon // between two zones of one column
	left    []float64   // each column's x span, once widened
	right   []float64

	axis float64 // the height the columns are centred on
	hold float64 // how strongly an item is held to its packed place
}

func layoutSankey(groups []*zoneGroup, links []zoneLink, opts Options) *sankey {
	last := 0
	for _, z := range groups {
		last = max(last, z.rank)
	}
	for _, z := range groups {
		z.ribbonH = 0
	}
	opts = ribbonScale(groups, opts)
	widths := ribbonWidths(links, opts)
	growBoxes(groups, links, widths, opts)
	sk := &sankey{opts: opts, cols: make([][]*skItem, last+1)}
	box := make([]*skItem, len(groups))
	for _, z := range groups {
		it := &skItem{zone: z, rank: z.rank, h: z.height(opts)}
		box[z.idx] = it
		sk.cols[z.rank] = append(sk.cols[z.rank], it)
	}

	for i, l := range links {
		a, b := groups[l.from], groups[l.to]
		r := &skRibbon{link: l, width: widths[i], back: b.rank < a.rank}
		if a.rank == b.rank {
			r.chain = []*skItem{box[a.idx], box[b.idx]}
			sk.level = append(sk.level, r)
			continue
		}
		step := 1
		if r.back {
			step = -1
		}
		prev := box[a.idx]
		r.chain = append(r.chain, prev)
		for k := a.rank + step; k != b.rank; k += step {
			p := &skItem{rank: k, h: r.width}
			sk.cols[k] = append(sk.cols[k], p)
			sk.join(r, prev, p)
			prev = p
			r.chain = append(r.chain, p)
		}
		sk.join(r, prev, box[b.idx])
		r.chain = append(r.chain, box[b.idx])
		sk.ribbons = append(sk.ribbons, r)
	}

	for _, column := range sk.cols {
		for _, it := range column {
			it.mid = float64(len(column)-1) / 2
		}
	}
	sk.order()
	sk.place()
	sizeTitles(groups, opts, sk.height())
	sk.widen()
	for _, column := range sk.cols {
		for i, it := range column {
			if it.zone != nil {
				it.zone.y = it.y
				it.zone.order = i
			}
		}
	}
	return sk
}

// runs is every segment once, in a stable order.
func (sk *sankey) runs() []*skSeg {
	var out []*skSeg
	for _, column := range sk.cols {
		for _, it := range column {
			for _, s := range it.segs {
				if s.u == it {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// ribbonScale grows the ribbons' sizes, and the gaps they run in, with the
// project's boxes.
//
// They are tuned for zones of a few objects, which is what most zones are. A
// project of zones holding hundreds of objects each has boxes ten times
// larger, its map is drawn ten times smaller, and ribbons of the same size in
// flow units come out as hairlines between boxes a few pixels apart. Scaled
// with the boxes, its map looks the way a small one's does.
//
// With the boxes' size — the square root of their area, since a zone of many
// parallel chains is tall and narrow, and scaled by its height alone its
// ribbons were slabs a quarter as tall as it and wider than it — and their
// median, so that one huge zone does not inflate every ribbon of a project of
// small ones. And not with the tallest column: scaled with that, a project of
// forty small zones had its gaps grown four times over, which made the column
// taller still, and its map came out as a few white strips lost in the space
// between them.
func ribbonScale(groups []*zoneGroup, opts Options) Options {
	sizes := make([]float64, 0, len(groups))
	for _, z := range groups {
		w := math.Max(z.res.Width+2*opts.ZonePad, opts.ZoneMinW)
		sizes = append(sizes, math.Sqrt(w*z.height(opts)))
	}
	if len(sizes) == 0 {
		return opts
	}
	sort.Float64s(sizes)
	f := math.Max(1, sizes[len(sizes)/2]/opts.ZoneRibbonRef)
	opts.ZoneRibbonUnit *= f
	opts.ZoneRibbonMax *= f
	opts.ZoneGapX *= f
	opts.ZoneGapXMax *= f
	opts.ZoneGapY *= f
	return opts
}

func (sk *sankey) join(r *skRibbon, u, v *skItem) {
	s := &skSeg{ribbon: r, u: u, v: v, w: float64(r.link.weight), offU: u.h / 2, offV: v.h / 2}
	u.segs = append(u.segs, s)
	v.segs = append(v.segs, s)
}

// ribbonWidths gives every link its thickness, on one scale for the whole
// project: ZoneRibbonUnit for one dependency, a unit more each time the count
// is multiplied by four, up to ZoneRibbonMax. So two ribbons as thick carry as
// much wherever they are, and the heaviest is still a ribbon rather than a
// slab between two boxes.
//
// Logarithmic rather than proportional, because of what a real project
// carries: one pair of zones exchanging two hundred datasets beside pairs
// exchanging one. Proportional, with a ceiling for the heavy one, left every
// other ribbon at a floor a fortieth of its width — a hairline at the zoom
// the map is seen at.
//
// The ribbons on a side of a box always fit on it, within ZoneRibbonShare of
// its height, and it is the box that makes room (see growBoxes) rather than
// the ribbons that give way. Shrunk to fit the most crowded side instead, a
// referential read by thirty zones set the scale for the whole project, and
// every ribbon in it was a hairline.
func ribbonWidths(links []zoneLink, opts Options) []float64 {
	out := make([]float64, len(links))
	for i, l := range links {
		out[i] = math.Min(opts.ZoneRibbonUnit*(1+math.Log2(float64(max(l.weight, 1)))/2), opts.ZoneRibbonMax)
	}
	return out
}

// growBoxes makes each box tall enough for the ribbons on either side of it,
// as a Sankey diagram's nodes are: a zone read by thirty others stands taller
// than one read by two. What it holds is centred in the room it gains.
func growBoxes(groups []*zoneGroup, links []zoneLink, widths []float64, opts Options) {
	type side struct {
		zone  int
		right bool
	}
	stacked := map[side]float64{}
	for i, l := range links {
		a, b := groups[l.from], groups[l.to]
		if a.rank == b.rank {
			continue
		}
		forward := b.rank > a.rank
		stacked[side{l.from, forward}] += widths[i]
		stacked[side{l.to, !forward}] += widths[i]
	}
	for s, total := range stacked {
		z := groups[s.zone]
		z.ribbonH = math.Max(z.ribbonH, total/opts.ZoneRibbonShare)
	}
}

// ---- order ----

// order sorts each column by the weighted mean position of what its items
// exchange with in the column before (on the way down) or after (on the way
// up), and keeps whichever arrangement crossed the least. It is the barycentre
// heuristic of a layered drawing, with passages as its dummy nodes.
func (sk *sankey) order() {
	for _, column := range sk.cols {
		for i, it := range column {
			it.pos = float64(i)
		}
	}
	best, bestOrder := math.Inf(1), sk.snapshot()
	for pass := 0; pass < 8; pass++ {
		for r := 1; r < len(sk.cols); r++ {
			sk.sortBy(r, r-1)
		}
		for r := len(sk.cols) - 2; r >= 0; r-- {
			sk.sortBy(r, r+1)
		}
		if c := sk.crossings(); c < best {
			best, bestOrder = c, sk.snapshot()
		}
	}
	for r, column := range bestOrder {
		sk.cols[r] = column
		for i, it := range column {
			it.pos = float64(i)
		}
	}
	sk.sift()
	sk.exhaust()
}

// sift takes each item in turn out of its column and puts it back wherever
// crosses least, until no move uncrosses anything. The barycentres settle on
// an order that is best on average, and a hub — a referential read by every
// zone of the next column — is exactly where the average misleads: it is
// pulled to the middle, where its ribbons cross everyone else's. A project has
// few enough zones that trying every place for every one costs nothing.
func (sk *sankey) sift() {
	gaps := sk.gaps()
	// Moving an item within its column changes only the two gaps beside it.
	local := func(r int) float64 {
		c := 0.0
		if r > 0 {
			c += crossingsIn(gaps[r-1])
		}
		if r < len(gaps) {
			c += crossingsIn(gaps[r])
		}
		return c
	}
	for improved := true; improved; {
		improved = false
		for r := range sk.cols {
			crossed := local(r)
			for _, it := range append([]*skItem(nil), sk.cols[r]...) {
				column := sk.cols[r]
				from := int(it.pos)
				bestAt, best := from, crossed
				rest := append(append([]*skItem(nil), column[:from]...), column[from+1:]...)
				for at := 0; at <= len(rest); at++ {
					if at == from {
						continue
					}
					sk.cols[r] = insertAt(rest, at, it)
					sk.reindex(r)
					if c := local(r); c < best-1e-9 {
						bestAt, best = at, c
					}
				}
				sk.cols[r] = insertAt(rest, bestAt, it)
				sk.reindex(r)
				if best < crossed-1e-9 {
					crossed, improved = best, true
				}
			}
		}
	}
}

// exhaust tries every order of every column, and keeps the one that crosses
// least if it beats what the heuristics found. A project's zone graph is small
// — a dozen zones in three or four columns — and there an exact answer is a
// few thousand arrangements away, most of them cut short: the gaps are
// counted column by column as the search goes, and one that already crosses
// as much as the best so far is not followed further. Past a budget the search
// stops and keeps the best it has seen, which is never worse than where it
// started.
func (sk *sankey) exhaust() {
	const limit = 100000
	// Past a few columns of a dozen items the arrangements number in the
	// billions, and a search cut off after a hundred thousand of them has
	// only tried reorderings of the first column: it costs a tenth of a
	// second and never finds anything the sifting did not.
	space := 1.0
	for _, column := range sk.cols {
		for k := 2; k <= len(column); k++ {
			space *= float64(k)
		}
		if space > 10*limit {
			return
		}
	}
	gaps := sk.gaps()
	cross := func(g int) float64 { return crossingsIn(gaps[g]) }
	best := 0.0
	for g := range gaps {
		best += cross(g)
	}
	bestOrder := sk.snapshot()
	budget := limit
	var search func(r int, partial float64)
	search = func(r int, partial float64) {
		if r == len(sk.cols) {
			best, bestOrder = partial, sk.snapshot()
			return
		}
		column := sk.cols[r]
		var permute func(k int)
		permute = func(k int) {
			if budget <= 0 {
				return
			}
			if k == len(column) {
				budget--
				sk.reindex(r)
				p := partial
				if r > 0 {
					p += cross(r - 1)
				}
				if p < best {
					search(r+1, p)
				}
				return
			}
			for i := k; i < len(column); i++ {
				column[k], column[i] = column[i], column[k]
				permute(k + 1)
				column[k], column[i] = column[i], column[k]
			}
		}
		permute(0)
		sk.reindex(r)
	}
	search(0, 0)
	for r, column := range bestOrder {
		sk.cols[r] = column
		sk.reindex(r)
	}
}

func insertAt(rest []*skItem, at int, it *skItem) []*skItem {
	out := make([]*skItem, 0, len(rest)+1)
	out = append(out, rest[:at]...)
	out = append(out, it)
	return append(out, rest[at:]...)
}

func (sk *sankey) reindex(r int) {
	for i, it := range sk.cols[r] {
		it.pos = float64(i)
	}
}

func (sk *sankey) snapshot() [][]*skItem {
	out := make([][]*skItem, len(sk.cols))
	for r, column := range sk.cols {
		out[r] = append([]*skItem(nil), column...)
	}
	return out
}

func (sk *sankey) sortBy(r, toward int) {
	column := sk.cols[r]
	key := make(map[*skItem]float64, len(column))
	for _, it := range column {
		var sum, total float64
		for _, s := range it.segs {
			other := s.v
			if other == it {
				other = s.u
			}
			if other.rank == toward {
				sum += other.pos * s.w
				total += s.w
			}
		}
		key[it] = it.pos
		if total > 0 {
			key[it] = sum / total
		}
	}
	sort.SliceStable(column, func(a, b int) bool { return key[column[a]] < key[column[b]] })
	for i, it := range column {
		it.pos = float64(i)
	}
}

// crossings counts the pairs of ribbons that cross between two columns,
// weighted by what each carries: two heavy ribbons crossing is a worse picture
// than two hairlines.
func (sk *sankey) crossings() float64 {
	total := 0.0
	for _, segs := range sk.gaps() {
		total += crossingsIn(segs)
	}
	return total
}

// gaps is the runs between each column and the next.
func (sk *sankey) gaps() [][]*skSeg {
	gaps := make([][]*skSeg, max(len(sk.cols)-1, 0))
	for _, s := range sk.runs() {
		g := min(s.u.rank, s.v.rank)
		gaps[g] = append(gaps[g], s)
	}
	return gaps
}

// The count carries a small second term: how far each run climbs, in places
// from the middle of its column, squared. It never outweighs a crossing, and
// among orders that cross as much it picks the one whose ribbons run most
// level — of two arrangements of a hub, the one with its ribbons fanned
// around it rather than all thrown to one side.
func crossingsIn(segs []*skSeg) float64 {
	ends := func(s *skSeg) (float64, float64) {
		if s.u.rank < s.v.rank {
			return s.u.pos, s.v.pos
		}
		return s.v.pos, s.u.pos
	}
	total := 0.0
	for _, s := range segs {
		climb := (s.u.pos - s.u.mid) - (s.v.pos - s.v.mid)
		total += 1e-3 * s.w * climb * climb
	}
	for i := range segs {
		a0, a1 := ends(segs[i])
		for j := i + 1; j < len(segs); j++ {
			b0, b1 := ends(segs[j])
			if (a0-b0)*(a1-b1) < 0 {
				total += segs[i].w * segs[j].w
			}
		}
	}
	return total
}

// ---- place ----

// place sets every item's height so that ribbons run as level as they can,
// in columns that still stand as columns.
//
// What is minimised is the sum, over every run between two columns, of its
// weight times the square of how far its two ends are apart in y — subject to
// the order chosen and to the gaps between the items of a column. Taken one
// column at a time with the others held, that is a weighted isotonic
// regression, which pool-adjacent-violators solves exactly; sweeping the
// columns in turn converges on the whole. The ribbons' slots along the sides
// depend on where their far ends are, so they are recomputed on every sweep.
//
// Levelness alone makes for a strange balance. A column opens voids wherever
// that straightens a ribbon, so its boxes come out at irregular intervals; a
// short column drifts to whichever end its links pull it to, so the picture
// is heavy at one corner; and a zone linked to nothing has no say at all. So
// every item is also held, more weakly, to where it would stand in its column
// packed tight and centred on the project's axis: a column keeps an even
// rhythm and stands on the axis unless its ribbons have good reason to pull
// it off, and a zone linked to nothing simply stands in its column's place.
func (sk *sankey) place() {
	sk.axis = sk.stack()
	total, n := 0.0, 0
	for _, column := range sk.cols {
		for _, it := range column {
			if w := it.weight(); w > 0 {
				total += w
				n++
			}
		}
	}
	sk.hold = sk.opts.ZoneBalance
	if n > 0 {
		sk.hold *= total / float64(n)
	}
	for iter := 0; iter < 48; iter++ {
		sk.slots()
		sk.axis = sk.centre()
		if iter%2 == 0 {
			for _, column := range sk.cols {
				sk.relax(column)
			}
		} else {
			for r := len(sk.cols) - 1; r >= 0; r-- {
				sk.relax(sk.cols[r])
			}
		}
	}
	sk.slots()

	// Translate so the drawing starts at the origin: the boxes and whatever
	// passes above them.
	top := math.Inf(1)
	for _, column := range sk.cols {
		for _, it := range column {
			top = math.Min(top, it.y)
		}
	}
	for _, column := range sk.cols {
		for _, it := range column {
			it.y -= top
		}
	}
}

// centre is where the columns stand together: the middle of each, weighted by
// how tall it is. Held to that rather than to a height fixed at the start, a
// project whose ribbons all pull one way moves as a whole and stays balanced,
// rather than leaving its columns strung out between the old axis and the new.
func (sk *sankey) centre() float64 {
	sum, total := 0.0, 0.0
	for _, column := range sk.cols {
		if len(column) == 0 {
			continue
		}
		last := column[len(column)-1]
		h := sk.packed(column)
		sum += h * (column[0].y + last.y + last.h) / 2
		total += h
	}
	if total == 0 {
		return sk.axis
	}
	return sum / total
}

func (it *skItem) weight() float64 {
	w := 0.0
	for _, s := range it.segs {
		w += s.w
	}
	return w
}

// stack is where the iteration starts: each column stacked in order and
// centred on one axis, which it returns.
func (sk *sankey) stack() float64 {
	tallest := 0.0
	for _, column := range sk.cols {
		tallest = math.Max(tallest, sk.packed(column))
	}
	for _, column := range sk.cols {
		y := (tallest - sk.packed(column)) / 2
		for i, it := range column {
			if i > 0 {
				y += sk.gap(column[i-1], it)
			}
			it.y = y
			y += it.h
		}
	}
	return tallest / 2
}

// packed is how tall a column is with its items as close as they may be.
func (sk *sankey) packed(column []*skItem) float64 {
	h := 0.0
	for i, it := range column {
		if i > 0 {
			h += sk.gap(column[i-1], it)
		}
		h += it.h
	}
	return h
}

// gap is the least space between two items standing one above the other. A
// passage keeps half the gap between boxes from each, so a ribbon going
// between two boxes runs down the middle of the space they leave, and two
// passages touch, as the ribbons on one side of a box do: ribbons going the
// same way through a gap go as one band.
func (sk *sankey) gap(a, b *skItem) float64 {
	switch {
	case a.zone != nil && b.zone != nil:
		return sk.opts.ZoneGapY
	case a.zone != nil || b.zone != nil:
		return sk.opts.ZoneGapY / 2
	}
	return 0
}

func (sk *sankey) relax(column []*skItem) {
	n := len(column)
	if n == 0 {
		return
	}
	// With c_i the least distance from the first item's top to the i-th's,
	// y_i - c_i must not decrease down the column: that is the isotonic form.
	// The same c_i, shifted to centre the column on the axis, is where each
	// item stands packed.
	c := make([]float64, n)
	for i := 1; i < n; i++ {
		c[i] = c[i-1] + column[i-1].h + sk.gap(column[i-1], column[i])
	}
	top := sk.axis - sk.packed(column)/2

	target := make([]float64, n)
	weight := make([]float64, n)
	for i, it := range column {
		// A passage is not held: it is part of a ribbon, not of the column's
		// rhythm, and held it bent the ribbon at every column it crossed —
		// a bundle running past three columns wove up and down along the way.
		hold := sk.hold
		if it.zone == nil {
			hold = 0
		}
		sum, total := hold*(top+c[i]), hold
		for _, s := range it.segs {
			if s.u == it {
				sum += s.w * (s.v.y + s.offV - s.offU)
			} else {
				sum += s.w * (s.u.y + s.offU - s.offV)
			}
			total += s.w
		}
		if total == 0 {
			sum, total = top+c[i], 1
		}
		target[i], weight[i] = sum/total-c[i], total
	}
	// Passages next to each other in a column touch: the ribbons going
	// through one gap go through it as one band, placed where their pulls
	// balance, rather than each where its own would have it — which spread
	// them across the gap into a comb of separate strands.
	var groups [][2]int
	for i := 0; i < n; {
		j := i + 1
		if column[i].zone == nil {
			for j < n && column[j].zone == nil {
				j++
			}
		}
		groups = append(groups, [2]int{i, j})
		i = j
	}
	gt := make([]float64, len(groups))
	gw := make([]float64, len(groups))
	for g, span := range groups {
		for i := span[0]; i < span[1]; i++ {
			gt[g] += target[i] * weight[i]
			gw[g] += weight[i]
		}
		gt[g] /= gw[g]
	}
	z := isotonic(gt, gw)
	for g, span := range groups {
		for i := span[0]; i < span[1]; i++ {
			column[i].y = z[g] + c[i]
		}
	}
}

// isotonic is the weighted least-squares fit of a non-decreasing sequence to
// the values given, by pool-adjacent-violators.
func isotonic(v, w []float64) []float64 {
	type block struct {
		sum, w float64
		n      int
	}
	var stack []block
	for i := range v {
		b := block{v[i] * w[i], w[i], 1}
		for len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.sum/top.w <= b.sum/b.w {
				break
			}
			stack = stack[:len(stack)-1]
			b = block{top.sum + b.sum, top.w + b.w, top.n + b.n}
		}
		stack = append(stack, b)
	}
	out := make([]float64, 0, len(v))
	for _, b := range stack {
		for k := 0; k < b.n; k++ {
			out = append(out, b.sum/b.w)
		}
	}
	return out
}

// slots stacks the ribbons along each side of each box, in the order of where
// their far ends are, so that two leaving one box never cross on the way out.
// They touch, the stack centred on the side: what leaves a zone leaves as one
// band and opens into its branches, and what reaches one gathers into one
// band before it arrives. With space between them they read as so many
// separate links that happen to start near each other. A passage is one
// ribbon, through its middle.
func (sk *sankey) slots() {
	for _, column := range sk.cols {
		for _, it := range column {
			if it.zone == nil {
				continue
			}
			var left, right []*skSeg
			for _, s := range it.segs {
				if sk.far(it, s).rank > it.rank {
					right = append(right, s)
				} else {
					left = append(left, s)
				}
			}
			sk.slot(it, left)
			sk.slot(it, right)
		}
	}
}

func (sk *sankey) far(it *skItem, s *skSeg) *skItem {
	if s.u == it {
		return s.v
	}
	return s.u
}

func (sk *sankey) slot(it *skItem, segs []*skSeg) {
	if len(segs) == 0 {
		return
	}
	farY := func(s *skSeg) float64 {
		if s.u == it {
			return s.v.y + s.offV
		}
		return s.u.y + s.offU
	}
	sort.SliceStable(segs, func(a, b int) bool { return farY(segs[a]) < farY(segs[b]) })
	// A ribbon running back is drawn hollow, and in the middle of the stack it
	// would split the band in two. It goes to whichever end of the stack is
	// nearer where it is going.
	var above, along, below []*skSeg
	mean, n := 0.0, 0
	for _, s := range segs {
		if !s.ribbon.back {
			mean += farY(s)
			n++
		}
	}
	if n > 0 {
		mean /= float64(n)
	}
	for _, s := range segs {
		switch {
		case !s.ribbon.back:
			along = append(along, s)
		case farY(s) < mean:
			above = append(above, s)
		default:
			below = append(below, s)
		}
	}
	segs = append(append(above, along...), below...)
	total := 0.0
	for _, s := range segs {
		total += s.ribbon.width
	}
	y := it.h/2 - total/2
	for _, s := range segs {
		w := s.ribbon.width
		if s.u == it {
			s.offU = y + w/2
		} else {
			s.offV = y + w/2
		}
		y += w
	}
}

// ---- widen ----

// widen sets the columns' x: every box of a column as wide as its widest, and
// between two columns as much room as the steepest ribbon needs to turn — a
// fixed gap would have the ribbons between two far-apart boxes stand nearly on
// end, where a ribbon reads as a wall rather than as a flow.
//
// The same room between every two columns, the steepest anywhere deciding:
// gaps sized one by one gave a project an irregular stride, wide here and
// narrow there for reasons no one reading the map can see.
func (sk *sankey) widen() {
	o := sk.opts
	rise := 0.0
	for _, s := range sk.runs() {
		rise = math.Max(rise, math.Abs((s.u.y+s.offU)-(s.v.y+s.offV)))
	}
	widths := make([]float64, len(sk.cols))
	total := 0.0
	for r, column := range sk.cols {
		for _, it := range column {
			if it.zone != nil {
				widths[r] = math.Max(widths[r], it.zone.intrinsicW(o))
			}
		}
		total += widths[r]
	}
	// A map is looked at whole, on a screen wider than it is tall. A project
	// of a few columns, one of them forty zones tall, is fitted to the
	// screen by its height whatever the columns' spacing, so spacing them by
	// the usual ceiling left two thirds of the screen empty and the ribbons
	// between them standing on end. Up to the screen's proportions the room
	// is free: it costs no zoom.
	ceiling := o.ZoneGapXMax
	if n := len(sk.cols) - 1; n > 0 {
		ceiling = math.Max(ceiling, (o.ZoneMapAspect*sk.height()-total)/float64(n))
	}
	stride := math.Min(math.Max(o.ZoneGapX, rise*o.ZoneRibbonRun), ceiling)
	sk.left = make([]float64, len(sk.cols))
	sk.right = make([]float64, len(sk.cols))
	x := 0.0
	for r, column := range sk.cols {
		w := widths[r]
		for _, it := range column {
			if it.zone != nil {
				it.zone.colW = w
				it.zone.x = x
			}
		}
		sk.left[r], sk.right[r] = x, x+w
		x += w + stride
	}
}

// height is how tall the placed columns stand, from the highest item to the
// lowest.
func (sk *sankey) height() float64 {
	top, bottom := math.Inf(1), math.Inf(-1)
	for _, column := range sk.cols {
		for _, it := range column {
			top, bottom = math.Min(top, it.y), math.Max(bottom, it.y+it.h)
		}
	}
	if top > bottom {
		return 0
	}
	return bottom - top
}

// ---- out ----

// links writes each ribbon as the layout's result: its centre line from the
// side of the source box to the side of the target, level across any column
// it passes.
func (sk *sankey) links(groups []*zoneGroup) []ZoneLink {
	var out []ZoneLink
	for _, r := range sk.ribbons {
		var points []Point
		for i, it := range r.chain {
			switch {
			case i == 0:
				s := runOf(it, r)
				points = append(points, Point{X: sk.edge(it, !r.back), Y: it.y + s.offU})
			case i == len(r.chain)-1:
				s := runOf(it, r)
				points = append(points, Point{X: sk.edge(it, r.back), Y: it.y + s.offV})
			default:
				y := it.y + it.h/2
				in, out := sk.left[it.rank], sk.right[it.rank]
				if r.back {
					in, out = out, in
				}
				points = append(points, Point{X: in, Y: y}, Point{X: out, Y: y})
			}
		}
		out = append(out, sk.result(groups, r, points))
	}
	for _, r := range sk.level {
		a, b := r.chain[0].zone, r.chain[1].zone
		x := a.x + a.width(sk.opts)/2
		from, to := Point{X: x, Y: a.y + a.height(sk.opts)}, Point{X: x, Y: b.y}
		if b.y < a.y {
			from, to = Point{X: x, Y: a.y}, Point{X: x, Y: b.y + b.height(sk.opts)}
		}
		out = append(out, sk.result(groups, r, []Point{from, to}))
	}
	return out
}

func (sk *sankey) result(groups []*zoneGroup, r *skRibbon, points []Point) ZoneLink {
	return ZoneLink{
		From: groups[r.link.from].id, To: groups[r.link.to].id, Count: r.link.weight,
		Points: points, Width: r.width, Back: r.back,
	}
}

// edge is the x of a box's right side, or its left.
func (sk *sankey) edge(it *skItem, right bool) float64 {
	if right {
		return it.zone.x + it.zone.width(sk.opts)
	}
	return it.zone.x
}

// runOf is the segment of a ribbon touching one of its end boxes, which has
// only the one.
func runOf(it *skItem, r *skRibbon) *skSeg {
	for _, s := range it.segs {
		if s.ribbon == r {
			return s
		}
	}
	return nil
}
