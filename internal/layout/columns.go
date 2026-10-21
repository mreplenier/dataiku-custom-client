package layout

// The column lineage of a dataset, laid out: tables in layers, their columns as
// rows, a link from a row to a row.
//
// Not the flow's layout with taller cards. A flow is wired card to card, and its
// crossings are counted between cards; here the wires end on rows, so what has
// to be ordered to keep them apart is the rows inside each table as much as the
// tables in each layer. The table that was asked about keeps its schema's order
// — it is the one being read — and every other one is ordered to face it.

import (
	"math"
	"sort"
	"strings"
)

var lower = strings.ToLower

// The measures of a table, in flow units; columns.js draws with the same ones.
// The header is a flow card's height, so that a card opening into a table
// grows downwards and its name does not move.
const (
	colHeader   = 46.0
	colRow      = 24.0
	colFoot     = 22.0 // the "+ N autres colonnes" line
	colPadEnd   = 6.0
	colWidthMin = 210.0 // a flow card's width
	colWidthMax = 380.0
	colGap      = 32.0  // between two tables of a layer
	colLayerGap = 170.0 // between layers, where the links bend
	colNameFont = 12.0
	colTypeFont = 11.0
	colStopH    = 58.0 // a recipe that could not be read: a name and why

	// Lanes, as the flow draws them: a band above the tables for the headers,
	// and a wider gap where one lane's columns give way to the next's — the
	// gap is what tells one kind of zone from the next.
	colLaneHead = 44.0
	colLaneGap  = 240.0
)

// ColBox is a table to lay out, or a recipe the lineage stopped at.
type ColBox struct {
	ID      string
	Title   string
	Sub     string
	Columns []ColCell
	// Others is how many columns the box does not show; a line says so.
	Others int
	Focus  bool
	Stop   bool
	// Lane is the place, from 1, of the flow lane the box's zone stands in;
	// 0 for a box in none — another project's table, a project without lanes.
	Lane int
}

// ColCell is one row.
type ColCell struct {
	Name string
	Type string
}

// ColWire is a link to lay out. A wire to or from a stop has no column there.
type ColWire struct {
	From, FromCol string
	To, ToCol     string
}

// ColPlacedBox is a box where it goes, with the centre line of each row.
type ColPlacedBox struct {
	ID    string    `json:"id"`
	X     float64   `json:"x"`
	Y     float64   `json:"y"`
	W     float64   `json:"w"`
	H     float64   `json:"h"`
	Layer int       `json:"layer"`
	Rows  []ColRowY `json:"rows,omitempty"`
}

// ColRowY is a row, in the order drawn, and the y of its centre.
type ColRowY struct {
	Name string  `json:"name"`
	Type string  `json:"type,omitempty"`
	Y    float64 `json:"y"`
}

// ColPlacedWire is a wire's two ends: out of the right edge of one row, into
// the left edge of the other.
type ColPlacedWire struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// ColPlacedLane is a lane's run of columns: X and W span its tables, and its
// header is written in the band above Top, where the tables start.
type ColPlacedLane struct {
	Lane   int     `json:"-"`
	X      float64 `json:"x"`
	W      float64 `json:"w"`
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Tables int     `json:"tables"`
}

// ColLayout is the whole picture.
type ColLayout struct {
	Boxes  []ColPlacedBox  `json:"boxes"`
	Wires  []ColPlacedWire `json:"wires"`
	Lanes  []ColPlacedLane `json:"lanes,omitempty"`
	Width  float64         `json:"width"`
	Height float64         `json:"height"`
}

type colNode struct {
	box   ColBox
	w, h  float64
	layer int
	col   int // the column it stands in: its layer, or its place in its lane's run
	y     float64
	rows  []ColCell // in the order drawn
	rowAt map[string]int
	ins   []int // wires into this box
	outs  []int // wires out of it
	x     float64
}

// LayoutColumns places a column lineage. Wires and boxes keep their indexes:
// the n-th wire placed is the n-th wire given.
func LayoutColumns(boxes []ColBox, wires []ColWire, charScale float64) *ColLayout {
	nodes := make([]*colNode, len(boxes))
	index := map[string]int{}
	for i, b := range boxes {
		n := &colNode{box: b, rows: append([]ColCell(nil), b.Columns...)}
		n.w, n.h = colSize(b, charScale)
		nodes[i] = n
		index[b.ID] = i
	}
	for i, w := range wires {
		a, okA := index[w.From]
		b, okB := index[w.To]
		if !okA || !okB {
			continue
		}
		nodes[a].outs = append(nodes[a].outs, i)
		nodes[b].ins = append(nodes[b].ins, i)
	}
	colLayers(nodes, wires, index)
	laned := colColumns(nodes)

	// The columns, each in an order to be improved on.
	var layers [][]*colNode
	for _, n := range nodes {
		for len(layers) <= n.col {
			layers = append(layers, nil)
		}
		layers[n.col] = append(layers[n.col], n)
	}
	for _, layer := range layers {
		sort.SliceStable(layer, func(i, j int) bool {
			if layer[i].box.Focus != layer[j].box.Focus {
				return layer[i].box.Focus
			}
			return layer[i].box.ID < layer[j].box.ID
		})
		stack(layer, nil)
	}

	// Alternate sweeps, as the flow's own ordering does: each table faces the
	// rows it is wired to, then its rows are put in the order of what they face.
	rowY := func(n *colNode, col string) (float64, bool) {
		if col == "" {
			return n.y + n.h/2, true
		}
		i, ok := n.rowAt[lower(col)]
		if !ok {
			return 0, false
		}
		return n.y + colHeader + float64(i)*colRow + colRow/2, true
	}
	other := func(n *colNode, wi int) (float64, bool) {
		w := wires[wi]
		if w.From == n.box.ID {
			return rowY(nodes[index[w.To]], w.ToCol)
		}
		return rowY(nodes[index[w.From]], w.FromCol)
	}
	ownCol := func(n *colNode, wi int) string {
		w := wires[wi]
		if w.From == n.box.ID {
			return w.FromCol
		}
		return w.ToCol
	}
	for _, n := range nodes {
		n.index()
	}
	// face reorders a table's rows by what they are wired to, then says where
	// the table would stand with its wires as level as they can be on average.
	face := func(n *colNode) float64 {
		// Rows first, then the table: a table placed on rows still in their
		// old order would be placed for an order it no longer has.
		if !n.box.Focus && len(n.rows) > 1 {
			bary := map[string]float64{}
			for _, wi := range append(append([]int{}, n.ins...), n.outs...) {
				col := lower(ownCol(n, wi))
				if y, ok := other(n, wi); ok {
					bary[col] += y
					bary[col+"\x00n"]++
				}
			}
			pos := make([]float64, len(n.rows))
			for i, r := range n.rows {
				k := lower(r.Name)
				if c := bary[k+"\x00n"]; c > 0 {
					pos[i] = bary[k] / c
				} else {
					pos[i] = math.Inf(1)
				}
			}
			idx := make([]int, len(n.rows))
			for i := range idx {
				idx[i] = i
			}
			sort.SliceStable(idx, func(a, b int) bool { return pos[idx[a]] < pos[idx[b]] })
			rows := make([]ColCell, len(n.rows))
			for i, k := range idx {
				rows[i] = n.rows[k]
			}
			n.rows = rows
			n.index()
		}
		var sum, cnt float64
		for _, wi := range append(append([]int{}, n.ins...), n.outs...) {
			y, ok := other(n, wi)
			if !ok {
				continue
			}
			own, _ := rowY(n, ownCol(n, wi))
			sum += y - (own - n.y)
			cnt++
		}
		if cnt == 0 {
			return n.y
		}
		return sum / cnt
	}
	sweeps := func(count int, pinned map[*colNode]float64) {
		for sweep := 0; sweep < count; sweep++ {
			order := make([]int, len(layers))
			for i := range order {
				order[i] = i
			}
			if sweep%2 == 1 {
				for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
					order[i], order[j] = order[j], order[i]
				}
			}
			for _, li := range order {
				layer := layers[li]
				desired := map[*colNode]float64{}
				for _, n := range layer {
					if y, ok := pinned[n]; ok {
						desired[n] = y
					} else {
						desired[n] = face(n)
					}
				}
				sort.SliceStable(layer, func(i, j int) bool { return desired[layer[i]] < desired[layer[j]] })
				stack(layer, desired)
			}
		}
	}
	sweeps(8, nil)

	// A barycentre over both sides puts a table halfway between its
	// neighbours, so a chain of tables each read whole by the next settles on
	// a straight ramp from what pulls its first end to what pulls its last: a
	// step at every table, and every one of its wires slanted. The chains are
	// lined up instead, each as one block, and what is not in a chain faces
	// them again — the vertical alignment of Brandes and Köpf, without its
	// four passes.
	if blocks := colBlocks(nodes, wires, index, rowY); len(blocks) > 0 {
		for round := 0; round < 4; round++ {
			pinned := map[*colNode]float64{}
			for _, b := range blocks {
				var sum float64
				for i, n := range b.nodes {
					sum += n.y - b.rel[i]
				}
				top := sum / float64(len(b.nodes))
				for i, n := range b.nodes {
					pinned[n] = top + b.rel[i]
				}
			}
			sweeps(2, pinned)
		}
	}

	// Positions: columns left to right, each as wide as its widest table, and
	// everything moved so that the picture starts at the origin — under the
	// headers' band when there are lanes.
	x := 0.0
	minY := math.Inf(1)
	lane := -1
	for _, layer := range layers {
		if len(layer) == 0 {
			continue
		}
		if lane >= 0 && layer[0].box.Lane != lane {
			x += colLaneGap - colLayerGap
		}
		lane = layer[0].box.Lane
		widest := 0.0
		for _, n := range layer {
			widest = math.Max(widest, n.w)
			minY = math.Min(minY, n.y)
		}
		for _, n := range layer {
			n.x = x
		}
		x += widest + colLayerGap
	}
	if math.IsInf(minY, 1) {
		minY = 0
	}
	if laned {
		minY -= colLaneHead
	}

	out := &ColLayout{}
	for _, n := range nodes {
		p := ColPlacedBox{ID: n.box.ID, X: n.x, Y: n.y - minY, W: n.w, H: n.h, Layer: n.layer}
		for i, r := range n.rows {
			p.Rows = append(p.Rows, ColRowY{Name: r.Name, Type: r.Type, Y: p.Y + colHeader + float64(i)*colRow + colRow/2})
		}
		out.Boxes = append(out.Boxes, p)
		out.Width = math.Max(out.Width, p.X+p.W)
		out.Height = math.Max(out.Height, p.Y+p.H)
	}
	if laned {
		out.Lanes = colLanes(nodes, out.Boxes)
	}
	for _, w := range wires {
		a, okA := index[w.From]
		b, okB := index[w.To]
		if !okA || !okB {
			out.Wires = append(out.Wires, ColPlacedWire{})
			continue
		}
		from, to := out.Boxes[a], out.Boxes[b]
		y1, _ := rowY(nodes[a], w.FromCol)
		y2, _ := rowY(nodes[b], w.ToCol)
		out.Wires = append(out.Wires, ColPlacedWire{
			X1: from.X + from.W, Y1: y1 - minY,
			X2: to.X, Y2: y2 - minY,
		})
	}
	return out
}

func (n *colNode) index() {
	n.rowAt = make(map[string]int, len(n.rows))
	for i, r := range n.rows {
		n.rowAt[lower(r.Name)] = i
	}
}

// colSize is a table's room: its name in the header, as a flow card writes it,
// and the widest row — a name, then its type.
func colSize(b ColBox, charScale float64) (w, h float64) {
	w = colWidthMin
	if b.Stop {
		w = math.Max(w, 46+math.Max(MonoWidth(b.Title, colNameFont), LabelWidth(b.Sub, charScale))+16)
		return math.Min(w, colWidthMax), colStopH
	}
	w = math.Max(w, 46+MonoWidth(b.Title, colNameFont)+16)
	for _, c := range b.Columns {
		w = math.Max(w, 16+MonoWidth(c.Name, colNameFont)+16+MonoWidth(c.Type, colTypeFont)+14)
	}
	h = colHeader + float64(len(b.Columns))*colRow + colPadEnd
	if b.Others > 0 {
		h += colFoot
	}
	return math.Min(w, colWidthMax), h
}

// colLayers is longest-path layering over the wires, with a walk bounded by the
// node count so that a cycle — which a flow should not have, and a column
// lineage across a broken flow might — ends it rather than loops it.
func colLayers(nodes []*colNode, wires []ColWire, index map[string]int) {
	succ := make([][]int, len(nodes))
	indeg := make([]int, len(nodes))
	seen := map[[2]int]bool{}
	for _, w := range wires {
		a, okA := index[w.From]
		b, okB := index[w.To]
		if !okA || !okB || a == b || seen[[2]int{a, b}] {
			continue
		}
		seen[[2]int{a, b}] = true
		succ[a] = append(succ[a], b)
		indeg[b]++
	}
	var queue []int
	for i := range nodes {
		if indeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	// What a cycle leaves unvisited stays in the first layer.
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range succ[i] {
			if nodes[i].layer+1 > nodes[j].layer {
				nodes[j].layer = nodes[i].layer + 1
			}
			if indeg[j]--; indeg[j] == 0 {
				queue = append(queue, j)
			}
		}
	}
	// A source pulled forward to sit just before what it feeds: longest-path
	// puts every source in the first layer, and a table read by the last step
	// only would otherwise send its wire across the whole picture.
	for i, n := range nodes {
		if len(n.ins) > 0 || len(succ[i]) == 0 {
			continue
		}
		nearest := math.MaxInt
		for _, j := range succ[i] {
			nearest = min(nearest, nodes[j].layer)
		}
		if nearest-1 > n.layer {
			n.layer = nearest - 1
		}
	}
}

// colColumns gives every node its column, and says whether the boxes stand in
// lanes. Without lanes a column is a layer. With them, each lane is a run of
// columns of its own, in the lanes' order, as the flow lays its zones out: the
// layers a lane's tables are in, kept in their order and closed up, so that a
// lane with tables in layers 1 and 4 takes two columns and not four. A box in
// no lane goes in a run before the first, with no header.
func colColumns(nodes []*colNode) bool {
	laned := false
	for _, n := range nodes {
		n.col = n.layer
		laned = laned || n.box.Lane > 0
	}
	if !laned {
		return false
	}
	used := map[int]map[int]bool{}
	for _, n := range nodes {
		if used[n.box.Lane] == nil {
			used[n.box.Lane] = map[int]bool{}
		}
		used[n.box.Lane][n.layer] = true
	}
	lanes := make([]int, 0, len(used))
	for l := range used {
		lanes = append(lanes, l)
	}
	sort.Ints(lanes)
	at := map[[2]int]int{}
	offset := 0
	for _, l := range lanes {
		layers := make([]int, 0, len(used[l]))
		for k := range used[l] {
			layers = append(layers, k)
		}
		sort.Ints(layers)
		for i, k := range layers {
			at[[2]int{l, k}] = offset + i
		}
		offset += len(layers)
	}
	for _, n := range nodes {
		n.col = at[[2]int{n.box.Lane, n.layer}]
	}
	return true
}

// colLanes measures each lane over its placed tables.
func colLanes(nodes []*colNode, placed []ColPlacedBox) []ColPlacedLane {
	byLane := map[int]*ColPlacedLane{}
	var out []*ColPlacedLane
	for i, n := range nodes {
		l := n.box.Lane
		if l == 0 {
			continue
		}
		p := placed[i]
		r := byLane[l]
		if r == nil {
			r = &ColPlacedLane{Lane: l, X: p.X, W: p.W, Top: p.Y, Bottom: p.Y + p.H}
			byLane[l] = r
			out = append(out, r)
		}
		right := math.Max(r.X+r.W, p.X+p.W)
		r.X = math.Min(r.X, p.X)
		r.W = right - r.X
		r.Top = math.Min(r.Top, p.Y)
		r.Bottom = math.Max(r.Bottom, p.Y+p.H)
		r.Tables++
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Lane < out[b].Lane })
	lanes := make([]ColPlacedLane, len(out))
	for i, r := range out {
		lanes[i] = *r
	}
	return lanes
}

// colBlock is a chain of tables lined up, left to right, with the offset of
// each from the first that levels the wires between neighbours.
type colBlock struct {
	nodes []*colNode
	rel   []float64
}

// colBlocks finds the chains. Two tables in neighbouring columns are linked
// when each is the other's main side — the one it shares the most wires with
// — so that a table chains to one table on each side at most, and a fork
// keeps its main branch straight and lets the others bend.
func colBlocks(nodes []*colNode, wires []ColWire, index map[string]int, rowY func(*colNode, string) (float64, bool)) []colBlock {
	type pair struct{ a, b int }
	count := map[pair]int{}
	var pairs []pair
	for _, w := range wires {
		a, okA := index[w.From]
		b, okB := index[w.To]
		if !okA || !okB || nodes[b].col != nodes[a].col+1 {
			continue
		}
		p := pair{a, b}
		if count[p] == 0 {
			pairs = append(pairs, p)
		}
		count[p]++
	}
	up := make([]int, len(nodes))
	down := make([]int, len(nodes))
	for i := range nodes {
		up[i], down[i] = -1, -1
	}
	// The first pair met wins a tie, so that the same lineage lays out the
	// same way every time.
	for _, p := range pairs {
		if down[p.a] < 0 || count[p] > count[pair{p.a, down[p.a]}] {
			down[p.a] = p.b
		}
		if up[p.b] < 0 || count[p] > count[pair{up[p.b], p.b}] {
			up[p.b] = p.a
		}
	}
	// Each link's offset is the median of its wires': one wire that crosses
	// to the far end of the next table must not tilt all the others.
	offset := func(a, b int) float64 {
		var ds []float64
		for _, w := range wires {
			if index[w.From] != a || index[w.To] != b {
				continue
			}
			ya, okA := rowY(nodes[a], w.FromCol)
			yb, okB := rowY(nodes[b], w.ToCol)
			if okA && okB {
				ds = append(ds, (ya-nodes[a].y)-(yb-nodes[b].y))
			}
		}
		if len(ds) == 0 {
			return 0
		}
		sort.Float64s(ds)
		if len(ds)%2 == 1 {
			return ds[len(ds)/2]
		}
		return (ds[len(ds)/2-1] + ds[len(ds)/2]) / 2
	}
	var blocks []colBlock
	for i := range nodes {
		// A chain is walked from its first table: one whose upstream side
		// does not choose it back.
		if j := up[i]; j >= 0 && down[j] == i {
			continue
		}
		b := colBlock{nodes: []*colNode{nodes[i]}, rel: []float64{0}}
		for at := i; down[at] >= 0 && up[down[at]] == at; at = down[at] {
			next := down[at]
			b.nodes = append(b.nodes, nodes[next])
			b.rel = append(b.rel, b.rel[len(b.rel)-1]+offset(at, next))
		}
		if len(b.nodes) > 1 {
			blocks = append(blocks, b)
		}
	}
	return blocks
}

// stack puts a layer's boxes one under the other in their order, each as near
// as it can to where it wants to be, then moves them together so that on
// average they are where they want to be.
func stack(layer []*colNode, desired map[*colNode]float64) {
	if desired == nil {
		y := 0.0
		for _, n := range layer {
			n.y = y
			y += n.h + colGap
		}
		return
	}
	prev := math.Inf(-1)
	shift := 0.0
	for _, n := range layer {
		y := desired[n]
		if y < prev {
			y = prev
		}
		n.y = y
		prev = y + n.h + colGap
		shift += desired[n] - y
	}
	shift /= float64(len(layer))
	for _, n := range layer {
		n.y += shift
	}
}
