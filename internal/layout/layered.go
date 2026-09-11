// Package layout computes left-to-right layered positions for a flow graph.
//
// The algorithm is the classic Sugiyama pipeline: break cycles, assign layers,
// route long edges through virtual nodes, order each layer to reduce crossings,
// then assign cross-axis coordinates. It runs entirely in Go and returns final
// coordinates, so the renderer never computes geometry — that split is what
// keeps large flows interactive.
//
// Flows read left to right in Dataiku, so layers advance along X and ordering
// within a layer spreads along Y.
package layout

import (
	"math"
	"sort"

	"dku/internal/model"
)

// Options controls spacing. Zero values are replaced by the defaults in
// DefaultOptions, so callers can set only the fields they care about.
type Options struct {
	NodeWidth  float64
	NodeHeight float64
	LayerGap   float64 // horizontal space between consecutive layers
	RowGap     float64 // minimum vertical space between nodes in a layer

	// OrderSweeps is how many down/up passes the crossing-reduction phase
	// makes. Four converges on real flows; more costs time for no visible gain.
	OrderSweeps int

	// CoordPasses is how many relaxation passes straighten the cross-axis
	// coordinates.
	CoordPasses int

	// ZoneGap is the extra vertical space inserted where two zones meet inside
	// a layer, so that their bands read as separate rather than as one block
	// with a line drawn through it. It costs nothing on a flow with no zones.
	ZoneGap float64

	// ZonePad is how far a zone's band extends beyond the nodes it holds.
	// ZonePadTop is larger because the band's label sits inside it.
	ZonePad    float64
	ZonePadTop float64
}

// DefaultOptions are tuned for the node card size the renderer draws.
func DefaultOptions() Options {
	return Options{
		NodeWidth:   180,
		NodeHeight:  44,
		LayerGap:    90,
		RowGap:      22,
		OrderSweeps: 4,
		CoordPasses: 6,
		ZoneGap:     34,
		ZonePad:     18,
		ZonePadTop:  32,
	}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions()
	if o.NodeWidth <= 0 {
		o.NodeWidth = d.NodeWidth
	}
	if o.NodeHeight <= 0 {
		o.NodeHeight = d.NodeHeight
	}
	if o.LayerGap <= 0 {
		o.LayerGap = d.LayerGap
	}
	if o.RowGap <= 0 {
		o.RowGap = d.RowGap
	}
	if o.OrderSweeps <= 0 {
		o.OrderSweeps = d.OrderSweeps
	}
	if o.CoordPasses <= 0 {
		o.CoordPasses = d.CoordPasses
	}
	if o.ZoneGap <= 0 {
		o.ZoneGap = d.ZoneGap
	}
	if o.ZonePad <= 0 {
		o.ZonePad = d.ZonePad
	}
	if o.ZonePadTop <= 0 {
		o.ZonePadTop = d.ZonePadTop
	}
	return o
}

// Point is a position in flow space. The renderer applies pan and zoom on top.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Node is a laid-out node. X,Y is its top-left corner.
type Node struct {
	ID    string  `json:"id"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Layer int     `json:"layer"`
	Order int     `json:"order"`
}

// Edge is a laid-out edge. Points starts at the source node's right edge and
// ends at the target's left edge, passing through any virtual nodes inserted
// for a multi-layer span; the renderer turns them into a spline.
type Edge struct {
	From     string  `json:"from"`
	To       string  `json:"to"`
	Points   []Point `json:"points"`
	Reversed bool    `json:"reversed"` // true if this was a back edge
}

// Result is a complete layout, including the bounding box the renderer needs
// in order to fit the flow to the viewport.
type Result struct {
	Nodes  []Node  `json:"nodes"`
	Edges  []Edge  `json:"edges"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`

	// Crossings is the edge-crossing count of the chosen ordering. It is a
	// quality signal worth surfacing: a sudden jump usually means the flow
	// gained a shortcut edge rather than that the algorithm regressed.
	Crossings int `json:"crossings"`

	// Zones are the bands to paint behind the nodes, one per flow zone that has
	// at least one node here. They are boxes rather than outlines of the exact
	// node set: a zone whose nodes are contiguous — which the ordering above
	// works to keep true — reads as a band, and a box is what the eye resolves
	// at a glance.
	Zones []ZoneBox `json:"zones,omitempty"`
}

// ZoneBox is one flow zone's band, in the same coordinate space as the nodes.
type ZoneBox struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Color string  `json:"color,omitempty"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

// vnode is a node in the working graph: either a real graph node or a virtual
// one standing in for one hop of a long edge.
type vnode struct {
	real  int // index into graph.Nodes, or -1 when virtual
	layer int
	order int
	y     float64

	// weight biases the coordinate relaxation. Virtual nodes weigh more so
	// that long edges come out straight instead of being bent by the real
	// nodes around them.
	weight float64

	// id is a dense index used to key the adjacency slices.
	id int

	// zone is the rank of the node's flow zone, shared by every node in it.
	// Ordering sorts on it before anything else, which is what keeps a zone's
	// nodes contiguous inside each layer and therefore its band a rectangle
	// rather than a scattering. It is 0 everywhere on a flow with no zones, so
	// the constraint disappears on its own.
	zone int
}

// link is one adjacent-layer connection in the working graph.
type link struct {
	from, to *vnode
}

// segment records how an original edge was split across virtual nodes, so that
// emit can rebuild its polyline.
type segment struct {
	edgeIndex int
	from, to  *vnode
	virtuals  []*vnode // ordered source-to-target; empty for single-hop edges
	reversed  bool
}

// Compute lays out the graph. It never fails: a nil or empty graph yields an
// empty result, and disconnected components are laid out in the same layer
// bands rather than being dropped.
func Compute(g *model.Graph, opts Options) Result {
	opts = opts.withDefaults()
	if g == nil || len(g.Nodes) == 0 {
		return Result{}
	}

	reversed := breakCycles(g)
	layers := assignLayers(g, reversed)
	zones := zoneRanks(g)

	work, segments := buildWorkGraph(g, layers, reversed, zones)
	links := buildLinks(segments)
	adj := buildAdjacency(work, links)

	crossings := orderLayers(work, adj, opts)
	assignCoords(work, adj, opts)

	res := emit(g, work, segments, opts)
	res.Crossings = crossings
	return res
}

// zoneRanks numbers each node's zone, by first appearance so that the result is
// deterministic, and returns 0 for every node when the graph has no zones.
//
// Nodes outside any zone share rank 0 and are therefore grouped together too:
// DSS calls that group the default zone, and treating it as one is both what
// DSS shows and what keeps the ordering constraint total.
func zoneRanks(g *model.Graph) []int {
	ranks := make([]int, len(g.Nodes))
	if len(g.Zones) == 0 {
		return ranks
	}
	byID := make(map[string]int, len(g.Zones)+1)
	for _, z := range g.Zones {
		byID[z.ID] = len(byID) + 1 // 0 is reserved for "no zone"
	}
	for i, n := range g.Nodes {
		ranks[i] = byID[n.Zone] // unknown or empty zone -> 0
	}
	return ranks
}

// breakCycles finds the edges that close a cycle and returns them as a set of
// edge indices. DSS flows are acyclic by construction, but cross-project and
// partially-built flows have produced cycles in practice, and a layering pass
// that assumes acyclicity would not terminate on them.
func breakCycles(g *model.Graph) map[int]bool {
	const (
		white = 0 // unvisited
		grey  = 1 // on the current DFS stack
		black = 2 // finished
	)
	state := make([]int, len(g.Nodes))

	// Adjacency by edge index rather than node index, so a detected back edge
	// can be named.
	out := make([][]int, len(g.Nodes))
	for i, e := range g.Edges {
		from := g.Index(e.From)
		out[from] = append(out[from], i)
	}

	reversed := make(map[int]bool)

	// Iterative DFS: flows get deep and we would rather not risk the stack.
	type frame struct {
		node int
		next int // cursor into out[node]
	}
	for root := range g.Nodes {
		if state[root] != white {
			continue
		}
		state[root] = grey
		stack := []frame{{node: root}}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			if top.next >= len(out[top.node]) {
				state[top.node] = black
				stack = stack[:len(stack)-1]
				continue
			}
			ei := out[top.node][top.next]
			top.next++
			to := g.Index(g.Edges[ei].To)
			switch state[to] {
			case grey:
				reversed[ei] = true // back edge; reversing it breaks the cycle
			case white:
				state[to] = grey
				stack = append(stack, frame{node: to})
			}
		}
	}
	return reversed
}

// edgeEnds returns an edge's effective endpoints, honouring reversal.
func edgeEnds(g *model.Graph, ei int, reversed map[int]bool) (from, to int) {
	e := g.Edges[ei]
	from, to = g.Index(e.From), g.Index(e.To)
	if reversed[ei] {
		from, to = to, from
	}
	return from, to
}

// assignLayers gives every node the longest-path layer: one past its deepest
// predecessor, then pulls the sources back towards what consumes them.
func assignLayers(g *model.Graph, reversed map[int]bool) []int {
	n := len(g.Nodes)
	indeg := make([]int, n)
	succ := make([][]int, n)
	for ei := range g.Edges {
		from, to := edgeEnds(g, ei, reversed)
		if from == to {
			continue // self-loop carries no layering information
		}
		succ[from] = append(succ[from], to)
		indeg[to]++
	}

	layer := make([]int, n)
	queue := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if indeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, w := range succ[v] {
			if layer[v]+1 > layer[w] {
				layer[w] = layer[v] + 1
			}
			indeg[w]--
			if indeg[w] == 0 {
				queue = append(queue, w)
			}
		}
	}
	// Should cycle breaking ever miss one, the stranded nodes keep layer 0
	// rather than the function reporting failure: a slightly ugly layout beats
	// no layout at all.
	tightenSources(layer, succ, indegOf(g, reversed))
	return layer
}

func indegOf(g *model.Graph, reversed map[int]bool) []int {
	indeg := make([]int, len(g.Nodes))
	for ei := range g.Edges {
		from, to := edgeEnds(g, ei, reversed)
		if from != to {
			indeg[to]++
		}
	}
	return indeg
}

// tightenSources moves every node with no predecessor to just before its
// earliest consumer.
//
// Longest-path layering puts all of them in layer 0, and on a real DSS project
// that is a column of every input dataset down the left edge — sixty cards with
// nothing in common but having no upstream, each one an arm's length from the
// recipe that reads it. Moving a source to one layer before its earliest
// consumer puts it next to the thing that explains it, and empties out the pile.
//
// It cannot break the layering: a source has no predecessor to violate, and it
// still lands strictly before every successor.
func tightenSources(layer []int, succ [][]int, indeg []int) {
	for v := range layer {
		if indeg[v] != 0 || len(succ[v]) == 0 {
			continue
		}
		earliest := layer[succ[v][0]]
		for _, w := range succ[v] {
			if layer[w] < earliest {
				earliest = layer[w]
			}
		}
		if earliest-1 > layer[v] {
			layer[v] = earliest - 1
		}
	}
}

// buildWorkGraph produces the node list the ordering and coordinate phases
// operate on, inserting one virtual node per intermediate layer of every edge
// that spans more than one layer.
func buildWorkGraph(g *model.Graph, layers []int, reversed map[int]bool, zones []int) ([][]*vnode, []segment) {
	maxLayer := 0
	for _, l := range layers {
		if l > maxLayer {
			maxLayer = l
		}
	}
	work := make([][]*vnode, maxLayer+1)

	// Real nodes go in first so their relative order within a layer follows
	// graph order, which makes the layout reproducible run to run.
	real := make([]*vnode, len(g.Nodes))
	for i := range g.Nodes {
		v := &vnode{real: i, layer: layers[i], weight: 1, zone: zones[i]}
		real[i] = v
		work[v.layer] = append(work[v.layer], v)
	}

	segments := make([]segment, 0, len(g.Edges))
	for ei := range g.Edges {
		from, to := edgeEnds(g, ei, reversed)
		if from == to {
			continue
		}
		seg := segment{
			edgeIndex: ei,
			from:      real[from],
			to:        real[to],
			reversed:  reversed[ei],
		}
		// A long edge's virtual nodes take the source's zone. An edge leaving a
		// zone has to pass through the layers in between somewhere, and keeping
		// it with the zone it comes from is at least deterministic — letting it
		// float would leave it free to land in the middle of a band it has
		// nothing to do with and split that band in two.
		for l := layers[from] + 1; l < layers[to]; l++ {
			v := &vnode{real: -1, layer: l, weight: 8, zone: zones[from]}
			work[l] = append(work[l], v)
			seg.virtuals = append(seg.virtuals, v)
		}
		segments = append(segments, seg)
	}

	// Dense ids and initial orders.
	id := 0
	for l := range work {
		for i, v := range work[l] {
			v.order = i
			v.id = id
			id++
		}
	}
	return work, segments
}

// buildLinks turns segments into the flat list of adjacent-layer connections.
// A long edge contributes one link per hop through its virtual chain, which is
// what lets crossing reduction treat it as an ordinary short edge.
func buildLinks(segments []segment) []link {
	links := make([]link, 0, len(segments))
	for _, seg := range segments {
		if len(seg.virtuals) == 0 {
			links = append(links, link{from: seg.from, to: seg.to})
			continue
		}
		links = append(links, link{from: seg.from, to: seg.virtuals[0]})
		for i := 0; i+1 < len(seg.virtuals); i++ {
			links = append(links, link{from: seg.virtuals[i], to: seg.virtuals[i+1]})
		}
		links = append(links, link{from: seg.virtuals[len(seg.virtuals)-1], to: seg.to})
	}
	return links
}

// adjacency holds, per work node, its neighbours in the previous and next
// layer. Ordering and coordinate assignment both need this and rebuilding it
// per pass would dominate the runtime.
type adjacency struct {
	prev [][]*vnode
	next [][]*vnode
}

func buildAdjacency(work [][]*vnode, links []link) *adjacency {
	count := 0
	for _, layer := range work {
		count += len(layer)
	}
	a := &adjacency{
		prev: make([][]*vnode, count),
		next: make([][]*vnode, count),
	}
	for _, l := range links {
		a.next[l.from.id] = append(a.next[l.from.id], l.to)
		a.prev[l.to.id] = append(a.prev[l.to.id], l.from)
	}
	return a
}

// orderLayers reduces edge crossings with the median heuristic, sweeping down
// and up and keeping the best arrangement seen. The median heuristic beats
// barycentre on the structure a DSS flow has, where datasets and recipes
// alternate layer by layer. Returns the crossing count of the chosen ordering.
func orderLayers(work [][]*vnode, adj *adjacency, opts Options) int {
	best := snapshot(work)
	bestCross := countAllCrossings(work, adj)

	for sweep := 0; sweep < opts.OrderSweeps; sweep++ {
		// Downward: order each layer against the one before it.
		for l := 1; l < len(work); l++ {
			sortByMedian(work[l], adj.prev)
		}
		// Upward: order each layer against the one after it.
		for l := len(work) - 2; l >= 0; l-- {
			sortByMedian(work[l], adj.next)
		}
		if c := countAllCrossings(work, adj); c < bestCross {
			bestCross = c
			best = snapshot(work)
		}
	}
	restore(work, best)
	return bestCross
}

// sortByMedian reorders one layer by the median position of each node's
// neighbours on the given side.
func sortByMedian(layer []*vnode, side [][]*vnode) {
	type keyed struct {
		v      *vnode
		median float64
	}
	keys := make([]keyed, len(layer))
	for i, v := range layer {
		neighbours := side[v.id]
		if len(neighbours) == 0 {
			// No neighbour on that side: hold position, otherwise isolated
			// nodes migrate to the top on every single sweep.
			keys[i] = keyed{v: v, median: float64(v.order)}
			continue
		}
		pos := make([]float64, len(neighbours))
		for j, n := range neighbours {
			pos[j] = float64(n.order)
		}
		sort.Float64s(pos)
		m := len(pos) / 2
		med := pos[m]
		if len(pos)%2 == 0 {
			med = (pos[m-1] + pos[m]) / 2
		}
		keys[i] = keyed{v: v, median: med}
	}
	// Zone before median: the zone constraint is the user's own grouping and
	// outranks crossing reduction, which is free to arrange nodes only within
	// the band they belong to. With no zones every rank is 0 and this is exactly
	// the median sort it was before.
	//
	// Stable so that equal keys preserve the previous order, which keeps
	// successive sweeps from oscillating between equivalent arrangements.
	sort.SliceStable(keys, func(a, b int) bool {
		if keys[a].v.zone != keys[b].v.zone {
			return keys[a].v.zone < keys[b].v.zone
		}
		return keys[a].median < keys[b].median
	})
	for i := range keys {
		layer[i] = keys[i].v
		layer[i].order = i
	}
}

// countAllCrossings sums crossings over every pair of adjacent layers.
func countAllCrossings(work [][]*vnode, adj *adjacency) int {
	total := 0
	for l := 0; l+1 < len(work); l++ {
		total += countCrossings(work[l], adj)
	}
	return total
}

// countCrossings counts crossing pairs among the links leaving one layer.
// Links (u1→v1) and (u2→v2) cross when u1 sits above u2 but v1 sits below v2,
// so counting crossings is counting inversions in the sequence of target
// orders read in source order.
func countCrossings(layer []*vnode, adj *adjacency) int {
	seq := make([]int, 0, len(layer)*2)
	for _, u := range layer {
		targets := adj.next[u.id]
		orders := make([]int, len(targets))
		for i, t := range targets {
			orders[i] = t.order
		}
		// Sorting within a single source is required: fanning out from one
		// node cannot self-cross, and leaving them unsorted would count
		// phantom inversions.
		sort.Ints(orders)
		seq = append(seq, orders...)
	}
	return countInversions(seq)
}

// countInversions is a merge sort that tallies inversions: O(n log n) rather
// than the naive O(n²). On a wide flow layer that is the difference between an
// interactive relayout and a visible stall.
func countInversions(a []int) int {
	if len(a) < 2 {
		return 0
	}
	src := make([]int, len(a))
	copy(src, a)
	buf := make([]int, len(a))
	return mergeCount(src, buf, 0, len(src))
}

func mergeCount(a, buf []int, lo, hi int) int {
	if hi-lo < 2 {
		return 0
	}
	mid := (lo + hi) / 2
	count := mergeCount(a, buf, lo, mid) + mergeCount(a, buf, mid, hi)
	i, j, k := lo, mid, lo
	for i < mid && j < hi {
		if a[i] <= a[j] {
			buf[k] = a[i]
			i++
		} else {
			buf[k] = a[j]
			j++
			count += mid - i // every remaining a[i:mid] exceeds a[j]
		}
		k++
	}
	for i < mid {
		buf[k] = a[i]
		i++
		k++
	}
	for j < hi {
		buf[k] = a[j]
		j++
		k++
	}
	copy(a[lo:hi], buf[lo:hi])
	return count
}

func snapshot(work [][]*vnode) [][]*vnode {
	out := make([][]*vnode, len(work))
	for i, layer := range work {
		out[i] = make([]*vnode, len(layer))
		copy(out[i], layer)
	}
	return out
}

func restore(work, saved [][]*vnode) {
	for i := range saved {
		copy(work[i], saved[i])
		for j, v := range work[i] {
			v.order = j
		}
	}
}

// assignCoords sets the cross-axis coordinate.
//
// With no zones it is the classic pass: start from evenly spaced rows, relax
// each node towards the weighted mean of its neighbours, and re-establish the
// minimum separation after every pass. Virtual nodes carry the heavier weight,
// and that is what pulls long edges into straight lines.
//
// With zones, every one of those steps happens inside a band. Each zone gets a
// horizontal slot up front, tall enough for the layer where it is busiest, and
// nothing leaves it: the initial rows are laid inside the slot, separation is
// re-established group by group, and a group that outgrows its band's floor
// moves up as a whole rather than spilling into the zone below.
//
// Planning the bands first is the part that matters. Laying the flow out and
// then pushing the zones apart — the obvious way round, and the first thing
// tried here — leaves every band pitted with the holes its neighbours used to
// occupy.
//
// The order chosen by crossing reduction is treated as fixed: relaxation moves
// coordinates, never positions. Re-sorting by coordinate would silently undo
// the crossing minimisation we just paid for.
func assignCoords(work [][]*vnode, adj *adjacency, opts Options) {
	step := opts.NodeHeight + opts.RowGap
	bands := planBands(work, step, opts)

	for _, layer := range work {
		for _, run := range zoneRuns(layer) {
			b := bands[run.zone]
			// Centred in the band, so a layer where the zone is quiet reads as
			// part of the same stream rather than as a stray row at the top.
			top := b.top + (b.height-float64(len(run.nodes))*step)/2
			for i, v := range run.nodes {
				v.y = top + float64(i)*step
			}
		}
	}

	for pass := 0; pass < opts.CoordPasses; pass++ {
		// Alternate direction so neither end of the flow dominates the result.
		if pass%2 == 0 {
			for l := 1; l < len(work); l++ {
				relax(work[l], adj.prev)
				separate(work[l], step, opts.NodeHeight, bands)
			}
		} else {
			for l := len(work) - 2; l >= 0; l-- {
				relax(work[l], adj.next)
				separate(work[l], step, opts.NodeHeight, bands)
			}
		}
	}

	// Centring the layers on a common axis is what keeps a flow reading as a
	// band rather than a staircase. With zones the bands anchor everything
	// already, and centring would drag nodes out of them.
	if len(bands) < 2 {
		centreLayers(work)
	}
}

// bandSlot is the vertical space one zone owns.
type bandSlot struct {
	top    float64
	height float64
}

// zoneRun is a maximal run of same-zone nodes inside a layer. Ordering sorts by
// zone first, so a zone's nodes in a layer are exactly one such run.
type zoneRun struct {
	zone  int
	nodes []*vnode
}

func zoneRuns(layer []*vnode) []zoneRun {
	var runs []zoneRun
	for i := 0; i < len(layer); {
		j := i
		for j < len(layer) && layer[j].zone == layer[i].zone {
			j++
		}
		runs = append(runs, zoneRun{zone: layer[i].zone, nodes: layer[i:j]})
		i = j
	}
	return runs
}

// planBands gives every zone a slot, tall enough for its busiest layer, stacked
// in zone order — which is DSS's own order for the project's zones rather than
// one this code invented. Zone 0, the objects in no zone, comes first.
func planBands(work [][]*vnode, step float64, opts Options) map[int]bandSlot {
	tallest := map[int]int{}
	for _, layer := range work {
		perZone := map[int]int{}
		for _, v := range layer {
			perZone[v.zone]++
		}
		for z, n := range perZone {
			if n > tallest[z] {
				tallest[z] = n
			}
		}
	}

	zones := make([]int, 0, len(tallest))
	for z := range tallest {
		zones = append(zones, z)
	}
	sort.Ints(zones)

	// The gap has to clear both bands' padding, or the boxes drawn around them
	// touch even though the nodes inside them do not.
	gap := opts.ZonePad + opts.ZonePadTop + opts.RowGap
	slots := make(map[int]bandSlot, len(zones))
	top := 0.0
	for _, z := range zones {
		h := float64(tallest[z]) * step
		slots[z] = bandSlot{top: top, height: h}
		top += h + gap
	}
	return slots
}

func relax(layer []*vnode, side [][]*vnode) {
	for _, v := range layer {
		neighbours := side[v.id]
		if len(neighbours) == 0 {
			continue
		}
		var sum, wsum float64
		for _, n := range neighbours {
			sum += n.y * n.weight
			wsum += n.weight
		}
		v.y = sum / wsum
	}
}

// separate enforces the minimum gap in the layer's established order, one zone
// at a time, and keeps every group inside its band.
//
// Without zones there is a single run and a band with no floor, and this is the
// original pass: push down to remove overlap, then pull the block back up by the
// mean displacement so layers do not drift steadily downwards over passes.
//
// With zones there is a floor, and the gap pass alone cannot respect it.
// Relaxation pulls nodes apart as readily as together and this pass only ever
// enforces a *minimum* distance, so a group can end up taller than the band it
// belongs to — at which point no amount of sliding will fit it, and it has to be
// packed back to exact spacing. That costs the group its relaxation, which is
// the right thing to give up: a straight edge is worth less than a zone that
// means what it says.
func separate(layer []*vnode, step, nodeH float64, bands map[int]bandSlot) {
	bounded := len(bands) > 1
	for _, run := range zoneRuns(layer) {
		nodes := run.nodes
		if len(nodes) == 0 {
			continue
		}
		band := bands[run.zone]

		before := 0.0
		for _, v := range nodes {
			before += v.y
		}
		for i := 1; i < len(nodes); i++ {
			if min := nodes[i-1].y + step; nodes[i].y < min {
				nodes[i].y = min
			}
		}

		if bounded {
			fitInBand(nodes, step, nodeH, band)
			continue
		}
		after := 0.0
		for _, v := range nodes {
			after += v.y
		}
		drift := (after - before) / float64(len(nodes))
		for _, v := range nodes {
			v.y -= drift
		}
	}
}

// fitInBand slides a group into its band, or packs it to exact spacing when it
// has grown too tall to fit however it is slid.
func fitInBand(nodes []*vnode, step, nodeH float64, band bandSlot) {
	n := len(nodes)
	span := nodes[n-1].y - nodes[0].y + nodeH
	if span > band.height {
		top := band.top + (band.height-(float64(n-1)*step+nodeH))/2
		if top < band.top {
			top = band.top
		}
		for i, v := range nodes {
			v.y = top + float64(i)*step
		}
		return
	}
	if under := band.top - nodes[0].y; under > 0 {
		for _, v := range nodes {
			v.y += under
		}
		return
	}
	if over := nodes[n-1].y + nodeH - (band.top + band.height); over > 0 {
		for _, v := range nodes {
			v.y -= over
		}
	}
}

// centreLayers aligns every layer's midpoint on a common axis, so the flow
// reads as a band rather than a staircase.
func centreLayers(work [][]*vnode) {
	centres := make([]float64, len(work))
	var target float64
	occupied := 0
	for i, layer := range work {
		if len(layer) == 0 {
			continue
		}
		centres[i] = (layer[0].y + layer[len(layer)-1].y) / 2
		target += centres[i]
		occupied++
	}
	if occupied == 0 {
		return
	}
	target /= float64(occupied)
	for i, layer := range work {
		if len(layer) == 0 {
			continue
		}
		shift := target - centres[i]
		for _, v := range layer {
			v.y += shift
		}
	}
}

// emit converts the working graph into the public Result, translating to
// positive coordinates and rebuilding each edge's polyline.
func emit(g *model.Graph, work [][]*vnode, segments []segment, opts Options) Result {
	minY := math.Inf(1)
	for _, layer := range work {
		for _, v := range layer {
			if v.y < minY {
				minY = v.y
			}
		}
	}
	if math.IsInf(minY, 1) {
		minY = 0
	}

	layerX := func(l int) float64 { return float64(l) * (opts.NodeWidth + opts.LayerGap) }

	nodes := make([]Node, 0, len(g.Nodes))
	placed := make(map[*vnode]Node, len(g.Nodes))
	var maxX, maxY float64
	for _, layer := range work {
		for _, v := range layer {
			if v.real < 0 {
				continue
			}
			n := Node{
				ID:    g.Nodes[v.real].ID,
				X:     layerX(v.layer),
				Y:     v.y - minY,
				W:     opts.NodeWidth,
				H:     opts.NodeHeight,
				Layer: v.layer,
				Order: v.order,
			}
			placed[v] = n
			nodes = append(nodes, n)
			if r := n.X + n.W; r > maxX {
				maxX = r
			}
			if b := n.Y + n.H; b > maxY {
				maxY = b
			}
		}
	}
	// Deterministic output order keeps the JSON payload diffable and the
	// renderer's draw order stable.
	sort.Slice(nodes, func(a, b int) bool {
		if nodes[a].Layer != nodes[b].Layer {
			return nodes[a].Layer < nodes[b].Layer
		}
		if nodes[a].Order != nodes[b].Order {
			return nodes[a].Order < nodes[b].Order
		}
		return nodes[a].ID < nodes[b].ID
	})

	edges := make([]Edge, 0, len(segments))
	for _, seg := range segments {
		e := g.Edges[seg.edgeIndex]
		from, okF := placed[seg.from]
		to, okT := placed[seg.to]
		if !okF || !okT {
			continue
		}

		// The polyline always runs source-to-target in graph terms. When the
		// edge was reversed to break a cycle, seg.from/seg.to are swapped
		// relative to the original direction, so anchor on the geometry and
		// let the renderer draw the arrowhead from Reversed.
		start, end := from, to
		pts := make([]Point, 0, len(seg.virtuals)+2)
		pts = append(pts, Point{X: start.X + start.W, Y: start.Y + start.H/2})
		for _, v := range seg.virtuals {
			pts = append(pts, Point{
				X: layerX(v.layer) + opts.NodeWidth/2,
				Y: v.y - minY + opts.NodeHeight/2,
			})
		}
		pts = append(pts, Point{X: end.X, Y: end.Y + end.H/2})

		edges = append(edges, Edge{
			From:     e.From,
			To:       e.To,
			Points:   pts,
			Reversed: seg.reversed,
		})
	}

	return Result{
		Nodes:  nodes,
		Edges:  edges,
		Width:  maxX,
		Height: maxY,
		Zones:  zoneBoxes(g, nodes, opts),
	}
}

// zoneBoxes computes one band per zone from the nodes that ended up in it.
//
// The band is the bounding box of its nodes, padded. Nothing here guarantees
// two bands cannot overlap — a zone whose nodes the ordering could not keep
// contiguous would produce a tall box crossing its neighbours — but that is the
// honest picture of a flow whose zones cut across its dependencies, and it is
// visible rather than silently redrawn into something tidier than the truth.
func zoneBoxes(g *model.Graph, nodes []Node, opts Options) []ZoneBox {
	if len(g.Zones) == 0 {
		return nil
	}
	type bounds struct {
		x0, y0, x1, y1 float64
		found          bool
	}
	byZone := make(map[string]*bounds, len(g.Zones))
	for _, n := range nodes {
		meta, ok := g.Node(n.ID)
		if !ok || meta.Zone == "" {
			continue
		}
		b := byZone[meta.Zone]
		if b == nil {
			b = &bounds{x0: n.X, y0: n.Y, x1: n.X + n.W, y1: n.Y + n.H, found: true}
			byZone[meta.Zone] = b
			continue
		}
		b.x0 = math.Min(b.x0, n.X)
		b.y0 = math.Min(b.y0, n.Y)
		b.x1 = math.Max(b.x1, n.X+n.W)
		b.y1 = math.Max(b.y1, n.Y+n.H)
	}

	// Graph order, not map order, so the payload and the paint order are stable.
	boxes := make([]ZoneBox, 0, len(g.Zones))
	for _, z := range g.Zones {
		b := byZone[z.ID]
		if b == nil || !b.found {
			continue
		}
		boxes = append(boxes, ZoneBox{
			ID:    z.ID,
			Name:  z.Name,
			Color: z.Color,
			X:     b.x0 - opts.ZonePad,
			Y:     b.y0 - opts.ZonePadTop,
			W:     (b.x1 - b.x0) + 2*opts.ZonePad,
			H:     (b.y1 - b.y0) + opts.ZonePadTop + opts.ZonePad,
		})
	}
	return boxes
}
