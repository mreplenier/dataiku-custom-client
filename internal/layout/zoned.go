package layout

// Layout for a project that has flow zones.
//
// A zone is not a hint about where objects should go — it is a partition of the
// project its authors made on purpose. The layout follows it literally, in three
// steps that each answer one question:
//
//	layoutZone   what does this zone look like on its own?
//	rank/place   where does each zone go relative to the others?
//	assemble     what runs between them?
//
// Each zone is laid out as its own small flow, left to right, by the same
// layered pipeline the whole graph uses when there are no zones. The zones are
// then placed by the dependencies that cross between them: one column per rank
// in the zone graph — always one, so that two zones side by side always means
// one feeds the other — and the zones of a column stacked. Boxes cannot overlap because
// the columns own disjoint bands of x and the boxes of a column own disjoint
// bands of y — it is a property of the placement, not something checked after.
//
// What crosses between two zones is drawn once, as a single link between their
// boxes. A real project has hundreds of such dependencies running between the
// same handful of zones, and drawing them one by one buries the flow they cross
// without answering anything the one link does not. The individual edges stay in
// the result, marked Cross: lineage is a question about the graph, not about the
// picture, and the renderer brings back the ones touching whatever is selected.

import (
	"math"
	"sort"

	"dku/internal/model"
)

// zoneGroup is one zone, the objects in it, and the layout of its own sub-flow.
type zoneGroup struct {
	id    string // "" for the objects DSS leaves in no zone
	name  string
	color string

	nodes []model.Node
	res   Result // laid out in the zone's own coordinates, from (0,0)

	// proxies stand for objects of other zones that this zone's recipes read or
	// write, with the edges that wire them in. proxyOf maps each one's ID to
	// the object it stands for. See addProxies.
	proxies    []model.Node
	proxyEdges []model.Edge
	proxyOf    map[string]string

	// titleFlow is the size, in flow units, the map writes this zone's name at.
	// The same for every zone — it is a scale — and set before placement.
	titleFlow float64
	// colW is the width every zone of this column takes, once placement has
	// chosen it. Zero before then.
	colW float64

	idx   int     // index in the group slice, which is how links name a zone
	rank  int     // column in the zone graph
	order int     // position within that column
	x, y  float64 // top-left of the zone's box, in flow space
}

// The box a zone occupies. It is what its own layout needs plus the padding, or
// the minimum if that is bigger — a zone holding three cards still has a name
// and a count to show for itself when the project is drawn as a map.
//
// Sa largeur ne suit *pas* la longueur de son nom, contrairement à celle d'une
// carte, et c'est une différence de nature : la carte de zone écrit son titre à
// une taille d'écran constante, donc sa taille en unités de flow grandit à
// mesure qu'on dézoome. Une boîte assez large pour tenir son nom à la vue carte
// le serait dix fois trop à la vue objets. C'est au rendu de s'arranger, en
// passant le titre sur deux lignes.
func (z *zoneGroup) width(o Options) float64 {
	if z.colW > 0 {
		return z.colW
	}
	return z.intrinsicW(o)
}

// intrinsicW is what this zone alone would need: room for what it holds, the
// minimum, and room for its own name on one line.
//
// The name matters because the title is written at a constant *screen* size —
// ZoneTitleShare of the shortest box's height — so in flow units it is a
// constant, and a box that cannot hold it gets its title shrunk or cut. Widening
// the box is the only thing that makes the title bigger *and* keeps it on one
// line, and a zone's name is what says what the box holds once the cards inside
// are too small to read.
func (z *zoneGroup) intrinsicW(o Options) float64 {
	w := math.Max(z.res.Width+2*o.ZonePad, o.ZoneMinW)
	if z.name == "" || z.titleFlow <= 0 {
		return w
	}
	// La table est mesurée en graisse 500 et un titre de zone est en 600, d'où
	// les 4 % : une largeur un peu généreuse ne coûte rien, une trop juste
	// ramène la coupure.
	em := LabelWidth(z.name, o.CharScale) * 1.04 * z.titleFlow / 12
	// Le plafond borne ce que le *nom* a le droit de demander, jamais ce que le
	// contenu exige : une boîte plus étroite que ce qu'elle tient laisserait
	// ses objets dehors, ce qui est exactement ce qui est arrivé au premier
	// essai.
	need := math.Min(o.ZoneTitleAround*z.titleFlow+em, o.ZoneMaxW)
	return math.Max(w, need)
}

func (z *zoneGroup) height(o Options) float64 {
	return math.Max(z.res.Height+o.ZonePadTop+o.ZonePad, o.ZoneMinH)
}

func (z *zoneGroup) middle(o Options) float64 { return z.y + z.height(o)/2 }

// origin is where the zone's own layout starts inside its box: the padding,
// plus half of whatever the minimum size left over, so the contents sit in the
// middle of a box that had to be bigger than them.
func (z *zoneGroup) origin(o Options) (x, y float64) {
	x = z.x + o.ZonePad + (z.width(o)-(z.res.Width+2*o.ZonePad))/2
	y = z.y + o.ZonePadTop + (z.height(o)-(z.res.Height+o.ZonePadTop+o.ZonePad))/2
	return x, y
}

func computeZoned(g *model.Graph, opts Options) Result {
	groups, empties, zoneOf := groupByZone(g)
	if len(groups) == 0 && len(empties) == 0 {
		return Result{}
	}
	addProxies(g, groups, zoneOf)
	for _, z := range groups {
		z.res = layoutZone(g, z, zoneOf, opts)
	}
	var res Result
	switch len(groups) {
	case 0:
	case 1:
		res = assemble(g, groups, zoneOf, nil, opts)
	default:
		links := zoneLinks(g, zoneOf)
		rankZones(groups, links)
		orderZones(groups, links)
		placeZones(groups, links, opts)
		res = assemble(g, groups, zoneOf, links, opts)
	}
	shelve(&res, empties, groups, opts)
	return res
}

// shelve lines the empty zones up under everything else, left to right,
// wrapping at the width of the arrangement above them.
//
// Under and not beside: the columns of the arrangement are ranks, and a box at
// the end of a row of columns reads as downstream of the last one. And at the
// smallest box size, which is what a zone with nothing to lay out gets — their
// names are written at the same scale as every other zone's, so a long one
// widens its box exactly as it would anywhere else.
func shelve(res *Result, empties, groups []*zoneGroup, opts Options) {
	if len(empties) == 0 {
		return
	}
	title := opts.ZoneTitleShare * opts.ZoneMinH
	for _, z := range groups {
		if z.titleFlow > 0 {
			title = z.titleFlow
			break
		}
	}
	top := 0.0
	if res.Height > 0 {
		top = res.Height + opts.ZoneGapY
	}
	limit := math.Max(res.Width, opts.ZoneMinW)
	x, y := 0.0, top
	for _, z := range empties {
		z.titleFlow = title
		w, h := z.intrinsicW(opts), z.height(opts)
		if x > 0 && x+w > limit {
			x, y = 0, y+h+opts.ZoneGapY
		}
		res.Zones = append(res.Zones, ZoneBox{
			ID: z.id, Name: z.name, Color: z.color,
			X: x, Y: y, W: w, H: h, Empty: true,
		})
		res.Width = math.Max(res.Width, x+w)
		res.Height = math.Max(res.Height, y+h)
		x += w + opts.ZoneGapX
	}
}

// ---- one zone ----

// layoutZone lays a zone out as its own flow.
//
// Only the zone's own edges shape it; the others have their far end elsewhere by
// definition. What needs care is the objects that have no neighbour *inside* the
// zone at all: the tables it imports and the ones it exports. The plain pipeline
// puts every one of them in layer 0, so a zone grouping forty lookup tables read
// by recipes elsewhere becomes a single column forty cards tall.
//
// So they are taken out of the layering and packed into blocks either side of
// the zone's own flow — imports before it, exports after it, which is the order
// they are read in. The block is shaped to the height of the flow it stands
// against, so the zone comes out as a block rather than as a strip with a tail.
func layoutZone(g *model.Graph, z *zoneGroup, zoneOf map[string]int, opts Options) Result {
	res := layoutZoneWith(g, z, zoneOf, opts)

	// A zone whose own flow is shorter than the smallest box it can be given
	// would be a handful of cards adrift in an empty rectangle. Rather than
	// centre them in the space and leave the rest blank, the zone is laid out
	// again with its rows and columns further apart, so that the box it gets is
	// the box it fills.
	if spread, ok := spreadToFill(res, opts); ok {
		res = layoutZoneWith(g, z, zoneOf, spread)
	}
	return res
}

// spreadToFill returns the spacing a zone's flow would need to fill the smallest
// box it can be given, and whether that is any different from the spacing it
// already has.
//
// It only goes so far. A zone of two rows stretched across the whole box has its
// cards in opposite corners with a gap between them wider than either — which
// reads as two unrelated objects rather than as one step following another. Past
// ZoneSpreadMax the spacing stays where it is and the leftover becomes margin,
// which is what a box bigger than its contents should look like anyway. A single
// row or column is left alone: there is no gap in it to widen.
func spreadToFill(res Result, opts Options) (Options, bool) {
	out := opts
	targetH := opts.ZoneMinH - opts.ZonePadTop - opts.ZonePad
	targetW := opts.ZoneMinW - 2*opts.ZonePad

	if rows := count(res.Height, opts.NodeHeight, opts.RowGap); rows > 1 && res.Height < targetH {
		needed := (targetH - float64(rows)*opts.NodeHeight) / float64(rows-1)
		out.RowGap = math.Min(needed, opts.RowGap*opts.ZoneSpreadMax)
	}
	if cols := count(res.Width, opts.NodeWidth, opts.LayerGap); cols > 1 && res.Width < targetW {
		needed := (targetW - float64(cols)*opts.NodeWidth) / float64(cols-1)
		out.LayerGap = math.Min(needed, opts.LayerGap*opts.ZoneSpreadMax)
	}
	return out, out.RowGap != opts.RowGap || out.LayerGap != opts.LayerGap
}

// count is how many cards a span of the given length holds.
func count(span, card, gap float64) int {
	return int(math.Round((span + gap) / (card + gap)))
}

func layoutZoneWith(g *model.Graph, z *zoneGroup, zoneOf map[string]int, opts Options) Result {
	// The proxies are laid out as the zone's own: each one has its recipe here,
	// so it lands in the zone's flow, one column before what reads it.
	nodes, edges := z.nodes, g.Edges
	if len(z.proxies) > 0 {
		nodes = append(append([]model.Node(nil), z.nodes...), z.proxies...)
		edges = append(append([]model.Edge(nil), g.Edges...), z.proxyEdges...)
	}
	sub := model.NewGraph(g.ProjectKey, nodes, edges)

	inside := make(map[string]int, len(nodes))
	for _, e := range sub.Edges {
		inside[e.From]++
		inside[e.To]++
	}

	// A node with no neighbour in its own zone is one end of a crossing edge:
	// which end decides the side it goes on.
	exported := make(map[string]bool)
	for _, e := range g.Edges {
		if zoneOf[e.From] == z.idx && zoneOf[e.To] != z.idx {
			exported[e.From] = true
		}
	}

	var imports, core, exports []model.Node
	for _, n := range nodes {
		switch {
		case inside[n.ID] > 0:
			core = append(core, n)
		case exported[n.ID]:
			exports = append(exports, n)
		default:
			imports = append(imports, n)
		}
	}

	middle := computePlain(model.NewGraph(g.ProjectKey, core, edges), opts)
	parts := []Result{
		gridLayout(imports, blockRows(len(imports), middle.Height, opts), opts),
		middle,
		gridLayout(exports, blockRows(len(exports), middle.Height, opts), opts),
	}

	out := Result{Crossings: middle.Crossings}
	for _, part := range parts {
		if len(part.Nodes) == 0 {
			continue
		}
		if out.Width > 0 {
			out.Width += opts.LayerGap
		}
		out.Width += part.Width
		out.Height = math.Max(out.Height, part.Height)
	}
	x := 0.0
	for _, part := range parts {
		if len(part.Nodes) == 0 {
			continue
		}
		appendShifted(&out, part, x, (out.Height-part.Height)/2)
		x += part.Width + opts.LayerGap
	}
	return out
}

// blockRows is how many cards tall a side block should be.
//
// It stands against the zone's own flow, so it is as tall as that flow — but
// never so short that the block comes out as a strip. A zone whose objects
// depend on nothing else inside it has no flow to stand against at all, and
// sixteen cards on one line is not a layout, it is a queue: the block falls
// back to its own proportions and squares itself.
func blockRows(count int, height float64, opts Options) int {
	rows := int(math.Round((height + opts.RowGap) / (opts.NodeHeight + opts.RowGap)))
	if square := squareRows(count, opts); square > rows {
		rows = square
	}
	if rows < 1 {
		return 1
	}
	return rows
}

// squareRows is how many rows pack n cards into a block about as wide as it is
// tall. A block of c columns is c*cellW wide and (n/c)*cellH tall, so equal
// sides give c = sqrt(n * cellH / cellW) — fewer columns than rows, because a
// card is much wider than it is tall.
func squareRows(n int, opts Options) int {
	if n < 1 {
		return 1
	}
	cellW := opts.NodeWidth + opts.LayerGap
	cellH := opts.NodeHeight + opts.RowGap
	columns := int(math.Round(math.Sqrt(float64(n) * cellH / cellW)))
	if columns < 1 {
		columns = 1
	}
	return (n + columns - 1) / columns
}

// gridLayout packs nodes that depend on nothing else here into a block of the
// given number of rows, column by column.
func gridLayout(nodes []model.Node, rows int, opts Options) Result {
	if len(nodes) == 0 {
		return Result{}
	}
	cellW := opts.NodeWidth + opts.LayerGap
	cellH := opts.NodeHeight + opts.RowGap

	if rows > len(nodes) {
		rows = len(nodes)
	}
	if rows < 1 {
		rows = 1
	}

	out := Result{Nodes: make([]Node, 0, len(nodes))}
	for i, n := range nodes {
		col, row := i/rows, i%rows
		out.Nodes = append(out.Nodes, Node{
			ID:    n.ID,
			X:     float64(col) * cellW,
			Y:     float64(row) * cellH,
			W:     opts.NodeWidth,
			H:     opts.NodeHeight,
			Layer: col,
			Order: row,
		})
	}
	columns := (len(nodes) + rows - 1) / rows
	out.Width = float64(columns)*cellW - opts.LayerGap
	out.Height = float64(rows)*cellH - opts.RowGap
	return out
}

// appendShifted copies one laid-out piece into another at an offset.
func appendShifted(out *Result, in Result, dx, dy float64) {
	for _, n := range in.Nodes {
		n.X += dx
		n.Y += dy
		out.Nodes = append(out.Nodes, n)
	}
	for _, e := range in.Edges {
		points := make([]Point, len(e.Points))
		for i, p := range e.Points {
			points[i] = Point{X: p.X + dx, Y: p.Y + dy}
		}
		e.Points = points
		out.Edges = append(out.Edges, e)
	}
}

// ---- proxies ----

// proxyPrefix starts every proxy's ID. DSS names its objects after their type —
// dataset_…, recipe_… — so nothing it sends can be mistaken for one.
const proxyPrefix = "proxy:"

// addProxies gives each zone a proxy of every object of another zone that its
// recipes read or write.
//
// A dependency between two zones has a recipe at one end, since a flow
// alternates, and the proxy goes in that recipe's zone, standing for the other
// end. That is the zone where the question is asked: what a recipe reads is
// asked beside the recipe, and a dataset read by five zones would otherwise be
// one card with five lines leaving it for the rest of the project.
//
// One proxy per object and zone, however many of the zone's recipes use it —
// the same table read by two recipes is one input with two edges, as it would
// be if it lived there.
func addProxies(g *model.Graph, groups []*zoneGroup, zoneOf map[string]int) {
	for _, e := range g.Edges {
		from, okF := zoneOf[e.From]
		to, okT := zoneOf[e.To]
		if !okF || !okT || from == to {
			continue
		}
		a, _ := g.Node(e.From)
		b, _ := g.Node(e.To)
		var z *zoneGroup
		var other model.Node
		switch {
		case b.Kind == model.KindRecipe && a.Kind != model.KindRecipe:
			z, other = groups[to], a
		case a.Kind == model.KindRecipe && b.Kind != model.KindRecipe:
			z, other = groups[from], b
		default:
			// With no recipe at either end there is nothing for a proxy to
			// stand beside, and the link between the boxes is all there is.
			continue
		}
		id := proxyPrefix + z.id + ":" + other.ID
		if _, ok := z.proxyOf[id]; !ok {
			if z.proxyOf == nil {
				z.proxyOf = map[string]string{}
			}
			z.proxyOf[id] = other.ID
			p := other
			p.ID = id
			p.Zone = z.id
			z.proxies = append(z.proxies, p)
		}
		if other.ID == e.From {
			e.From = id
		} else {
			e.To = id
		}
		z.proxyEdges = append(z.proxyEdges, e)
	}
}

// takeProxies moves the proxies out of the nodes and edges of an assembled
// layout, where the zones' own layouts left them, into proxies of their own.
// Their edges are renamed after the real objects on the way.
func takeProxies(out *Result, groups []*zoneGroup) {
	byID := map[string]*Proxy{}
	var order []string
	for _, z := range groups {
		for _, p := range z.proxies {
			byID[p.ID] = &Proxy{ID: p.ID, Of: z.proxyOf[p.ID], Zone: z.id}
			order = append(order, p.ID)
		}
	}
	if len(order) == 0 {
		return
	}
	nodes := out.Nodes[:0]
	for _, n := range out.Nodes {
		if p, ok := byID[n.ID]; ok {
			p.X, p.Y, p.W, p.H = n.X, n.Y, n.W, n.H
			continue
		}
		nodes = append(nodes, n)
	}
	out.Nodes = nodes
	edges := out.Edges[:0]
	for _, e := range out.Edges {
		p, ok := byID[e.From]
		if ok {
			e.From = p.Of
		} else if p, ok = byID[e.To]; ok {
			e.To = p.Of
		}
		if ok {
			p.Edges = append(p.Edges, e)
			continue
		}
		edges = append(edges, e)
	}
	out.Edges = edges
	sort.Strings(order)
	for _, id := range order {
		out.Proxies = append(out.Proxies, *byID[id])
	}
}

// ---- grouping ----

// groupByZone splits the graph's nodes by zone, keeping DSS's own zone order and
// putting the unzoned objects first — DSS calls that the default zone and shows
// it the same way. The zones DSS holds nothing in come back on their own, for
// shelve; they take no part in the arrangement.
func groupByZone(g *model.Graph) ([]*zoneGroup, []*zoneGroup, map[string]int) {
	index := map[string]int{}
	var groups []*zoneGroup

	add := func(id, name, color string) int {
		groups = append(groups, &zoneGroup{id: id, name: name, color: color})
		index[id] = len(groups) - 1
		return len(groups) - 1
	}
	for _, n := range g.Nodes {
		if n.Zone == "" {
			add("", "", "")
			break
		}
	}
	for _, z := range g.Zones {
		add(z.ID, z.Name, z.Color)
	}

	zoneOf := make(map[string]int, len(g.Nodes))
	for _, n := range g.Nodes {
		gi, ok := index[n.Zone]
		if !ok {
			// A zone the graph never declared. Parking the node with the
			// unzoned ones beats dropping it from the flow.
			gi, ok = index[""]
			if !ok {
				gi = add("", "", "")
			}
		}
		groups[gi].nodes = append(groups[gi].nodes, n)
		zoneOf[n.ID] = gi
	}

	// A declared zone holding nothing in this flow would be an empty box —
	// unless it holds nothing anywhere, which is worth a box of its own.
	empty := map[string]bool{}
	for _, z := range g.Zones {
		if z.Empty {
			empty[z.ID] = true
		}
	}
	var empties []*zoneGroup
	kept := groups[:0]
	remap := make(map[int]int, len(groups))
	for i, z := range groups {
		if len(z.nodes) == 0 {
			if z.id != "" && empty[z.id] {
				empties = append(empties, z)
			}
			continue
		}
		remap[i] = len(kept)
		z.idx = len(kept)
		kept = append(kept, z)
	}
	for id, gi := range zoneOf {
		zoneOf[id] = remap[gi]
	}
	return kept, empties, zoneOf
}

// ---- the zone graph ----

// zoneLink is the whole dependency from one zone to another, and how many
// object-level edges make it up.
//
// The weight is what the placement reasons with. A zone that hands another a
// single lookup table is not attached to it the way one that hands it forty is,
// and treating those the same is how a zone graph ends up claiming an order it
// does not have.
type zoneLink struct {
	from, to int
	weight   int
}

// zoneLinks aggregates the crossing edges. The result is sorted, so everything
// downstream of it is reproducible.
func zoneLinks(g *model.Graph, zoneOf map[string]int) []zoneLink {
	weight := map[[2]int]int{}
	for _, e := range g.Edges {
		from, okF := zoneOf[e.From]
		to, okT := zoneOf[e.To]
		if !okF || !okT || from == to {
			continue
		}
		weight[[2]int{from, to}]++
	}
	out := make([]zoneLink, 0, len(weight))
	for pair, w := range weight {
		out = append(out, zoneLink{from: pair[0], to: pair[1], weight: w})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].from != out[b].from {
			return out[a].from < out[b].from
		}
		return out[a].to < out[b].to
	})
	return out
}

// rankZones gives each zone a column: one past the deepest zone it depends on.
//
// Two zones exchanging datasets both ways is normal and not a mistake, but it
// leaves the zone graph cyclic and a layering pass has to ignore one of the two
// directions. Ignoring whichever the traversal reached second is how a project
// where every zone touches every other ends up with all its boxes in one column:
// arbitrary choices cancel out and nothing comes out upstream of anything. The
// lighter direction is dropped instead, which keeps the one carrying the shape.
func rankZones(groups []*zoneGroup, links []zoneLink) {
	succ := make([][]int, len(groups))
	weight := make(map[[2]int]int, len(links))
	for _, l := range links {
		weight[[2]int{l.from, l.to}] = l.weight
	}
	for _, l := range links {
		back := weight[[2]int{l.to, l.from}]
		if back > l.weight || (back == l.weight && l.to < l.from) {
			continue
		}
		succ[l.from] = append(succ[l.from], l.to)
	}

	// Longest path, relaxed over an order that respects what is left of the DAG.
	// Three zones or more can still form a cycle; the visiting set ignores the
	// edge that closes it, exactly as the object-level layering does.
	const (
		unseen = iota
		visiting
		done
	)
	state := make([]int, len(groups))
	order := make([]int, 0, len(groups))
	var walk func(int)
	walk = func(v int) {
		if state[v] != unseen {
			return
		}
		state[v] = visiting
		for _, w := range succ[v] {
			if state[w] != visiting {
				walk(w)
			}
		}
		state[v] = done
		order = append(order, v)
	}
	for v := range groups {
		walk(v)
	}
	for i := len(order) - 1; i >= 0; i-- {
		v := order[i]
		for _, w := range succ[v] {
			if groups[v].rank+1 > groups[w].rank {
				groups[w].rank = groups[v].rank + 1
			}
		}
	}
}

// neighbours returns, per zone, the links reaching it from either side with the
// far end resolved and the weight along with it, which is what ordering walks.
func neighbours(count int, links []zoneLink) [][]zoneLink {
	out := make([][]zoneLink, count)
	for _, l := range links {
		out[l.from] = append(out[l.from], zoneLink{from: l.from, to: l.to, weight: l.weight})
		out[l.to] = append(out[l.to], zoneLink{from: l.to, to: l.from, weight: l.weight})
	}
	return out
}

// columns groups the zones by rank, each column in its chosen order.
func columns(groups []*zoneGroup) ([][]*zoneGroup, int) {
	last := 0
	for _, z := range groups {
		if z.rank > last {
			last = z.rank
		}
	}
	out := make([][]*zoneGroup, last+1)
	for _, z := range groups {
		out[z.rank] = append(out[z.rank], z)
	}
	for _, column := range out {
		sort.SliceStable(column, func(a, b int) bool { return column[a].order < column[b].order })
	}
	return out, last
}

// orderZones decides the vertical order inside each column, by the weighted mean
// position of the zones each one exchanges with. A project has a handful of
// zones, so a couple of sweeps converge.
func orderZones(groups []*zoneGroup, links []zoneLink) {
	near := neighbours(len(groups), links)
	byRank, _ := columns(groups)
	for _, column := range byRank {
		for i, z := range column {
			z.order = i
		}
	}

	position := make([]float64, len(groups))
	for pass := 0; pass < 3; pass++ {
		for _, z := range groups {
			position[z.idx] = float64(z.order)
		}
		for _, column := range byRank {
			if len(column) < 2 {
				continue
			}
			key := make(map[*zoneGroup]float64, len(column))
			for _, z := range column {
				key[z] = weightedMean(near[z.idx], position, position[z.idx])
			}
			sort.SliceStable(column, func(a, b int) bool { return key[column[a]] < key[column[b]] })
			for i, z := range column {
				z.order = i
				position[z.idx] = float64(i)
			}
		}
	}
}

// weightedMean averages the value at each link's far end, weighted by how much
// the two zones exchange. With nothing on either side it keeps its own value,
// otherwise a zone linked to nothing drifts to the top on every sweep.
func weightedMean(near []zoneLink, value []float64, fallback float64) float64 {
	var sum, total float64
	for _, l := range near {
		w := float64(l.weight)
		sum += value[l.to] * w
		total += w
	}
	if total == 0 {
		return fallback
	}
	return sum / total
}

// ---- placement ----

// placeZones puts the boxes on the page, then slides each one vertically
// towards the zones it exchanges with.
//
// One column per rank, always: zones at the same depth in the dependency graph
// stand one above the other, aligned. That is the property the whole zoned
// layout is for — the horizontal axis means "what comes after what", so two
// zones side by side must mean one feeds the other, and only that.
//
// This used to fold a tall rank into several columns to keep the picture from
// becoming a strip, which made the arrangement fit a screen at the cost of the
// one thing it was saying: a project with twelve ingestion zones came out with
// them in three columns, and nothing on screen distinguished those columns from
// three stages of a pipeline. A tall project is a tall project; the map view and
// the zoom are what deal with its size.
//
// The vertical slide afterwards is what stops the picture being a staircase.
// Stacking every rank from the top leaves a zone opposite whatever happens to
// share its rank, and the links between boxes come out as long diagonals across
// the project.
func placeZones(groups []*zoneGroup, links []zoneLink, opts Options) {
	// La taille à laquelle la carte écrira les titres, en unités de flow. Elle
	// est la même pour toutes les zones — c'est une échelle — et elle vaut une
	// part de la hauteur de la boîte la plus courte, parce que c'est celle qui
	// contraint. Calculée ici, avant les largeurs, parce que c'est elle qui dit
	// combien de place un nom demande.
	shortest := math.Inf(1)
	for _, z := range groups {
		shortest = math.Min(shortest, z.height(opts))
	}
	if !math.IsInf(shortest, 1) {
		for _, z := range groups {
			z.titleFlow = opts.ZoneTitleShare * shortest
		}
	}
	byRank, _ := columns(groups)
	placeRanks(byRank, opts)
	alignZones(groups, byRank, links, opts)
	normalise(groups)
}

// placeRanks writes every box's position: one column per rank, left to right.
func placeRanks(byRank [][]*zoneGroup, opts Options) {
	x := 0.0
	for _, column := range byRank {
		w := 0.0
		for _, z := range column {
			w = math.Max(w, z.intrinsicW(opts))
		}
		y := 0.0
		for _, z := range column {
			// Toutes les boîtes d'une colonne à la même largeur, celle de la
			// plus large. Centrer une boîte étroite dans une colonne large
			// laissait deux vides de part et d'autre qu'aucune lecture de la
			// carte n'explique : une colonne de boîtes alignées se lit comme
			// une colonne, une colonne de boîtes de tailles différentes se lit
			// comme un désordre.
			z.colW = w
			z.x = x
			z.y = y
			y += z.height(opts) + opts.ZoneGapY
		}
		x += w + opts.ZoneGapX
	}
}

// alignZones places the boxes vertically the way assignCoords places the
// objects of a flow, and for the same reasons: each connected group of zones on
// its own, then the groups stacked.
//
// It used to slide every box towards the weighted mean of all the zones it
// exchanges with, on both sides, push the column apart, pull it back by the mean
// displacement, and finally centre every column on one axis. Each of those undid
// a link: a zone fed by one zone and feeding three was pulled off the one by the
// three, the pull-back dragged every box of a column with the one that had to
// move, and the centring then moved whole columns away from what they were
// aligned with. A zone that exchanged nothing at all sat in its column wherever
// the others left room.
func alignZones(groups []*zoneGroup, byRank [][]*zoneGroup, links []zoneLink, opts Options) {
	up, down := sides(groups, links)
	pieces := zonePieces(groups, byRank, links)
	for _, piece := range pieces {
		relaxZones(piece, up, down, opts)
	}
	stackZonePieces(pieces, opts)
}

// sides splits each zone's links by the column at their far end: up holds the
// zones in earlier columns, down the ones in later columns. A link between two
// zones of the same column — what is left of a cycle — pulls neither way.
// Two links between the same pair, one each way, count as one neighbour.
func sides(groups []*zoneGroup, links []zoneLink) (up, down [][]zoneLink) {
	up = make([][]zoneLink, len(groups))
	down = make([][]zoneLink, len(groups))
	add := func(list []zoneLink, to, weight int) []zoneLink {
		for i := range list {
			if list[i].to == to {
				list[i].weight += weight
				return list
			}
		}
		return append(list, zoneLink{to: to, weight: weight})
	}
	for _, l := range links {
		a, b := groups[l.from], groups[l.to]
		switch {
		case a.rank < b.rank:
			down[a.idx] = add(down[a.idx], b.idx, l.weight)
			up[b.idx] = add(up[b.idx], a.idx, l.weight)
		case a.rank > b.rank:
			up[a.idx] = add(up[a.idx], b.idx, l.weight)
			down[b.idx] = add(down[b.idx], a.idx, l.weight)
		}
	}
	return up, down
}

// zonePieces returns each connected group of zones as its own set of columns,
// in the order orderZones left them. The groups come in the order they stood
// in, by the mean of their zones' relative positions in their columns.
func zonePieces(groups []*zoneGroup, byRank [][]*zoneGroup, links []zoneLink) [][][]*zoneGroup {
	parent := make([]int, len(groups))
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
	for _, l := range links {
		parent[find(l.from)] = find(l.to)
	}

	type piece struct {
		columns [][]*zoneGroup
		at      float64
		size    int
	}
	byRoot := map[int]*piece{}
	var pieces []*piece
	for r, column := range byRank {
		for i, z := range column {
			root := find(z.idx)
			p := byRoot[root]
			if p == nil {
				p = &piece{columns: make([][]*zoneGroup, len(byRank))}
				byRoot[root] = p
				pieces = append(pieces, p)
			}
			p.columns[r] = append(p.columns[r], z)
			p.at += (float64(i) + 0.5) / float64(len(column))
			p.size++
		}
	}
	sort.SliceStable(pieces, func(a, b int) bool {
		return pieces[a].at/float64(pieces[a].size) < pieces[b].at/float64(pieces[b].size)
	})
	out := make([][][]*zoneGroup, len(pieces))
	for i, p := range pieces {
		out[i] = p.columns
	}
	return out
}

// relaxZones is relaxPiece for boxes: columns stacked from the top, then
// alternate passes that move each box to the middle of the zones on one side
// and restore the gaps.
func relaxZones(columns [][]*zoneGroup, up, down [][]zoneLink, opts Options) {
	for _, column := range columns {
		y := 0.0
		for _, z := range column {
			z.y = y
			y += z.height(opts) + opts.ZoneGapY
		}
	}
	byIdx := map[int]*zoneGroup{}
	for _, column := range columns {
		for _, z := range column {
			byIdx[z.idx] = z
		}
	}
	middle := func(idx int) float64 { return byIdx[idx].middle(opts) }

	const passes = 8
	for pass := 0; pass < passes; pass++ {
		// Alternate direction so neither end of the project dominates.
		if pass%2 == 0 {
			for r := 1; r < len(columns); r++ {
				aimZones(columns[r], up, down, middle, opts)
				separateZones(columns[r], opts)
			}
		} else {
			for r := len(columns) - 2; r >= 0; r-- {
				aimZones(columns[r], down, up, middle, opts)
				separateZones(columns[r], opts)
			}
		}
	}
	straightenZones(columns, up, down, opts)
}

// straightenZones takes the last few points off a link that is nearly level.
// The passes above alternate between aiming at one side and the other and stop
// wherever the eighth one happens to leave them, so a zone fed by one of its own
// stands a few points off it, which a link drawn between two nearly level boxes
// shows as a slant nobody asked for. Only a near miss is closed: a zone the
// relaxation put far from its upstream stands there for a reason — it is between
// two — and pulling it level would drag its whole fan with it.
//
// Left to right, so that what a box is snapped to is already where it will stay,
// and one separation per column afterwards, which moves a neighbour only if the
// snap took the room it had.
func straightenZones(columns [][]*zoneGroup, up, down [][]zoneLink, opts Options) {
	byIdx := map[int]*zoneGroup{}
	for _, column := range columns {
		for _, z := range column {
			byIdx[z.idx] = z
		}
	}
	for r := 1; r < len(columns); r++ {
		for _, z := range columns[r] {
			var from *zoneGroup
			best := math.Inf(1)
			for _, l := range up[z.idx] {
				// Only a zone that feeds nothing else: standing level with one of
				// several would take the fan out of its middle.
				if len(down[l.to]) != 1 {
					continue
				}
				u := byIdx[l.to]
				if d := math.Abs(u.middle(opts) - z.middle(opts)); d < best {
					from, best = u, d
				}
			}
			if from != nil && best <= math.Min(z.height(opts), from.height(opts))/4 {
				z.y = from.middle(opts) - z.height(opts)/2
			}
		}
		separateZones(columns[r], opts)
	}
}

// aimZones moves each box of a column to the middle of its neighbours on one
// side — of its own neighbours when it has any, those whose only link on the
// facing side (back) is to this zone. It is relax, for the reason given there:
// a zone fed by one zone of its own and one it shares stands level with its
// own, and only the link to the shared one leaves at an angle. A box with no
// neighbour on that side stays where it is.
//
// The mean is not weighted by how much each link carries. A zone handing three
// tables to one zone and one to another was pulled towards the first, and the
// zone feeding it followed, so a fan of two came out lopsided around its
// source. How much a link carries already decided the columns and the order;
// once they are set, a balanced picture is what reads.
func aimZones(column []*zoneGroup, side, back [][]zoneLink, middle func(int) float64, opts Options) {
	for _, z := range column {
		near := side[z.idx]
		if len(near) == 0 {
			continue
		}
		var sum, own float64
		var owned int
		for _, l := range near {
			m := middle(l.to)
			sum += m
			if len(back[l.to]) == 1 {
				own += m
				owned++
			}
		}
		target := sum / float64(len(near))
		if owned > 0 {
			target = own / float64(owned)
		}
		z.y = target - z.height(opts)/2
	}
}

// separateZones restores the gap between the boxes of a column in their
// established order, moving them as little as it can — separate's isotonic
// regression, with the gap each box owes measured from middle to middle since
// the boxes are not all the same height.
func separateZones(column []*zoneGroup, opts Options) {
	if len(column) == 0 {
		return
	}
	owed := make([]float64, len(column))
	for i := 1; i < len(column); i++ {
		owed[i] = owed[i-1] + column[i-1].height(opts)/2 + opts.ZoneGapY + column[i].height(opts)/2
	}
	type run struct {
		sum   float64
		count int
	}
	runs := make([]run, 0, len(column))
	for i, z := range column {
		runs = append(runs, run{sum: z.middle(opts) - owed[i], count: 1})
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
			column[i].y = base + owed[i] - column[i].height(opts)/2
			i++
		}
	}
}

// stackZonePieces puts the groups of zones one under the other, each keeping
// its own shape, with the wider gap between them that says they exchange
// nothing. Every group has a zone in the first column — the one it starts from
// — so stacking by the groups' overall extent is what keeps two of them from
// ever standing side by side, which would read as one feeding the other.
func stackZonePieces(pieces [][][]*zoneGroup, opts Options) {
	edge := 0.0
	for i, piece := range pieces {
		top, bottom := math.Inf(1), math.Inf(-1)
		for _, column := range piece {
			for _, z := range column {
				top, bottom = math.Min(top, z.y), math.Max(bottom, z.y+z.height(opts))
			}
		}
		if i == 0 {
			edge = top
		}
		shift := edge - top
		for _, column := range piece {
			for _, z := range column {
				z.y += shift
			}
		}
		edge = bottom + shift + opts.ZoneGapY + opts.ZoneBranchGap
	}
}

// normalise translates the arrangement so it starts at the origin, which is what
// the renderer's fit-to-viewport assumes.
func normalise(groups []*zoneGroup) {
	minX, minY := math.Inf(1), math.Inf(1)
	for _, z := range groups {
		minX = math.Min(minX, z.x)
		minY = math.Min(minY, z.y)
	}
	if math.IsInf(minX, 1) {
		return
	}
	for _, z := range groups {
		z.x -= minX
		z.y -= minY
	}
}

// ---- assembly ----

// assemble translates every zone's own layout into flow space, records the
// boxes, and builds the one link per pair of zones that stands for everything
// running between them.
func assemble(g *model.Graph, groups []*zoneGroup, zoneOf map[string]int, links []zoneLink, opts Options) Result {
	var out Result
	placed := make(map[string]Node, len(g.Nodes))
	boxes := make([]ZoneBox, len(groups))

	for _, z := range groups {
		ox, oy := z.origin(opts)
		appendShifted(&out, z.res, ox, oy)
		out.Crossings += z.res.Crossings

		box := ZoneBox{
			ID: z.id, Name: z.name, Color: z.color,
			X: z.x, Y: z.y, W: z.width(opts), H: z.height(opts),
		}
		for _, n := range z.nodes {
			switch n.Kind {
			case model.KindDataset:
				box.Datasets++
			case model.KindRecipe:
				box.Recipes++
			default:
				box.Others++
			}
		}
		boxes[z.idx] = box
		// The default zone gets a box like any other: DSS shows it that way, and
		// without one the objects it holds would sit on the page with nothing
		// around them.
		out.Zones = append(out.Zones, box)
		out.Width = math.Max(out.Width, box.X+box.W)
		out.Height = math.Max(out.Height, box.Y+box.H)
	}
	takeProxies(&out, groups)
	for i := range out.Nodes {
		placed[out.Nodes[i].ID] = out.Nodes[i]
	}

	for _, e := range g.Edges {
		from, okF := zoneOf[e.From]
		to, okT := zoneOf[e.To]
		if !okF || !okT || from == to {
			continue
		}
		a, okA := placed[e.From]
		b, okB := placed[e.To]
		if !okA || !okB {
			continue
		}
		out.Edges = append(out.Edges, Edge{From: e.From, To: e.To, Points: betweenNodes(a, b), Cross: true})
	}

	byRank, _ := columns(groups)
	for _, l := range links {
		a, b := groups[l.from], groups[l.to]
		if points := routeZoneLink(a, b, byRank, opts); points != nil {
			out.ZoneLinks = append(out.ZoneLinks, ZoneLink{
				From: a.id, To: b.id, Count: l.weight, Points: points,
			})
		}
	}

	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].ID < out.Nodes[j].ID })
	return out
}

// betweenNodes anchors a crossing edge on the sides of the two cards that face
// each other. It is only drawn when one of its ends is being asked about, but
// when it is drawn it should not leave from the wrong side of the card.
func betweenNodes(a, b Node) []Point {
	switch {
	case b.X >= a.X+a.W:
		return []Point{{X: a.X + a.W, Y: a.Y + a.H/2}, {X: b.X, Y: b.Y + b.H/2}}
	case b.X+b.W <= a.X:
		return []Point{{X: a.X, Y: a.Y + a.H/2}, {X: b.X + b.W, Y: b.Y + b.H/2}}
	case b.Y >= a.Y:
		return []Point{{X: a.X + a.W/2, Y: a.Y + a.H}, {X: b.X + b.W/2, Y: b.Y}}
	default:
		return []Point{{X: a.X + a.W/2, Y: a.Y}, {X: b.X + b.W/2, Y: b.Y + b.H}}
	}
}

// routeZoneLink builds the path a zone link takes between two boxes.
//
// A link that skips a column would otherwise run straight through whatever
// stands in that column. Drawn behind the boxes it then disappears and comes out
// the far side, which reads as a link starting there — the one thing the zone
// graph must not say; drawn over them it writes a line across somebody else's
// flow. So it is routed the way the object-level layout routes an edge spanning
// several layers: out of the source box, through the gap between the boxes of
// every column it crosses, and into the target. The vertical moves happen in the
// space between columns, which is empty by construction, and inside a column the
// path is level and in a gap.
func routeZoneLink(a, b *zoneGroup, byRank [][]*zoneGroup, opts Options) []Point {
	// Every link into or out of a zone uses the same anchor: the middle of the
	// side it leaves by. A box with four links leaving it should read as one
	// zone feeding four, not as four unrelated lines that happen to start near
	// each other, and fanning the anchors out along the border is what makes the
	// second reading possible.
	from, to := anchor(a, b, opts), anchor(b, a, opts)

	points := []Point{from}
	if step := direction(a, b); step != 0 {
		for r := a.rank + step; r != b.rank; r += step {
			column := byRank[r]
			if len(column) == 0 {
				continue
			}
			left, right := columnEdges(column, opts)
			// Where the link would like to be as it reaches this column, and the
			// nearest gap that will actually let it through.
			want := from.Y + (to.Y-from.Y)*(left-from.X)/(to.X-from.X)
			y := freeLane(column, want, opts)
			if step > 0 {
				points = append(points, Point{X: left, Y: y}, Point{X: right, Y: y})
			} else {
				points = append(points, Point{X: right, Y: y}, Point{X: left, Y: y})
			}
		}
	}
	points = append(points, to)

	// Two zones that feed each other share both anchors, so the second link
	// would be the first one drawn again. The one running against the flow is
	// bowed aside — it is the exception in the project's shape and reads as one.
	if against(a, b) {
		points = bow(points, opts.ZoneBow)
	}
	return points
}

// anchor is where a link between two zones meets the first one: the middle of
// the side facing the other, held a little clear of the border because the
// renderer draws these links behind the boxes and an arrowhead landing exactly
// on a border would be half swallowed by the box it points at.
func anchor(z, towards *zoneGroup, opts Options) Point {
	w, h := z.width(opts), z.height(opts)
	gap := opts.ZoneLinkGap
	switch {
	case towards.rank > z.rank:
		return Point{X: z.x + w + gap, Y: z.y + h/2}
	case towards.rank < z.rank:
		return Point{X: z.x - gap, Y: z.y + h/2}
	case towards.y > z.y:
		return Point{X: z.x + w/2, Y: z.y + h + gap}
	default:
		return Point{X: z.x + w/2, Y: z.y - gap}
	}
}

// direction is the way the columns are walked between two zones, or 0 when they
// share one and there is nothing in between.
func direction(a, b *zoneGroup) int {
	switch {
	case b.rank > a.rank:
		return 1
	case b.rank < a.rank:
		return -1
	}
	return 0
}

// against reports whether a link runs backwards through the project — upstream
// in the ranks, or upwards inside a column.
func against(a, b *zoneGroup) bool {
	if a.rank != b.rank {
		return b.rank < a.rank
	}
	return b.y < a.y
}

// bow pushes a path's middle sideways, leaving its ends where they are.
func bow(points []Point, by float64) []Point {
	first, last := points[0], points[len(points)-1]
	dx, dy := last.X-first.X, last.Y-first.Y
	d := math.Hypot(dx, dy)
	if d == 0 {
		return points
	}
	nx, ny := dy/d*by, -dx/d*by
	out := make([]Point, 0, len(points)+1)
	out = append(out, first)
	if len(points) == 2 {
		out = append(out, Point{X: (first.X+last.X)/2 + nx, Y: (first.Y+last.Y)/2 + ny})
	}
	for _, p := range points[1 : len(points)-1] {
		out = append(out, Point{X: p.X + nx, Y: p.Y + ny})
	}
	return append(out, last)
}

// columnEdges is the horizontal span a column's boxes occupy.
func columnEdges(column []*zoneGroup, opts Options) (left, right float64) {
	left, right = math.Inf(1), math.Inf(-1)
	for _, z := range column {
		left = math.Min(left, z.x)
		right = math.Max(right, z.x+z.width(opts))
	}
	return left, right
}

// freeLane is the height at which a link can cross a column without running
// through one of its boxes: the gap nearest the height it wanted to be at. The
// boxes of a column are stacked in order with a wide gap between them, so there
// is always one, and above the first and below the last count as gaps too.
func freeLane(column []*zoneGroup, want float64, opts Options) float64 {
	best, closest := want, math.Inf(1)
	consider := func(y float64) {
		if d := math.Abs(y - want); d < closest {
			best, closest = y, d
		}
	}
	consider(column[0].y - opts.ZoneGapY/2)
	for i := 1; i < len(column); i++ {
		above := column[i-1]
		consider((above.y + above.height(opts) + column[i].y) / 2)
	}
	last := column[len(column)-1]
	consider(last.y + last.height(opts) + opts.ZoneGapY/2)
	return best
}
