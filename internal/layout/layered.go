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
	"math/rand"
	"sort"

	"dku/internal/model"
)

// Options controls spacing. Zero values are replaced by the defaults in
// DefaultOptions, so callers can set only the fields they care about.
type Options struct {
	NodeWidth  float64
	NodeHeight float64

	// NodeWidthMax is how wide a card may grow to hold its name whole.
	//
	// Bounded, and not by taste: past it, one object called
	// int_r_core_spider_t_cartes_nationales_identite would set the width of
	// every card in its column and of the column after it. Past the bound the
	// renderer's middle-ellipsis takes over, which is what it is for.
	NodeWidthMax float64

	// LabelPad is what a card spends around its name — the left inset, the
	// right one, and the room a state mark takes when the object carries one.
	LabelPad float64

	// CharScale corrects the measured advance table for the font the page
	// actually loaded; see text.go. Zero means uncalibrated.
	CharScale float64

	// RecipeWidth and RecipeHeight are the smallest size of a recipe, which is
	// not drawn like a dataset and does not need the room of one: a pill
	// carrying its operation, as wide as that word needs.
	//
	// A dataset is a thing and a recipe is something done to it, and drawing
	// them the same way throws away the one distinction a flow is built on. A
	// recipe also has almost nothing of its own to show: DSS names it
	// compute_<output>, so its card spends a full width repeating the name of
	// the dataset sitting next to it. What is worth knowing about a recipe is
	// which operation it is, and that fits in a pill.
	RecipeWidth  float64
	RecipeHeight float64
	// LayerGap is the horizontal space between two layers when edges fan out
	// across it. A gap that only carries straight runs is narrower, down to
	// StraightShare of this: the room a gap needs is the room its edges need to
	// bend in, and a one-to-one chain bends nowhere.
	LayerGap      float64
	StraightShare float64
	RowGap        float64 // minimum vertical space between nodes in a layer
	// BranchGap is added to RowGap between two pieces of the flow that share
	// nothing, so that the inputs of one recipe read as a group apart from the
	// inputs of the next.
	BranchGap float64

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

	// ZonePad is how far a zone's box extends beyond the nodes it holds.
	// ZonePadTop is a little larger, because that is where the zone's name comes
	// to rest once the box has become a card on the project map.
	ZonePad    float64
	ZonePadTop float64

	// ZoneGapX and ZoneGapY are the space between zone boxes. They are wide on
	// purpose: the point of laying zones out as blocks is that the eye can tell
	// one from the next without reading a label, and the space between them is
	// also the room the links running between them have to turn in.
	ZoneGapX float64
	ZoneGapY float64

	// ZoneMinW and ZoneMinH are the smallest a zone's box may be, whatever it
	// holds. A zone of two cards would otherwise come out as a sliver, and a
	// sliver has nowhere to put the zone's name and what it holds once the
	// project is drawn as a map of its zones — the box would be all title and no
	// room. A zone holding less than the minimum has its own flow spread out to
	// fill the box rather than centred in it.
	ZoneMinW float64

	// ZoneTitleShare and ZoneTitleAround mirror what the renderer spends on a
	// zone's title line, so that the box can be made wide enough for the name
	// before anything is drawn. They are the layout's copy of two constants in
	// flow.js (ZONE_CARD), and a change to either belongs in both.
	//
	// Pulled back to the map, the title is written at a constant *screen* size
	// that is at most ZoneTitleShare of the shortest box's height — so in flow
	// units it is at most ZoneTitleShare × that height, whatever the zoom.
	// That is what makes it computable here at all.
	ZoneTitleShare  float64
	ZoneTitleAround float64

	// ZoneMaxW bounds what a name may ask for. A zone called after a sentence
	// would otherwise set the width of a whole column of the map.
	ZoneMaxW float64
	ZoneMinH float64

	// ZoneSpreadMax is how far the spacing inside a zone may be opened up to
	// fill that minimum, as a multiple of the ordinary spacing. Without a limit
	// a zone of four cards has them pushed into the four corners of its box,
	// which reads as four unrelated objects rather than as a chain. Past the
	// limit the flow keeps its spacing and is centred in what is left over.
	ZoneSpreadMax float64

	// ZoneBow is how far the middle of a zone link is pushed aside when it runs
	// against the flow, so that two zones feeding each other do not draw the
	// same path twice — every link shares the one anchor in the middle of the
	// side it leaves by, so the two directions would otherwise coincide.
	// ZoneLinkGap holds a link's ends clear of the boxes, so the arrowhead is
	// not swallowed by the box it points at: the renderer draws these links
	// behind the boxes.
	ZoneBow     float64
	ZoneLinkGap float64

	// LaneHead is the band left above the boxes for the lanes' headers, when
	// the zones are grouped into lanes by colour (lanes.go). LaneGapX is
	// added to ZoneGapX between the last column of a lane and the first of
	// the next.
	LaneHead float64
	LaneGapX float64

	// ZoneWrapMin is the fewest zones a rank must hold before it may be
	// wrapped into several columns (placeRanks). Below it a rank is one
	// column however it compares with the others: fourteen ingestion zones
	// are a tall stage, not one to fold.
	ZoneWrapMin int
}

// DefaultOptions are tuned for the node card size the renderer draws.
func DefaultOptions() Options {
	return Options{
		// Wider than a short name needs, because pulled back the name keeps a
		// readable size while the card shrinks (LABEL_MIN_PX in flow.js).
		NodeWidth: 210,
		// Assez pour `int_r_core_spider_t_cartes_nationales_identite`, qui est
		// un nom réel et le plus long qu'une vraie instance ait montré ici.
		NodeWidthMax: 390,
		// 72 for what the card keeps around its name — the left inset, the
		// kind's icon and its gap, the right inset, and the state mark when the
		// object carries one — plus 12 of air. Without that air, a name measured
		// to the pixel lands half a pixel from the ellipsis, and the slightest
		// difference between measuring and drawing brings it back.
		LabelPad:      84,
		NodeHeight:    46,
		RecipeWidth:   68,
		RecipeHeight:  28,
		LayerGap:      160,
		StraightShare: 0.4,
		RowGap:        28,
		BranchGap:     16,
		OrderSweeps:   4,
		CoordPasses:   6,
		ZoneGap:       34,
		ZonePad:       32,
		ZonePadTop:    38,
		ZoneGapX:      320,
		ZoneGapY:      150,
		// Big enough that a zone still reads as a card — its name and what it
		// holds, with room around them — when the whole project is on screen and
		// then some. A zone with less in it than that is spread out to fill it
		// rather than left adrift in it.
		ZoneMinW: 560,
		// ZONE_CARD.HELD_SHARE in flow.js — the share the map titles at
		// whenever it writes the counts under them, which is wherever it is
		// read — and what the title line takes around the name in multiples of
		// its size: the left margin, the dot and its gap, the right margin.
		ZoneTitleShare:  0.22,
		ZoneTitleAround: 2.8,
		ZoneMaxW:        2240,
		ZoneMinH:        340,
		ZoneSpreadMax:   2,
		ZoneBow:         46,
		ZoneLinkGap:     12,
		LaneHead:        120,
		LaneGapX:        720,
		ZoneWrapMin:     24,
	}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions()
	if o.NodeWidth <= 0 {
		o.NodeWidth = d.NodeWidth
	}
	if o.NodeWidthMax < o.NodeWidth {
		o.NodeWidthMax = d.NodeWidthMax
	}
	if o.LabelPad <= 0 {
		o.LabelPad = d.LabelPad
	}
	if o.NodeHeight <= 0 {
		o.NodeHeight = d.NodeHeight
	}
	if o.RecipeWidth <= 0 {
		o.RecipeWidth = d.RecipeWidth
	}
	if o.RecipeHeight <= 0 {
		o.RecipeHeight = d.RecipeHeight
	}
	if o.LayerGap <= 0 {
		o.LayerGap = d.LayerGap
	}
	if o.StraightShare <= 0 || o.StraightShare > 1 {
		o.StraightShare = d.StraightShare
	}
	if o.RowGap <= 0 {
		o.RowGap = d.RowGap
	}
	if o.BranchGap <= 0 {
		o.BranchGap = d.BranchGap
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
	if o.ZoneGapX <= 0 {
		o.ZoneGapX = d.ZoneGapX
	}
	if o.ZoneGapY <= 0 {
		o.ZoneGapY = d.ZoneGapY
	}
	if o.ZoneTitleShare <= 0 {
		o.ZoneTitleShare = d.ZoneTitleShare
	}
	if o.ZoneTitleAround <= 0 {
		o.ZoneTitleAround = d.ZoneTitleAround
	}
	if o.ZoneMaxW <= 0 {
		o.ZoneMaxW = d.ZoneMaxW
	}
	if o.ZoneMinW <= 0 {
		o.ZoneMinW = d.ZoneMinW
	}
	if o.ZoneMinH <= 0 {
		o.ZoneMinH = d.ZoneMinH
	}
	if o.ZoneSpreadMax <= 0 {
		o.ZoneSpreadMax = d.ZoneSpreadMax
	}
	if o.ZoneBow <= 0 {
		o.ZoneBow = d.ZoneBow
	}
	if o.ZoneLinkGap <= 0 {
		o.ZoneLinkGap = d.ZoneLinkGap
	}
	if o.LaneHead <= 0 {
		o.LaneHead = d.LaneHead
	}
	if o.LaneGapX <= 0 {
		o.LaneGapX = d.LaneGapX
	}
	if o.ZoneWrapMin <= 0 {
		o.ZoneWrapMin = d.ZoneWrapMin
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

	// Cross marks a dependency that leaves its zone. It is kept in the payload
	// because lineage and the inspector's counts are questions about the graph,
	// not about the picture — but it is not what the renderer draws by default.
	// The traffic between two zones is drawn once, as a Bundle; the individual
	// link appears when the object at one of its ends is asked about.
	Cross bool `json:"cross,omitempty"`
}

// ZoneLink is everything running from one zone to another, drawn once.
//
// A project of a dozen zones has a few hundred dependencies crossing between
// them, and drawing each one buries the flow they cross without answering
// anything: "what does this zone feed" disappears into two hundred identical
// straight lines. One link per ordered pair of zones gives the same answer at a
// glance and costs nothing, because the individual edges are still in Edges and
// come back for whichever object is selected.
//
// Points runs between the two boxes' borders, held clear of them and offset to
// the left of the direction of travel so that two zones feeding each other read
// as two lanes rather than one line drawn twice.
type ZoneLink struct {
	From   string  `json:"from"` // zone ID, "" for the default zone
	To     string  `json:"to"`
	Count  int     `json:"count"` // object-level dependencies it stands for
	Points []Point `json:"points"`
	// Covered says every dependency the link stands for has a Proxy.Link of
	// its own, so that a view close enough to read the objects can draw those
	// and let this one go. A pair with one dependency no proxy redraws keeps
	// its link at every zoom: fading it would hide that the two zones touch.
	Covered bool `json:"covered,omitempty"`
}

// Proxy is an object of another zone drawn again inside a zone whose recipes
// read it or write it.
//
// The single link between two boxes says that one zone feeds another; it does
// not say what a given recipe reads. A recipe joining one table of its own zone
// with two of another's was drawn with one input, and the other two were a
// count on a line leaving the box. The proxy puts them back where the question
// is asked — beside the recipe — without drawing the dependency across the
// project: it is a card of the zone's own flow, wired to the recipe like any
// other input.
//
// It is not an object. ID is unique on the page and never one DSS uses; Of is
// the object it stands for, which is what selecting it selects. Its edges name
// the real objects at both ends, so a lineage lights them exactly as it lights
// the dependency they redraw.
type Proxy struct {
	ID    string  `json:"id"`
	Of    string  `json:"of"`
	Zone  string  `json:"zone"` // where it is drawn; "" for the default zone
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Edges []Edge  `json:"edges"`
	// Link is the dependency between the boxes drawn at the scale of the
	// objects: from the real object to its proxy for an input, from the proxy
	// to the real object for an output — the way the data goes. It leaves the
	// card flat to its zone's border, crosses to the other box as an S, and
	// runs flat again to the card, so that zoomed in, the line between two
	// zones lands on what it carries instead of on the middle of a border.
	// Four points: card, border, border, card.
	Link []Point `json:"link,omitempty"`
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

	// Zones are the boxes to paint behind the nodes, one per flow zone that has
	// at least one node here, plus one for the objects DSS leaves in no zone.
	// Each is the box that zone's own layout produced, so a box holds exactly
	// its zone and nothing else.
	Zones []ZoneBox `json:"zones,omitempty"`

	// ZoneLinks is the zone-level dependency graph: what the renderer draws
	// between the boxes, in place of the crossing edges themselves.
	ZoneLinks []ZoneLink `json:"zoneLinks,omitempty"`

	// Lanes group the zones' columns by colour, with a header each. Nil when
	// the colours do not sort the zones into kinds; see lanes.go.
	Lanes []Lane `json:"lanes,omitempty"`

	// Proxies are the objects of other zones a zone's recipes read or write,
	// drawn again inside it. Not in Nodes: they are a picture of a dependency
	// already in Edges, and counting them would count an object twice.
	Proxies []Proxy `json:"proxies,omitempty"`
}

// ZoneBox is one flow zone's box, in the same coordinate space as the nodes.
//
// The counts are carried here because pulled back far enough a zone is drawn as
// a card rather than as a box around readable cards, and "42 datasets, 30
// recipes" is then the only thing left worth saying about it. Counting in the
// layout rather than in the renderer keeps the renderer free of any question
// about what a node is.
type ZoneBox struct {
	ID    string  `json:"id"` // "" for the objects DSS puts in no zone
	Name  string  `json:"name"`
	Color string  `json:"color,omitempty"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`

	Datasets int `json:"datasets"`
	Recipes  int `json:"recipes"`
	Others   int `json:"others"`

	// Empty is a zone that holds nothing at all. It sits on a shelf under the
	// arrangement rather than in it: placed among the others, it would claim a
	// rank — a place in the order work flows in — that it has no edge to earn.
	Empty bool `json:"empty,omitempty"`
}

// sizeOf is how much room an object takes: what it is decides the shape, and
// what it is called decides the width.
//
// A recipe is a chip carrying an operation, not a name — DSS calls it
// compute_<output>, so its label repeats the card next to it — and its width is
// fixed. A dataset's card exists to show a name, so it follows one.
func sizeOf(n model.Node, opts Options) (w, h float64) {
	if n.Kind == model.KindRecipe {
		w = recipePad + LabelWidth(RecipeLabel(n), opts.CharScale)*recipeFont/12
		return math.Max(math.Round(w), opts.RecipeWidth), opts.RecipeHeight
	}
	label := n.Name
	if label == "" {
		label = n.ID
	}
	w = opts.LabelPad + MonoWidth(label, labelFont)
	if w < opts.NodeWidth {
		w = opts.NodeWidth
	}
	if w > opts.NodeWidthMax {
		w = opts.NodeWidthMax
	}
	return w, opts.NodeHeight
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
	if len(g.Zones) > 0 {
		return computeZoned(g, opts)
	}
	return computePlain(g, opts)
}

// computePlain is the layered pipeline over a whole graph, used directly when a
// project has no zones and once per zone when it has.
func computePlain(g *model.Graph, opts Options) Result {
	opts = opts.withDefaults()
	if g == nil || len(g.Nodes) == 0 {
		return Result{}
	}

	reversed := breakCycles(g)
	layers := assignLayers(g, reversed)

	work, segments := buildWorkGraph(g, layers, reversed)
	links := buildLinks(segments)
	adj := buildAdjacency(work, links)

	crossings := orderLayers(work, adj, opts)
	assignCoords(work, adj, opts)

	res := emit(g, work, segments, opts)
	res.Crossings = crossings
	return res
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
func buildWorkGraph(g *model.Graph, layers []int, reversed map[int]bool) ([][]*vnode, []segment) {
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
		v := &vnode{real: i, layer: layers[i], weight: 1}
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
		for l := layers[from] + 1; l < layers[to]; l++ {
			v := &vnode{real: -1, layer: l, weight: 8}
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
//
// Sweeping settles in the nearest local minimum, and which one depends on the
// order the first layer happens to arrive in. A recipe reading two of three
// tables, next to a recipe reading the third, leaves a crossing that no sweep
// removes while a different starting order has none. So when a sweep leaves
// crossings, it is tried again from other orders of the first layer — the same
// ones every time, so that a flow does not shuffle between two refreshes — and
// the arrangement with the fewest is kept. How many starts depends on the size,
// because each one costs a full set of sweeps.
func orderLayers(work [][]*vnode, adj *adjacency, opts Options) int {
	initial := snapshot(work)
	best, bestCross := sweeps(work, adj, opts)

	nodes := 0
	for _, layer := range work {
		nodes += len(layer)
	}
	starts := nodes
	if starts > 0 {
		starts = restartBudget / starts
	}
	if starts > maxRestarts {
		starts = maxRestarts
	}
	for attempt := 1; attempt <= starts && bestCross > 0 && len(work) > 0 && len(work[0]) > 1; attempt++ {
		restore(work, initial)
		rng := rand.New(rand.NewSource(int64(attempt)))
		first := work[0]
		rng.Shuffle(len(first), func(i, j int) { first[i], first[j] = first[j], first[i] })
		for i, v := range first {
			v.order = i
		}
		if arrangement, c := sweeps(work, adj, opts); c < bestCross {
			best, bestCross = arrangement, c
		}
	}
	restore(work, best)
	return bestCross
}

// restartBudget is how many node-sweeps the restarts may spend in all, and
// maxRestarts how many starts a small flow gets out of it.
const (
	restartBudget = 6000
	maxRestarts   = 24
)

// sweeps runs the median sweeps from the current order and returns the best
// arrangement seen, with its crossings.
func sweeps(work [][]*vnode, adj *adjacency, opts Options) ([][]*vnode, int) {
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
	return best, bestCross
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
	// Stable so that equal medians preserve the previous order, which keeps
	// successive sweeps from oscillating between equivalent arrangements.
	sort.SliceStable(keys, func(a, b int) bool { return keys[a].median < keys[b].median })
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

// assignCoords sets the cross-axis coordinate. It starts from evenly spaced
// rows and relaxes each node towards the weighted mean of its neighbours,
// re-establishing the minimum separation after every pass. Virtual nodes carry
// the heavier weight, and that is what pulls long edges into straight lines.
//
// The order chosen by crossing reduction is treated as fixed: relaxation moves
// coordinates, never positions. Re-sorting by coordinate would silently undo
// the crossing minimisation we just paid for.
//
// Each connected piece of the flow is placed on its own and the pieces are
// then stacked. Relaxing them together let pieces that share nothing push each
// other around through the layers they share: a piece taller in its third
// layer than in its first pushed its neighbour's output down but not that
// neighbour's input, and a chain of one table, one recipe, one output came out
// with a kink in it. Nothing links two pieces, so nothing is lost by keeping
// them apart, and they no longer leave gaps that depend on which layer decided
// them either.
func assignCoords(work [][]*vnode, adj *adjacency, opts Options) {
	step := opts.NodeHeight + opts.RowGap
	pieces := splitPieces(work, adj)
	for _, piece := range pieces {
		relaxPiece(piece, adj, step, opts)
	}
	stackPieces(pieces, step, opts.BranchGap)
}

func relaxPiece(work [][]*vnode, adj *adjacency, step float64, opts Options) {
	for _, layer := range work {
		for i, v := range layer {
			v.y = float64(i) * step
		}
	}
	for pass := 0; pass < opts.CoordPasses; pass++ {
		// Alternate direction so neither end of the flow dominates the result.
		if pass%2 == 0 {
			for l := 1; l < len(work); l++ {
				relax(work[l], adj.prev, adj.next)
				separate(work[l], step)
			}
		} else {
			for l := len(work) - 2; l >= 0; l-- {
				relax(work[l], adj.next, adj.prev)
				separate(work[l], step)
			}
		}
	}
}

// splitPieces returns each connected piece of the flow as its own set of
// layers, in the order crossing reduction left them. The pieces come in the
// order they stood in: by the mean of their nodes' relative positions in their
// layers, which is where the eye found them before they were pulled apart.
func splitPieces(work [][]*vnode, adj *adjacency) [][][]*vnode {
	count := 0
	for _, layer := range work {
		count += len(layer)
	}
	parent := make([]int, count)
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for id, next := range adj.next {
		for _, n := range next {
			parent[find(id)] = find(n.id)
		}
	}

	type piece struct {
		layers [][]*vnode
		at     float64
		size   int
	}
	byRoot := make(map[int]*piece)
	var pieces []*piece
	for l, layer := range work {
		for i, v := range layer {
			root := find(v.id)
			p := byRoot[root]
			if p == nil {
				p = &piece{layers: make([][]*vnode, len(work))}
				byRoot[root] = p
				pieces = append(pieces, p)
			}
			p.layers[l] = append(p.layers[l], v)
			p.at += (float64(i) + 0.5) / float64(len(layer))
			p.size++
		}
	}
	sort.SliceStable(pieces, func(a, b int) bool {
		return pieces[a].at/float64(pieces[a].size) < pieces[b].at/float64(pieces[b].size)
	})
	out := make([][][]*vnode, len(pieces))
	for i, p := range pieces {
		out[i] = p.layers
	}
	return out
}

// stackPieces puts the pieces one under the other, the same distance apart,
// measured between the nearest centres the way separate measures it. A piece
// keeps its own shape: it only moves as a whole.
func stackPieces(pieces [][][]*vnode, step, branch float64) {
	edge := 0.0
	for i, piece := range pieces {
		low, high := math.Inf(1), math.Inf(-1)
		for _, layer := range piece {
			for _, v := range layer {
				low, high = math.Min(low, v.y), math.Max(high, v.y)
			}
		}
		if i == 0 {
			edge = low
		}
		shift := edge - low
		for _, layer := range piece {
			for _, v := range layer {
				v.y += shift
			}
		}
		edge = high + shift + step + branch
	}
}

// relax moves each node of a layer to the weighted mean of its neighbours on
// one side — but only of its own neighbours when it has any: those whose only
// link on the facing side is to this node (back is that facing side).
//
// A recipe reads its own table and one it shares with another recipe. Averaged
// over both, it sits between them, the shared table sits between its two
// readers, and every link out of that knot is bent. Held by its own table, the
// recipe is level with it, and the only link that leaves at an angle is the one
// to the shared table — which has to, being read from two rows. A recipe whose
// inputs are all its own is still centred on them, and a fan from one table is
// still centred on that table, since nobody in it has a neighbour of its own.
func relax(layer []*vnode, side, back [][]*vnode) {
	for _, v := range layer {
		neighbours := side[v.id]
		if len(neighbours) == 0 {
			continue
		}
		var sum, wsum, ownSum, ownW float64
		for _, n := range neighbours {
			sum += n.y * n.weight
			wsum += n.weight
			if len(back[n.id]) == 1 {
				ownSum += n.y * n.weight
				ownW += n.weight
			}
		}
		if ownW > 0 {
			v.y = ownSum / ownW
		} else {
			v.y = sum / wsum
		}
	}
}

// separate enforces the minimum gap in the layer's established order, moving
// each node as little as it can: the placement closest to what relaxation asked
// for (least squares) among those that keep the order and the gap.
//
// Pushing nodes down until they clear each other and then shifting the whole
// layer back by the mean displacement does not do that. Nine cards that all
// want the same row are stacked *from* that row rather than *around* it, and
// the mean over the layer then drags every other group with them: a recipe
// with three inputs, in a layer that also holds a recipe with nine, ended up
// two cards away from its own inputs.
//
// The solution is isotonic regression, by pooling adjacent violators: take
// out the gap each position owes (z = y - i*step) and what remains must not
// decrease, so any run that does is replaced by its mean.
//
// Every gap is the same here: the wider one between unrelated groups is the
// business of stackPieces, since a layer of one piece holds no such groups.
func separate(layer []*vnode, step float64) {
	type run struct {
		sum   float64
		count int
	}
	runs := make([]run, 0, len(layer))
	for i, v := range layer {
		runs = append(runs, run{sum: v.y - float64(i)*step, count: 1})
		for len(runs) > 1 {
			last, prev := runs[len(runs)-1], runs[len(runs)-2]
			if prev.sum/float64(prev.count) <= last.sum/float64(last.count) {
				break
			}
			runs = runs[:len(runs)-2]
			runs = append(runs, run{sum: prev.sum + last.sum, count: prev.count + last.count})
		}
	}
	i := 0
	for _, r := range runs {
		base := r.sum / float64(r.count)
		for k := 0; k < r.count; k++ {
			layer[i].y = base + float64(i)*step
			i++
		}
	}
}

// layerGaps is the space after each layer, sized by the edges that cross it.
//
// A fixed gap is wrong both ways: it leaves a one-to-one chain of datasets and
// recipes strung out on long flat lines, and it leaves ten edges converging on
// one recipe with no more room to bend in than a single one has. What an edge
// needs in order to bend well is horizontal room in proportion to how far it
// has to travel vertically, so each gap takes the steepest edge it carries:
// none gives StraightShare of LayerGap, and four rows or more give all of it.
func layerGaps(work [][]*vnode, segments []segment, opts Options) []float64 {
	if len(work) < 2 {
		return nil
	}
	rise := make([]float64, len(work)-1)
	for _, seg := range segments {
		chain := make([]*vnode, 0, len(seg.virtuals)+2)
		chain = append(chain, seg.from)
		chain = append(chain, seg.virtuals...)
		chain = append(chain, seg.to)
		for i := 1; i < len(chain); i++ {
			a, b := chain[i-1], chain[i]
			l := a.layer
			if b.layer < l {
				l = b.layer
			}
			if l < 0 || l >= len(rise) {
				continue
			}
			if dy := math.Abs(a.y - b.y); dy > rise[l] {
				rise[l] = dy
			}
		}
	}
	full := 4 * (opts.NodeHeight + opts.RowGap)
	gaps := make([]float64, len(rise))
	for l, dy := range rise {
		share := math.Min(dy/full, 1)
		gaps[l] = opts.LayerGap * (opts.StraightShare + (1-opts.StraightShare)*share)
	}
	return gaps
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

	// A column is as wide as the widest thing in it, so a layer holding only
	// recipes takes a recipe's width rather than a dataset's. On a DSS flow,
	// where datasets and recipes alternate layer by layer, that is most of the
	// layers — and it is what keeps a chain of six steps from being drawn as six
	// full-width cards.
	columnW := make([]float64, len(work))
	columnX := make([]float64, len(work))
	gaps := layerGaps(work, segments, opts)
	x := 0.0
	for l, layer := range work {
		w := 0.0
		for _, v := range layer {
			if v.real < 0 {
				continue
			}
			if nw, _ := sizeOf(g.Nodes[v.real], opts); nw > w {
				w = nw
			}
		}
		if w == 0 {
			// Nothing real here: the layer exists only to route long edges
			// through, and needs no more room than a point.
			w = opts.RecipeWidth
		}
		columnW[l] = w
		columnX[l] = x
		x += w
		if l < len(gaps) {
			x += gaps[l]
		}
	}
	nodes := make([]Node, 0, len(g.Nodes))
	placed := make(map[*vnode]Node, len(g.Nodes))
	var maxX, maxY float64
	for _, layer := range work {
		for _, v := range layer {
			if v.real < 0 {
				continue
			}
			nw, nh := sizeOf(g.Nodes[v.real], opts)
			// Toutes les cartes d'une colonne à la même largeur, celle de la
			// plus exigeante. Chacune à la sienne, la colonne aurait les bords
			// en dents de scie et les arêtes partiraient de six abscisses
			// différentes — et une colonne un peu trop large se lit mieux que
			// ça. Les puces de recipe gardent la leur : elles ne portent pas
			// de nom à montrer.
			if g.Nodes[v.real].Kind != model.KindRecipe {
				nw = columnW[v.layer]
			}
			n := Node{
				ID: g.Nodes[v.real].ID,
				// Centred in its column, and on the row: a chip and a card in
				// the same layer should share an axis, not an edge.
				X:     columnX[v.layer] + (columnW[v.layer]-nw)/2,
				Y:     v.y - minY + (opts.NodeHeight-nh)/2,
				W:     nw,
				H:     nh,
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
		pts := make([]Point, 0, 2*len(seg.virtuals)+2)
		pts = append(pts, Point{X: start.X + start.W, Y: start.Y + start.H/2})
		// A virtual node crosses its column as a flat run from one side to
		// the other, not as a single point in the middle. The renderer curves
		// between consecutive points, and with one mid-column point the bend
		// began halfway across the column — over the cards of the next rows,
		// which is exactly what the virtual node was there to avoid. Two
		// points keep every bend in the gap between columns.
		for _, v := range seg.virtuals {
			y := v.y - minY + opts.NodeHeight/2
			pts = append(pts,
				Point{X: columnX[v.layer], Y: y},
				Point{X: columnX[v.layer] + columnW[v.layer], Y: y},
			)
		}
		pts = append(pts, Point{X: end.X, Y: end.Y + end.H/2})

		edges = append(edges, Edge{
			From:     e.From,
			To:       e.To,
			Points:   pts,
			Reversed: seg.reversed,
		})
	}

	return Result{Nodes: nodes, Edges: edges, Width: maxX, Height: maxY}
}
