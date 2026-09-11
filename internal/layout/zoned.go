package layout

// Layout for a project that has flow zones.
//
// A zone is not a hint about where nodes should go — it is a partition of the
// project its authors made on purpose. So the layout follows it literally: each
// zone is laid out on its own, as if it were a small flow, and then the zones
// themselves are laid out against each other using the dependencies that cross
// between them.
//
// That is what makes the picture clean. Earlier attempts kept one global
// layering and tried to keep each zone together inside it — first by drawing a
// box around wherever a zone's nodes landed, then by reserving a horizontal band
// for each. Both fail on a real project for the same reason: one global layering
// answers to the dependency graph, and a zone cuts across it. The nodes go where
// the edges pull them and the zone is left to be described after the fact, which
// on a project with a dozen zones means a dozen overlapping rectangles.
//
// Here nothing has to be described after the fact. A zone's box is the box its
// own layout produced, the boxes are placed in a grid, and they cannot overlap
// because they are given separate cells.
//
// What it costs: an edge between two zones is drawn as a straight run between
// two boxes rather than routed around anything, and it can pass over a box in
// between. The renderer draws those differently so they read as what they are —
// a link leaving the zone — and the alternative, routing them, would mean
// giving the space between zones its own channel layout for a gain no one asked
// for.

import (
	"math"
	"sort"

	"dku/internal/model"
)

// zoneGroup is one zone and the layout of its own sub-flow.
type zoneGroup struct {
	id    string // "" for the objects DSS puts in no zone
	name  string
	color string

	nodes []model.Node
	res   Result // laid out in the zone's own coordinates, from (0,0)

	idx   int     // position in the group slice, for the small graph above
	layer int     // column in the zone dependency graph
	order int     // position within that column
	x, y  float64 // where the zone's box lands in flow space
}

func (z *zoneGroup) boxWidth(opts Options) float64 { return z.res.Width + 2*opts.ZonePad }
func (z *zoneGroup) boxHeight(opts Options) float64 {
	return z.res.Height + opts.ZonePadTop + opts.ZonePad
}

func computeZoned(g *model.Graph, opts Options) Result {
	groups, zoneOf := groupByZone(g)
	if len(groups) < 2 {
		// Everything in one zone: the grid would be a single cell, so this is
		// the plain layout with a box drawn round it.
		return withSingleBox(g, groups, computePlain(g, opts), opts)
	}

	for _, z := range groups {
		z.res = layoutZone(g.ProjectKey, z.nodes, g.Edges, opts)
	}

	layerZones(groups, zoneOf, g)
	orderZones(groups, zoneOf, g)
	placeZones(groups, opts)

	return assemble(g, groups, zoneOf, opts)
}

// layoutZone lays out one zone's own sub-flow.
//
// Only the edges that stay inside the zone shape it; NewGraph drops the rest,
// since their other end is not here. That leaves a question the plain pipeline
// answers badly: what to do with the objects a zone holds that depend on nothing
// else *in that zone*. Layering puts every one of them in layer 0, and a zone
// grouping forty tables that are each read by a recipe somewhere else becomes a
// single column forty cards tall — which is most of what made a real project
// unreadable here.
//
// So those are taken out and packed into a block, roughly as wide as it is tall,
// ahead of whatever structure the zone does have. They have no internal order to
// respect, and a block reads at a glance where a column has to be scrolled.
func layoutZone(projectKey string, nodes []model.Node, edges []model.Edge, opts Options) Result {
	sub := model.NewGraph(projectKey, nodes, edges)

	degree := make(map[string]int, len(nodes))
	for _, e := range sub.Edges {
		degree[e.From]++
		degree[e.To]++
	}
	var loose, linked []model.Node
	for _, n := range nodes {
		if degree[n.ID] == 0 {
			loose = append(loose, n)
		} else {
			linked = append(linked, n)
		}
	}
	if len(loose) == 0 {
		return computePlain(sub, opts)
	}

	block := gridLayout(loose, opts)
	if len(linked) == 0 {
		return block
	}

	core := computePlain(model.NewGraph(projectKey, linked, edges), opts)

	// Side by side, each centred against the taller of the two.
	height := math.Max(block.Height, core.Height)
	blockDY := (height - block.Height) / 2
	coreDX := block.Width + opts.LayerGap
	coreDY := (height - core.Height) / 2

	out := Result{
		Width:     coreDX + core.Width,
		Height:    height,
		Crossings: core.Crossings,
	}
	for _, n := range block.Nodes {
		n.Y += blockDY
		out.Nodes = append(out.Nodes, n)
	}
	for _, n := range core.Nodes {
		n.X += coreDX
		n.Y += coreDY
		out.Nodes = append(out.Nodes, n)
	}
	for _, e := range core.Edges {
		points := make([]Point, len(e.Points))
		for i, p := range e.Points {
			points[i] = Point{X: p.X + coreDX, Y: p.Y + coreDY}
		}
		e.Points = points
		out.Edges = append(out.Edges, e)
	}
	return out
}

// gridLayout packs nodes that have no dependency on each other into a block,
// column by column, proportioned so the block comes out roughly square rather
// than as a column or a strip.
func gridLayout(nodes []model.Node, opts Options) Result {
	cellW := opts.NodeWidth + opts.LayerGap
	cellH := opts.NodeHeight + opts.RowGap

	// A block of c columns is c*cellW wide and (n/c)*cellH tall; equal sides
	// give c = sqrt(n * cellH / cellW).
	columns := int(math.Round(math.Sqrt(float64(len(nodes)) * cellH / cellW)))
	if columns < 1 {
		columns = 1
	}
	rows := (len(nodes) + columns - 1) / columns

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
	usedColumns := (len(nodes) + rows - 1) / rows
	out.Width = float64(usedColumns)*cellW - opts.LayerGap
	out.Height = float64(min(rows, len(nodes)))*cellH - opts.RowGap
	return out
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// groupByZone splits the graph's nodes by zone, keeping DSS's own zone order and
// putting the unzoned objects first — DSS calls that the default zone and shows
// it the same way.
func groupByZone(g *model.Graph) ([]*zoneGroup, map[string]int) {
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
			// A zone the graph never declared. Rather than drop the node, park
			// it with the unzoned ones, creating that group if needed.
			gi, ok = index[""]
			if !ok {
				gi = add("", "", "")
			}
		}
		groups[gi].nodes = append(groups[gi].nodes, n)
		zoneOf[n.ID] = gi
	}

	// A declared zone with nothing in this flow would be an empty cell.
	kept := groups[:0]
	remap := make(map[int]int, len(groups))
	for i, z := range groups {
		if len(z.nodes) == 0 {
			continue
		}
		remap[i] = len(kept)
		z.idx = len(kept)
		kept = append(kept, z)
	}
	for id, gi := range zoneOf {
		zoneOf[id] = remap[gi]
	}
	return kept, zoneOf
}

// zoneEdges returns, for each zone, the zones it feeds — the dependency graph
// one level up, with duplicates collapsed.
func zoneEdges(g *model.Graph, zoneOf map[string]int, n int) [][]int {
	seen := make(map[[2]int]bool)
	out := make([][]int, n)
	for _, e := range g.Edges {
		from, okF := zoneOf[e.From]
		to, okT := zoneOf[e.To]
		if !okF || !okT || from == to {
			continue
		}
		if seen[[2]int{from, to}] {
			continue
		}
		seen[[2]int{from, to}] = true
		out[from] = append(out[from], to)
	}
	return out
}

// layerZones puts each zone in a column: one past the deepest zone it depends
// on. Zones can depend on each other both ways — two zones that exchange
// datasets are common and not a mistake — so the walk carries a visiting set and
// ignores the edges that close a cycle, exactly as the node-level layering does.
func layerZones(groups []*zoneGroup, zoneOf map[string]int, g *model.Graph) {
	succ := zoneEdges(g, zoneOf, len(groups))

	const (
		white = 0
		grey  = 1
		black = 2
	)
	state := make([]int, len(groups))

	// Longest path, computed by relaxing over an order that respects the DAG.
	order := make([]int, 0, len(groups))
	var topo func(int)
	topo = func(v int) {
		if state[v] != white {
			return
		}
		state[v] = grey
		for _, w := range succ[v] {
			topo(w)
		}
		state[v] = black
		order = append(order, v)
	}
	for v := range groups {
		topo(v)
	}
	// order is reverse topological; relax from the end.
	for i := len(order) - 1; i >= 0; i-- {
		v := order[i]
		for _, w := range succ[v] {
			if groups[v].layer+1 > groups[w].layer {
				groups[w].layer = groups[v].layer + 1
			}
		}
	}
}

// orderZones decides the vertical order inside each column, by the average
// position of the zones feeding into it. Two sweeps are plenty: a project has a
// handful of zones, not a thousand.
func orderZones(groups []*zoneGroup, zoneOf map[string]int, g *model.Graph) {
	succ := zoneEdges(g, zoneOf, len(groups))
	pred := make([][]int, len(groups))
	for from, tos := range succ {
		for _, to := range tos {
			pred[to] = append(pred[to], from)
		}
	}

	byLayer := map[int][]*zoneGroup{}
	maxLayer := 0
	for _, z := range groups {
		byLayer[z.layer] = append(byLayer[z.layer], z)
		if z.layer > maxLayer {
			maxLayer = z.layer
		}
	}
	index := map[*zoneGroup]int{}
	for _, column := range byLayer {
		for i, z := range column {
			z.order = i
			index[z] = i
		}
	}

	position := make([]float64, len(groups))
	for i, z := range groups {
		position[i] = float64(z.order)
	}

	sweep := func(side [][]int) {
		for l := 0; l <= maxLayer; l++ {
			column := byLayer[l]
			if len(column) < 2 {
				continue
			}
			key := make(map[*zoneGroup]float64, len(column))
			for _, z := range column {
				gi := z.idx
				neighbours := side[gi]
				if len(neighbours) == 0 {
					key[z] = position[gi]
					continue
				}
				sum := 0.0
				for _, n := range neighbours {
					sum += position[n]
				}
				key[z] = sum / float64(len(neighbours))
			}
			sort.SliceStable(column, func(a, b int) bool { return key[column[a]] < key[column[b]] })
			for i, z := range column {
				z.order = i
				position[z.idx] = float64(i)
			}
		}
	}

	for pass := 0; pass < 2; pass++ {
		sweep(pred)
		sweep(succ)
	}
}

// placeZones lays the boxes out in their grid: one column per layer, as wide as
// its widest zone, and the zones of a column stacked in the order just chosen.
func placeZones(groups []*zoneGroup, opts Options) {
	byLayer := map[int][]*zoneGroup{}
	maxLayer := 0
	for _, z := range groups {
		byLayer[z.layer] = append(byLayer[z.layer], z)
		if z.layer > maxLayer {
			maxLayer = z.layer
		}
	}

	x := 0.0
	for l := 0; l <= maxLayer; l++ {
		column := byLayer[l]
		sort.SliceStable(column, func(a, b int) bool { return column[a].order < column[b].order })

		width := 0.0
		for _, z := range column {
			if w := z.boxWidth(opts); w > width {
				width = w
			}
		}
		y := 0.0
		for _, z := range column {
			z.x = x
			z.y = y
			y += z.boxHeight(opts) + opts.ZoneGapY
		}
		x += width + opts.ZoneGapX
	}
}

// assemble translates every zone's local layout into flow space and adds the
// edges that cross between zones.
func assemble(g *model.Graph, groups []*zoneGroup, zoneOf map[string]int, opts Options) Result {
	var out Result
	placed := make(map[string]Node, len(g.Nodes))

	for _, z := range groups {
		ox := z.x + opts.ZonePad
		oy := z.y + opts.ZonePadTop

		for _, n := range z.res.Nodes {
			n.X += ox
			n.Y += oy
			out.Nodes = append(out.Nodes, n)
			placed[n.ID] = n
		}
		for _, e := range z.res.Edges {
			points := make([]Point, len(e.Points))
			for i, p := range e.Points {
				points[i] = Point{X: p.X + ox, Y: p.Y + oy}
			}
			e.Points = points
			out.Edges = append(out.Edges, e)
		}
		out.Crossings += z.res.Crossings

		if z.id != "" {
			out.Zones = append(out.Zones, ZoneBox{
				ID: z.id, Name: z.name, Color: z.color,
				X: z.x, Y: z.y, W: z.boxWidth(opts), H: z.boxHeight(opts),
			})
		}
		if right := z.x + z.boxWidth(opts); right > out.Width {
			out.Width = right
		}
		if bottom := z.y + z.boxHeight(opts); bottom > out.Height {
			out.Height = bottom
		}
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
		out.Edges = append(out.Edges, Edge{
			From: e.From,
			To:   e.To,
			Points: []Point{
				{X: a.X + a.W, Y: a.Y + a.H/2},
				{X: b.X, Y: b.Y + b.H/2},
			},
			Cross: true,
		})
	}

	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].ID < out.Nodes[j].ID })
	return out
}

// withSingleBox draws the box for a project whose objects all sit in one zone.
func withSingleBox(g *model.Graph, groups []*zoneGroup, res Result, opts Options) Result {
	if len(groups) != 1 || groups[0].id == "" {
		return res
	}
	z := groups[0]
	for i := range res.Nodes {
		res.Nodes[i].X += opts.ZonePad
		res.Nodes[i].Y += opts.ZonePadTop
	}
	for _, e := range res.Edges {
		for i := range e.Points {
			e.Points[i].X += opts.ZonePad
			e.Points[i].Y += opts.ZonePadTop
		}
	}
	res.Zones = []ZoneBox{{
		ID: z.id, Name: z.name, Color: z.color,
		X: 0, Y: 0,
		W: res.Width + 2*opts.ZonePad,
		H: res.Height + opts.ZonePadTop + opts.ZonePad,
	}}
	res.Width += 2 * opts.ZonePad
	res.Height += opts.ZonePadTop + opts.ZonePad
	return res
}
