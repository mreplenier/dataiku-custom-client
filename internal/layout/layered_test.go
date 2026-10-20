package layout

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"dku/internal/model"
)

// chain builds dataset→recipe→dataset→… of the requested node count, which is
// the shape a linear DSS flow has.
func chain(n int) *model.Graph {
	nodes := make([]model.Node, n)
	edges := make([]model.Edge, 0, n)
	for i := 0; i < n; i++ {
		kind := model.KindDataset
		if i%2 == 1 {
			kind = model.KindRecipe
		}
		nodes[i] = model.Node{ID: fmt.Sprintf("n%d", i), Name: fmt.Sprintf("n%d", i), Kind: kind}
		if i > 0 {
			edges = append(edges, model.Edge{From: fmt.Sprintf("n%d", i-1), To: fmt.Sprintf("n%d", i)})
		}
	}
	return model.NewGraph("TEST", nodes, edges)
}

func nodeByID(t *testing.T, r Result, id string) Node {
	t.Helper()
	for _, n := range r.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("node %q missing from layout", id)
	return Node{}
}

func TestEmptyGraph(t *testing.T) {
	if got := Compute(nil, Options{}); len(got.Nodes) != 0 || len(got.Edges) != 0 {
		t.Fatalf("nil graph should yield an empty result, got %+v", got)
	}
	empty := model.NewGraph("TEST", nil, nil)
	if got := Compute(empty, Options{}); len(got.Nodes) != 0 {
		t.Fatalf("empty graph should yield no nodes, got %d", len(got.Nodes))
	}
}

func TestChainLayersAdvanceLeftToRight(t *testing.T) {
	r := Compute(chain(5), Options{})
	if len(r.Nodes) != 5 {
		t.Fatalf("want 5 nodes, got %d", len(r.Nodes))
	}
	// Columns are as wide as what stands in them, and a recipe is narrower than
	// a dataset, so the step is not a constant — what has to hold is that each
	// layer clears the one before it by the gap.
	opts := DefaultOptions()
	prev := nodeByID(t, r, "n0")
	for i := 0; i < 5; i++ {
		n := nodeByID(t, r, fmt.Sprintf("n%d", i))
		if n.Layer != i {
			t.Errorf("n%d: want layer %d, got %d", i, i, n.Layer)
		}
		if i == 0 {
			if n.X != 0 {
				t.Errorf("n0: the first layer should start at the origin, got X %.1f", n.X)
			}
			continue
		}
		if gap := n.X - (prev.X + prev.W); gap < opts.LayerGap*opts.StraightShare-0.01 {
			t.Errorf("n%d starts %.1f after n%d ends, want at least %.1f", i, gap, i-1, opts.LayerGap*opts.StraightShare)
		}
		prev = n
	}
}

// A chain is one node per layer, so every node should sit on the same
// horizontal axis. Getting it wrong produces the staircase look that makes a
// flow hard to read.
func TestChainIsHorizontallyAligned(t *testing.T) {
	r := Compute(chain(8), Options{})
	// On their centres, not their tops: a recipe chip is shorter than a dataset
	// card, and what has to line up is the axis they share.
	first := centreY(nodeByID(t, r, "n0"))
	for i := 1; i < 8; i++ {
		n := nodeByID(t, r, fmt.Sprintf("n%d", i))
		if math.Abs(centreY(n)-first) > 0.01 {
			t.Errorf("n%d: centre %.2f should match n0's %.2f — chain is not aligned", i, centreY(n), first)
		}
	}
}

func centreY(n Node) float64 { return n.Y + n.H/2 }

// A recipe reading its own table and one it shares with another recipe stands
// level with its own table, and so does the other recipe with the shared one:
// the only link that leaves at an angle is the one that has to.
func TestARecipeStandsLevelWithItsOwnTable(t *testing.T) {
	g := model.NewGraph("TEST", []model.Node{
		{ID: "own", Kind: model.KindDataset}, {ID: "shared", Kind: model.KindDataset},
		{ID: "r1", Kind: model.KindRecipe}, {ID: "r2", Kind: model.KindRecipe},
		{ID: "o1", Kind: model.KindDataset}, {ID: "o2", Kind: model.KindDataset},
	}, []model.Edge{
		{From: "own", To: "r1"}, {From: "shared", To: "r1"}, {From: "shared", To: "r2"},
		{From: "r1", To: "o1"}, {From: "r2", To: "o2"},
	})
	res := Compute(g, Options{})
	for _, row := range [][]string{{"own", "r1", "o1"}, {"shared", "r2", "o2"}} {
		want := centreY(nodeByID(t, res, row[0]))
		for _, id := range row[1:] {
			if got := centreY(nodeByID(t, res, id)); math.Abs(got-want) > 0.01 {
				t.Errorf("%s: centre %.1f, want %.1f level with %s", id, got, want, row[0])
			}
		}
	}
}

// One table read by two recipes with a recipe between them reading another:
// d feeds r1 and r3, e feeds r2, s feeds r3. Putting r2 first untangles it, but
// no single sweep from d, e, s gets there, so it takes a different start.
func TestAFlowThatSweepingAloneLeavesTangledIsUntangled(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	for _, id := range []string{"d", "e", "s"} {
		nodes = append(nodes, model.Node{ID: id, Kind: model.KindDataset})
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		nodes = append(nodes, model.Node{ID: id, Kind: model.KindRecipe},
			model.Node{ID: "o" + id, Kind: model.KindDataset})
		edges = append(edges, model.Edge{From: id, To: "o" + id})
	}
	edges = append(edges,
		model.Edge{From: "d", To: "r1"}, model.Edge{From: "d", To: "r3"},
		model.Edge{From: "e", To: "r2"}, model.Edge{From: "s", To: "r3"})
	res := Compute(model.NewGraph("TEST", nodes, edges), Options{})
	if res.Crossings != 0 {
		t.Errorf("want no crossings, got %d", res.Crossings)
	}
}

// Separate pieces of a flow are the same distance apart however tall each one
// is in the layer that happens to decide it, and none bends another. Here the middle piece is three
// cards tall in its first layer and has a second recipe, with a late input of
// its own, in the others.
func TestPiecesOfAFlowAreEvenlySpaced(t *testing.T) {
	ds := func(ids ...string) (n []model.Node) {
		for _, id := range ids {
			n = append(n, model.Node{ID: id, Kind: model.KindDataset})
		}
		return n
	}
	rc := func(ids ...string) (n []model.Node) {
		for _, id := range ids {
			n = append(n, model.Node{ID: id, Kind: model.KindRecipe})
		}
		return n
	}
	nodes := append(ds("a", "oa", "b1", "b2", "b3", "ob", "x", "oc", "c", "od"), rc("ra", "rb", "rc", "rd")...)
	edges := []model.Edge{
		{From: "a", To: "ra"}, {From: "ra", To: "oa"},
		{From: "b1", To: "rb"}, {From: "b2", To: "rb"}, {From: "b3", To: "rb"}, {From: "rb", To: "ob"},
		{From: "ob", To: "rc"}, {From: "x", To: "rc"}, {From: "rc", To: "oc"},
		{From: "c", To: "rd"}, {From: "rd", To: "od"},
	}
	res := Compute(model.NewGraph("TEST", nodes, edges), Options{})

	pieces := [][]string{{"a", "oa"}, {"b1", "b2", "b3", "ob", "x", "oc"}, {"c", "od"}}
	var prevBottom float64
	for i, ids := range pieces {
		top, bottom := math.Inf(1), math.Inf(-1)
		for _, id := range ids {
			n := nodeByID(t, res, id)
			top, bottom = math.Min(top, n.Y), math.Max(bottom, n.Y+n.H)
		}
		if want := DefaultOptions().RowGap + DefaultOptions().BranchGap; i > 0 && math.Abs(top-prevBottom-want) > 0.01 {
			t.Errorf("piece %d starts %.1f below the one before, want %.1f", i, top-prevBottom, want)
		}
		prevBottom = bottom
	}

	// And the piece under the tall one is a straight line: what the middle
	// piece needs in its later layers does not push half of it down.
	for _, ids := range [][]string{{"a", "ra", "oa"}, {"c", "rd", "od"}} {
		want := centreY(nodeByID(t, res, ids[0]))
		for _, id := range ids[1:] {
			if got := centreY(nodeByID(t, res, id)); math.Abs(got-want) > 0.01 {
				t.Errorf("%s: centre %.1f, want %.1f level with %s", id, got, want, ids[0])
			}
		}
	}
}

// Two recipes in the same layers, one reading three tables and one reading
// nine. Each recipe has to stand level with the middle of its own inputs: the
// layer of inputs is twelve cards tall, and a recipe that is centred on the
// layer rather than on what it reads ends up two cards off, with a hole under
// it.
func TestARecipeStandsLevelWithItsOwnInputs(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	for r, reads := range []int{3, 9} {
		recipe, out := fmt.Sprintf("r%d", r), fmt.Sprintf("o%d", r)
		nodes = append(nodes,
			model.Node{ID: recipe, Kind: model.KindRecipe},
			model.Node{ID: out, Kind: model.KindDataset})
		edges = append(edges, model.Edge{From: recipe, To: out})
		for i := 0; i < reads; i++ {
			in := fmt.Sprintf("i%d_%d", r, i)
			nodes = append(nodes, model.Node{ID: in, Kind: model.KindDataset})
			edges = append(edges, model.Edge{From: in, To: recipe})
		}
	}
	res := Compute(model.NewGraph("TEST", nodes, edges), Options{})

	for r, reads := range []int{3, 9} {
		first := centreY(nodeByID(t, res, fmt.Sprintf("i%d_0", r)))
		last := centreY(nodeByID(t, res, fmt.Sprintf("i%d_%d", r, reads-1)))
		for _, id := range []string{fmt.Sprintf("r%d", r), fmt.Sprintf("o%d", r)} {
			if got := centreY(nodeByID(t, res, id)); math.Abs(got-(first+last)/2) > 0.01 {
				t.Errorf("%s: centre %.1f should be level with its inputs' %.1f", id, got, (first+last)/2)
			}
		}
	}

	// The inputs of one recipe are a row apart, and the next recipe's inputs
	// are further off than that: a group reads as a group. Nothing else is left
	// as a hole, so the wider gap is exactly the branch gap.
	o := DefaultOptions()
	within := centreY(nodeByID(t, res, "i1_1")) - centreY(nodeByID(t, res, "i1_0"))
	between := centreY(nodeByID(t, res, "i1_0")) - centreY(nodeByID(t, res, "i0_2"))
	if want := o.NodeHeight + o.RowGap; math.Abs(within-want) > 0.01 {
		t.Errorf("inputs of one recipe are %.1f apart, want %.1f", within, want)
	}
	if want := o.NodeHeight + o.RowGap + o.BranchGap; math.Abs(between-want) > 0.01 {
		t.Errorf("the two groups of inputs are %.1f apart, want %.1f", between, want)
	}
}

func TestDiamondFansOutAndBackIn(t *testing.T) {
	// src → (a, b) → sink
	g := model.NewGraph("TEST", []model.Node{
		{ID: "src", Kind: model.KindDataset},
		{ID: "a", Kind: model.KindRecipe},
		{ID: "b", Kind: model.KindRecipe},
		{ID: "sink", Kind: model.KindDataset},
	}, []model.Edge{
		{From: "src", To: "a"}, {From: "src", To: "b"},
		{From: "a", To: "sink"}, {From: "b", To: "sink"},
	})
	r := Compute(g, Options{})

	if l := nodeByID(t, r, "src").Layer; l != 0 {
		t.Errorf("src: want layer 0, got %d", l)
	}
	if l := nodeByID(t, r, "sink").Layer; l != 2 {
		t.Errorf("sink: want layer 2, got %d", l)
	}
	a, b := nodeByID(t, r, "a"), nodeByID(t, r, "b")
	if a.Layer != 1 || b.Layer != 1 {
		t.Errorf("a and b should share layer 1, got %d and %d", a.Layer, b.Layer)
	}
	if math.Abs(a.Y-b.Y) < a.H {
		t.Errorf("a and b overlap: Y %.1f and %.1f", a.Y, b.Y)
	}
	// The two branches are symmetric, so src and sink should end up centred
	// between them.
	mid := (centreY(a) + centreY(b)) / 2
	for _, id := range []string{"src", "sink"} {
		if n := nodeByID(t, r, id); math.Abs(centreY(n)-mid) > 1.0 {
			t.Errorf("%s: centre %.2f should be centred on %.2f between the branches", id, centreY(n), mid)
		}
	}
}

// An edge that skips layers must be routed through virtual nodes, which is
// what keeps it from being drawn straight through the cards in between.
func TestLongEdgeIsRoutedThroughIntermediatePoints(t *testing.T) {
	g := model.NewGraph("TEST", []model.Node{
		{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"},
	}, []model.Edge{
		{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "c", To: "d"},
		{From: "a", To: "d"}, // spans three layers
	})
	r := Compute(g, Options{})

	var long Edge
	for _, e := range r.Edges {
		if e.From == "a" && e.To == "d" {
			long = e
		}
	}
	if long.From == "" {
		t.Fatal("edge a→d missing from layout")
	}
	// Two endpoints plus an entry and an exit per skipped layer (1 and 2).
	if len(long.Points) != 6 {
		t.Fatalf("want 6 points for a 3-layer span, got %d: %+v", len(long.Points), long.Points)
	}
	for i := 1; i < len(long.Points); i++ {
		if long.Points[i].X <= long.Points[i-1].X {
			t.Errorf("waypoints must advance in X, got %+v", long.Points)
			break
		}
	}
	// Across a skipped column the edge runs flat over the column's full width:
	// a bend that starts inside the column is drawn over the cards below it.
	cols := map[int][2]float64{}
	for _, n := range r.Nodes {
		c, ok := cols[n.Layer]
		if !ok {
			c = [2]float64{n.X, n.X + n.W}
		}
		c[0], c[1] = math.Min(c[0], n.X), math.Max(c[1], n.X+n.W)
		cols[n.Layer] = c
	}
	for k, layer := range []int{1, 2} {
		in, out := long.Points[1+2*k], long.Points[2+2*k]
		if in.Y != out.Y {
			t.Errorf("layer %d: run is not flat, %+v → %+v", layer, in, out)
		}
		if c := cols[layer]; in.X > c[0] || out.X < c[1] {
			t.Errorf("layer %d: run %.0f–%.0f does not cover the column %.0f–%.0f", layer, in.X, out.X, c[0], c[1])
		}
	}
}

// Cycles should not exist in a DSS flow, but a cross-project or half-built one
// has produced them. The layout must terminate and stay total.
func TestCycleTerminatesAndKeepsEveryNode(t *testing.T) {
	g := model.NewGraph("TEST", []model.Node{
		{ID: "a"}, {ID: "b"}, {ID: "c"},
	}, []model.Edge{
		{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "c", To: "a"},
	})

	done := make(chan Result, 1)
	go func() { done <- Compute(g, Options{}) }()
	select {
	case r := <-done:
		if len(r.Nodes) != 3 {
			t.Fatalf("want all 3 nodes laid out, got %d", len(r.Nodes))
		}
		var reversedCount int
		for _, e := range r.Edges {
			if e.Reversed {
				reversedCount++
			}
		}
		if reversedCount != 1 {
			t.Errorf("want exactly 1 reversed edge to break the cycle, got %d", reversedCount)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Compute did not terminate on a cyclic graph")
	}
}

func TestSelfLoopDoesNotBreakLayering(t *testing.T) {
	g := model.NewGraph("TEST", []model.Node{{ID: "a"}, {ID: "b"}},
		[]model.Edge{{From: "a", To: "a"}, {From: "a", To: "b"}})
	r := Compute(g, Options{})
	if len(r.Nodes) != 2 {
		t.Fatalf("want 2 nodes, got %d", len(r.Nodes))
	}
	if nodeByID(t, r, "b").Layer != 1 {
		t.Error("self-loop should not affect b's layer")
	}
}

// Overlapping cards are the most visible possible layout bug, so assert the
// minimum separation directly on a wide fan-out.
func TestNoOverlapWithinLayer(t *testing.T) {
	nodes := []model.Node{{ID: "root"}}
	edges := []model.Edge{}
	const fan = 40
	for i := 0; i < fan; i++ {
		id := fmt.Sprintf("leaf%d", i)
		nodes = append(nodes, model.Node{ID: id})
		edges = append(edges, model.Edge{From: "root", To: id})
	}
	r := Compute(model.NewGraph("TEST", nodes, edges), Options{})

	opts := DefaultOptions()
	byLayer := map[int][]Node{}
	for _, n := range r.Nodes {
		byLayer[n.Layer] = append(byLayer[n.Layer], n)
	}
	for layer, ns := range byLayer {
		for i := 1; i < len(ns); i++ {
			gap := ns[i].Y - ns[i-1].Y
			if gap < opts.NodeHeight-0.01 {
				t.Errorf("layer %d: %s and %s overlap (gap %.2f < height %.2f)",
					layer, ns[i-1].ID, ns[i].ID, gap, opts.NodeHeight)
			}
		}
	}
}

// The same flow must lay out identically every time, otherwise nodes jump
// between refreshes and the view becomes disorienting.
func TestLayoutIsDeterministic(t *testing.T) {
	g := gridFlow(12, 6)
	first := Compute(g, Options{})
	for i := 0; i < 3; i++ {
		again := Compute(g, Options{})
		if len(again.Nodes) != len(first.Nodes) {
			t.Fatalf("run %d: node count changed", i)
		}
		for j := range first.Nodes {
			if first.Nodes[j] != again.Nodes[j] {
				t.Fatalf("run %d: node %d differs: %+v vs %+v", i, j, first.Nodes[j], again.Nodes[j])
			}
		}
		if again.Crossings != first.Crossings {
			t.Errorf("run %d: crossings changed from %d to %d", i, first.Crossings, again.Crossings)
		}
	}
}

func TestCrossingReductionBeatsNaiveOrdering(t *testing.T) {
	// A deliberately tangled bipartite graph: leaf i feeds sink (n-1-i), so
	// the identity ordering crosses maximally.
	const n = 12
	nodes := make([]model.Node, 0, n*2)
	edges := make([]model.Edge, 0, n)
	for i := 0; i < n; i++ {
		nodes = append(nodes, model.Node{ID: fmt.Sprintf("src%d", i)})
	}
	for i := 0; i < n; i++ {
		nodes = append(nodes, model.Node{ID: fmt.Sprintf("dst%d", i)})
	}
	for i := 0; i < n; i++ {
		edges = append(edges, model.Edge{
			From: fmt.Sprintf("src%d", i),
			To:   fmt.Sprintf("dst%d", n-1-i),
		})
	}
	r := Compute(model.NewGraph("TEST", nodes, edges), Options{})
	// A perfect matching can always be drawn without a single crossing.
	if r.Crossings != 0 {
		t.Errorf("a permutation matching should reach 0 crossings, got %d", r.Crossings)
	}
}

func TestCountInversions(t *testing.T) {
	cases := []struct {
		in   []int
		want int
	}{
		{nil, 0},
		{[]int{1}, 0},
		{[]int{1, 2, 3}, 0},
		{[]int{3, 2, 1}, 3},
		{[]int{2, 1, 4, 3}, 2},
		{[]int{1, 1, 1}, 0},
		{[]int{4, 3, 2, 1}, 6},
	}
	for _, c := range cases {
		if got := countInversions(c.in); got != c.want {
			t.Errorf("countInversions(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestCountInversionsDoesNotMutateInput(t *testing.T) {
	in := []int{3, 1, 2}
	countInversions(in)
	if in[0] != 3 || in[1] != 1 || in[2] != 2 {
		t.Errorf("input was mutated: %v", in)
	}
}

// gridFlow builds a layered flow of the given width and depth, with each node
// feeding two nodes in the next layer. It approximates a wide real flow.
func gridFlow(width, depth int) *model.Graph {
	nodes := make([]model.Node, 0, width*depth)
	edges := make([]model.Edge, 0, width*depth*2)
	id := func(l, i int) string { return fmt.Sprintf("l%d_n%d", l, i) }
	for l := 0; l < depth; l++ {
		for i := 0; i < width; i++ {
			nodes = append(nodes, model.Node{ID: id(l, i), Name: id(l, i)})
		}
	}
	for l := 0; l+1 < depth; l++ {
		for i := 0; i < width; i++ {
			edges = append(edges,
				model.Edge{From: id(l, i), To: id(l+1, i)},
				model.Edge{From: id(l, i), To: id(l+1, (i+1)%width)},
			)
		}
	}
	return model.NewGraph("TEST", nodes, edges)
}

// The perf claim behind this whole project is that layout is cheap enough to
// run on demand. These benchmarks are the evidence.
func BenchmarkCompute500(b *testing.B)  { benchLayout(b, gridFlow(20, 25)) }
func BenchmarkCompute2000(b *testing.B) { benchLayout(b, gridFlow(40, 50)) }
func BenchmarkCompute8000(b *testing.B) { benchLayout(b, gridFlow(80, 100)) }

func benchLayout(b *testing.B, g *model.Graph) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Compute(g, Options{})
	}
}

// zonedFan builds two independent chains that both feed one sink, with each
// chain in its own zone. Without the zone constraint the crossing reduction is
// free to interleave the two, which is exactly what the constraint has to stop.
func zonedFan() *model.Graph {
	nodes := []model.Node{
		{ID: "a0", Name: "a0", Kind: model.KindDataset, Zone: "za"},
		{ID: "a1", Name: "a1", Kind: model.KindRecipe, Zone: "za"},
		{ID: "a2", Name: "a2", Kind: model.KindDataset, Zone: "za"},
		{ID: "b0", Name: "b0", Kind: model.KindDataset, Zone: "zb"},
		{ID: "b1", Name: "b1", Kind: model.KindRecipe, Zone: "zb"},
		{ID: "b2", Name: "b2", Kind: model.KindDataset, Zone: "zb"},
	}
	edges := []model.Edge{
		{From: "a0", To: "a1"}, {From: "a1", To: "a2"},
		{From: "b0", To: "b1"}, {From: "b1", To: "b2"},
		// Cross links, so the two chains are not trivially separable.
		{From: "a0", To: "b1"}, {From: "b0", To: "a1"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(
		[]model.Zone{{ID: "za", Name: "Ingestion", Color: "#4c8dff"}, {ID: "zb", Name: "Scoring", Color: "#46c0a0"}},
		map[string]string{"a0": "za", "a1": "za", "a2": "za", "b0": "zb", "b1": "zb", "b2": "zb"},
	)
	return g
}

// A zone that feeds another is laid out before it: the zones are arranged by
// the dependencies that cross between them, which is the whole point of laying
// them out as blocks rather than describing where their nodes happened to land.
func TestZoneOrderFollowsCrossZoneDependencies(t *testing.T) {
	nodes := []model.Node{
		{ID: "src", Name: "src", Kind: model.KindDataset, Zone: "up"},
		{ID: "make", Name: "make", Kind: model.KindRecipe, Zone: "up"},
		{ID: "mid", Name: "mid", Kind: model.KindDataset, Zone: "up"},
		{ID: "use", Name: "use", Kind: model.KindRecipe, Zone: "down"},
		{ID: "out", Name: "out", Kind: model.KindDataset, Zone: "down"},
	}
	edges := []model.Edge{
		{From: "src", To: "make"}, {From: "make", To: "mid"},
		{From: "mid", To: "use"}, {From: "use", To: "out"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "up", Name: "Amont"}, {ID: "down", Name: "Aval"}},
		map[string]string{"src": "up", "make": "up", "mid": "up", "use": "down", "out": "down"})

	r := Compute(g, Options{})
	boxes := map[string]ZoneBox{}
	for _, b := range r.Zones {
		boxes[b.ID] = b
	}
	up, down := boxes["up"], boxes["down"]
	if up.X+up.W > down.X {
		t.Errorf("the feeding zone ends at x=%.0f but the zone it feeds starts at x=%.0f",
			up.X+up.W, down.X)
	}
}

// An edge leaving its zone is marked, because the renderer holds it back until
// the object at one of its ends is asked about.
func TestCrossZoneEdgesAreMarked(t *testing.T) {
	g := zonesAcrossLayers()
	r := Compute(g, Options{})
	crossing := 0
	for _, e := range r.Edges {
		if e.Cross {
			crossing++
		}
	}
	if crossing != 3 {
		t.Errorf("want the 3 cross-zone edges marked, got %d", crossing)
	}
}

func TestZoneBoxCoversEveryNodeOfItsZone(t *testing.T) {
	g := zonedFan()
	r := Compute(g, Options{})

	if len(r.Zones) != 2 {
		t.Fatalf("want 2 zone boxes, got %d", len(r.Zones))
	}
	for _, box := range r.Zones {
		if box.Name == "" {
			t.Errorf("zone %q has no name to label the band with", box.ID)
		}
		for _, n := range r.Nodes {
			meta, _ := g.Node(n.ID)
			if meta.Zone != box.ID {
				continue
			}
			if n.X < box.X || n.Y < box.Y || n.X+n.W > box.X+box.W || n.Y+n.H > box.Y+box.H {
				t.Errorf("node %s at (%.0f,%.0f) falls outside band %s (%.0f,%.0f %.0fx%.0f)",
					n.ID, n.X, n.Y, box.ID, box.X, box.Y, box.W, box.H)
			}
		}
	}
}

// The zone constraint must cost nothing when there are no zones: that is what
// lets it stay switched on for every flow.
func TestGraphWithoutZonesLaysOutIdentically(t *testing.T) {
	r := Compute(chain(12), Options{})
	if len(r.Zones) != 0 {
		t.Fatalf("a flow with no zones should produce no bands, got %d", len(r.Zones))
	}
	for _, n := range r.Nodes {
		other := nodeByID(t, Compute(chain(12), Options{}), n.ID)
		if n.X != other.X || n.Y != other.Y {
			t.Fatalf("node %s moved between runs: (%.2f,%.2f) vs (%.2f,%.2f)", n.ID, n.X, n.Y, other.X, other.Y)
		}
	}
}

// A zone DSS reports but whose objects are not in this flow must not leave an
// empty band floating over the graph. The objects in no zone at all do get a
// box — that is DSS's default zone, and without one they would have nothing
// around them when the project is drawn as a map of its zones.
func TestZoneWithNoNodeHereIsDropped(t *testing.T) {
	g := chain(4)
	g.AttachZones(
		[]model.Zone{{ID: "here", Name: "Ici"}, {ID: "elsewhere", Name: "Ailleurs"}},
		map[string]string{"n0": "here", "n1": "here", "ghost": "elsewhere"},
	)
	r := Compute(g, Options{})
	ids := map[string]bool{}
	for _, z := range r.Zones {
		ids[z.ID] = true
	}
	if ids["elsewhere"] {
		t.Errorf("a zone with no node in this flow still got a box: %+v", r.Zones)
	}
	if !ids["here"] || !ids[""] {
		t.Fatalf("want a box for the zone and one for the default zone, got %+v", r.Zones)
	}
}

// The whole point of the zone pass: the dependencies crossing between zones
// are drawn once per pair, while the individual edges stay in the payload for
// lineage to walk.
func TestCrossZoneEdgesAreDrawnOncePerPair(t *testing.T) {
	g := zonesAcrossLayers()
	r := Compute(g, Options{})

	crossing := 0
	for _, e := range r.Edges {
		if e.Cross {
			crossing++
		}
	}
	total := 0
	pairs := map[[2]string]bool{}
	for _, b := range r.ZoneLinks {
		if pairs[[2]string{b.From, b.To}] {
			t.Errorf("two links for the same pair %s→%s", b.From, b.To)
		}
		pairs[[2]string{b.From, b.To}] = true
		if b.Count < 1 {
			t.Errorf("link %s→%s stands for %d edges", b.From, b.To, b.Count)
		}
		if len(b.Points) < 2 {
			t.Errorf("link %s→%s has %d points, want a run between two boxes", b.From, b.To, len(b.Points))
		}
		total += b.Count
	}
	if total != crossing {
		t.Errorf("links account for %d crossing edges but the flow has %d", total, crossing)
	}
	if len(r.ZoneLinks) >= crossing {
		t.Errorf("aggregating %d crossing edges produced %d links, which saves nothing", crossing, len(r.ZoneLinks))
	}
}

// An object with no neighbour inside its own zone is one end of a crossing
// dependency, and which end it is says where it belongs: what the zone imports
// is read before its flow, what it exports after it.
func TestZonePutsItsImportsLeftAndItsExportsRight(t *testing.T) {
	nodes := []model.Node{
		// The zone under test holds one of each and nothing else.
		{ID: "dump", Name: "dump", Kind: model.KindDataset, Zone: "side"},
		{ID: "lookup", Name: "lookup", Kind: model.KindDataset, Zone: "side"},
		// A flow elsewhere that writes the first and reads the second.
		{ID: "src", Name: "src", Kind: model.KindDataset, Zone: "main"},
		{ID: "write", Name: "write", Kind: model.KindRecipe, Zone: "main"},
		{ID: "read", Name: "read", Kind: model.KindRecipe, Zone: "main"},
		{ID: "out", Name: "out", Kind: model.KindDataset, Zone: "main"},
	}
	edges := []model.Edge{
		{From: "src", To: "write"}, {From: "write", To: "dump"},
		{From: "lookup", To: "read"}, {From: "read", To: "out"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "main", Name: "Principal"}, {ID: "side", Name: "Annexe"}},
		map[string]string{"dump": "side", "lookup": "side", "src": "main", "write": "main", "read": "main", "out": "main"})

	r := Compute(g, Options{})
	dump := nodeByID(t, r, "dump")
	lookup := nodeByID(t, r, "lookup")
	if dump.X >= lookup.X {
		t.Errorf("what the zone imports should come before what it exports: dump at x=%.0f, lookup at x=%.0f",
			dump.X, lookup.X)
	}
}

// A zone that holds nothing but objects read elsewhere has no flow of its own
// to lay out, and nothing to line a block of them up against. Left to that, the
// block comes out as one long row and the zone as a strip across the project.
func TestZoneWithNoFlowOfItsOwnIsPackedNotStrungOut(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}

	// Sixteen lookup tables, each read by a recipe in the other zone.
	const count = 16
	for i := 0; i < count; i++ {
		table := fmt.Sprintf("lookup_%d", i)
		reader := fmt.Sprintf("read_%d", i)
		nodes = append(nodes,
			model.Node{ID: table, Name: table, Kind: model.KindDataset},
			model.Node{ID: reader, Name: reader, Kind: model.KindRecipe})
		edges = append(edges, model.Edge{From: table, To: reader})
		byRef[table] = "refs"
		byRef[reader] = "work"
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "refs", Name: "Référentiels"}, {ID: "work", Name: "Traitements"}}, byRef)

	r := Compute(g, Options{})
	var box ZoneBox
	for _, z := range r.Zones {
		if z.ID == "refs" {
			box = z
		}
	}
	if box.ID == "" {
		t.Fatal("the lookup zone has no box")
	}
	// Not a strip: the sixteen cards should read as a block, which is to say
	// the box should not be many times wider than it is tall.
	if ratio := box.W / box.H; ratio > 3 {
		t.Errorf("the lookup zone came out %.0fx%.0f, a strip %.1f times wider than tall",
			box.W, box.H, ratio)
	}
	rows := map[float64]int{}
	for _, n := range r.Nodes {
		if strings.HasPrefix(n.ID, "lookup_") {
			rows[n.Y]++
		}
	}
	if len(rows) < 2 {
		t.Errorf("the %d lookup tables were laid out on %d row(s)", count, len(rows))
	}
}

// Zones at the same depth stand in one column, aligned. It is the property the
// horizontal axis carries: two boxes side by side means one feeds the other, so
// fourteen zones that all feed the same hub and depend on nothing must not be
// spread across several columns however tall that makes the picture.
func TestZonesOfTheSameRankShareAColumn(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	var zones []model.Zone

	// Fourteen source zones, each feeding the one that collects them.
	nodes = append(nodes,
		model.Node{ID: "collect", Name: "collect", Kind: model.KindRecipe},
		model.Node{ID: "all", Name: "all", Kind: model.KindDataset})
	byRef["collect"], byRef["all"] = "hub", "hub"
	zones = append(zones, model.Zone{ID: "hub", Name: "Hub"})
	edges = append(edges, model.Edge{From: "collect", To: "all"})

	const sources = 14
	for i := 0; i < sources; i++ {
		zone := fmt.Sprintf("src%d", i)
		raw := fmt.Sprintf("raw_%d", i)
		clean := fmt.Sprintf("clean_%d", i)
		prep := fmt.Sprintf("prep_%d", i)
		nodes = append(nodes,
			model.Node{ID: raw, Name: raw, Kind: model.KindDataset},
			model.Node{ID: prep, Name: prep, Kind: model.KindRecipe},
			model.Node{ID: clean, Name: clean, Kind: model.KindDataset})
		edges = append(edges,
			model.Edge{From: raw, To: prep},
			model.Edge{From: prep, To: clean},
			model.Edge{From: clean, To: "collect"})
		byRef[raw], byRef[prep], byRef[clean] = zone, zone, zone
		zones = append(zones, model.Zone{ID: zone, Name: zone})
	}

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)

	r := Compute(g, Options{})
	if len(r.Zones) != sources+1 {
		t.Fatalf("want %d boxes, got %d", sources+1, len(r.Zones))
	}
	assertNoOverlap(t, r.Zones)

	var hub ZoneBox
	byID := map[string]ZoneBox{}
	for _, z := range r.Zones {
		byID[z.ID] = z
		if z.ID == "hub" {
			hub = z
		}
	}
	// Every source zone shares one x band, and the hub is to the right of all of
	// them. Two x bands among the sources would be two columns, which is the
	// thing this is about.
	spans := map[float64]int{}
	for _, z := range r.Zones {
		if z.ID == "hub" {
			continue
		}
		if z.X >= hub.X {
			t.Errorf("%s starts at x=%.0f, not left of the zone it feeds at x=%.0f", z.ID, z.X, hub.X)
		}
		spans[z.X+z.W/2]++
	}
	if len(spans) != 1 {
		t.Errorf("les zones sources occupent %d axes verticaux, en attendait 1: %v", len(spans), spans)
	}
	// And stacked, in one run, with no two boxes sharing a row.
	tops := map[float64]int{}
	for id, z := range byID {
		if id != "hub" {
			tops[z.Y]++
		}
	}
	if len(tops) != sources {
		t.Errorf("%d hauteurs distinctes pour %d zones empilées", len(tops), sources)
	}
}

// The exception to one rank, one column: dozens of zones fed by one, which
// stacked would stand many times taller than the rest of the project. They wrap
// into a grid no taller than twice the tallest other rank, its columns packed at
// the gap between two boxes of a column — closer than any two ranks — and every
// link into them still arrives from the left without crossing a box.
func TestACrowdedRankWrapsIntoAPackedGrid(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	zones := []model.Zone{{ID: "hub", Name: "Hub"}}

	// The hub is tall: twelve chains of its own.
	for i := 0; i < 12; i++ {
		src, prep, out := fmt.Sprintf("src_%d", i), fmt.Sprintf("prep_%d", i), fmt.Sprintf("out_%d", i)
		nodes = append(nodes,
			model.Node{ID: src, Name: src, Kind: model.KindDataset},
			model.Node{ID: prep, Name: prep, Kind: model.KindRecipe},
			model.Node{ID: out, Name: out, Kind: model.KindDataset})
		edges = append(edges, model.Edge{From: src, To: prep}, model.Edge{From: prep, To: out})
		byRef[src], byRef[prep], byRef[out] = "hub", "hub", "hub"
	}
	const sinks = 60
	for i := 0; i < sinks; i++ {
		zone := fmt.Sprintf("sink%02d", i)
		load, done := fmt.Sprintf("load_%d", i), fmt.Sprintf("done_%d", i)
		nodes = append(nodes,
			model.Node{ID: load, Name: load, Kind: model.KindRecipe},
			model.Node{ID: done, Name: done, Kind: model.KindDataset})
		edges = append(edges,
			model.Edge{From: fmt.Sprintf("out_%d", i%12), To: load},
			model.Edge{From: load, To: done})
		byRef[load], byRef[done] = zone, zone
		zones = append(zones, model.Zone{ID: zone, Name: zone})
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)

	o := DefaultOptions()
	r := Compute(g, Options{})
	assertNoOverlap(t, r.Zones)
	b := zoneBoxes(r)
	hub := b["hub"]

	lefts := map[float64]bool{}
	top, bottom := math.Inf(1), math.Inf(-1)
	for id, z := range b {
		if id == "hub" {
			continue
		}
		if z.X < hub.X+hub.W+o.ZoneGapX {
			t.Errorf("%s at x=%.0f is not right of the hub", id, z.X)
		}
		lefts[z.X] = true
		top, bottom = math.Min(top, z.Y), math.Max(bottom, z.Y+z.H)
	}
	if len(lefts) < 2 {
		t.Fatalf("the %d sinks stand in %d column, want them wrapped", sinks, len(lefts))
	}
	// Twice the hub, unless that is less than ZoneWrapMin boxes: a rank that
	// may not wrap below that count may not be wrapped shorter than it either.
	limit := math.Max(2*hub.H, float64(o.ZoneWrapMin)*(o.ZoneMinH+o.ZoneGapY))
	if bottom-top > limit {
		t.Errorf("the wrapped rank is %.0f tall, more than %.0f", bottom-top, limit)
	}
	xs := make([]float64, 0, len(lefts))
	for x := range lefts {
		xs = append(xs, x)
	}
	sort.Float64s(xs)
	for i := 1; i < len(xs); i++ {
		w := b["sink00"].W
		if gap := xs[i] - xs[i-1] - w; math.Abs(gap-o.ZoneGapY) > 0.5 {
			t.Errorf("columns of one rank %.0f apart, want %.0f", gap, o.ZoneGapY)
		}
	}
	// The links into the far columns pass under the near ones rather than
	// detouring around them: one curve from the hub to each sink.
	for _, l := range r.ZoneLinks {
		if len(l.Points) != 2 {
			t.Errorf("the link %s→%s has %d points, want a single curve", l.From, l.To, len(l.Points))
		}
	}
}

// A zone link has to start and end just off the border of the box it joins, or
// it reads as a line passing through a zone rather than as one leaving it.
func TestZoneLinkRunsBetweenBoxBorders(t *testing.T) {
	g := zonesAcrossLayers()
	r := Compute(g, Options{})
	boxes := map[string]ZoneBox{}
	for _, z := range r.Zones {
		boxes[z.ID] = z
	}
	if len(r.ZoneLinks) == 0 {
		t.Fatal("no zone link to check")
	}
	// Just outside the border, by the gap that keeps the arrowhead clear of the
	// box it points at.
	onBorder := func(b ZoneBox, p Point) bool {
		slack := DefaultOptions().ZoneLinkGap + 1
		insideX := p.X >= b.X-slack && p.X <= b.X+b.W+slack
		insideY := p.Y >= b.Y-slack && p.Y <= b.Y+b.H+slack
		outside := p.X < b.X || p.X > b.X+b.W || p.Y < b.Y || p.Y > b.Y+b.H
		return insideX && insideY && outside
	}
	for _, bd := range r.ZoneLinks {
		last := bd.Points[len(bd.Points)-1]
		if !onBorder(boxes[bd.From], bd.Points[0]) {
			t.Errorf("link %s→%s starts at (%.0f,%.0f), nowhere near the source box", bd.From, bd.To, bd.Points[0].X, bd.Points[0].Y)
		}
		if !onBorder(boxes[bd.To], last) {
			t.Errorf("link %s→%s ends at (%.0f,%.0f), nowhere near the target box", bd.From, bd.To, last.X, last.Y)
		}
	}
}

// Two zones that exchange datasets both ways still have a direction: the one
// that carries more. Resolving the pair by weight rather than by whichever the
// traversal reached first is what keeps a project with heavy two-way traffic
// from collapsing into a single column of boxes.
func TestZoneLayeringFollowsTheHeavierDirection(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	add := func(id, zone string, kind model.NodeKind) {
		nodes = append(nodes, model.Node{ID: id, Name: id, Kind: kind})
		byRef[id] = zone
	}
	// Zone "a" feeds "b" four times over; "b" sends one thing back.
	for i := 0; i < 4; i++ {
		add(fmt.Sprintf("a%d", i), "a", model.KindDataset)
		add(fmt.Sprintf("b%d", i), "b", model.KindRecipe)
		edges = append(edges, model.Edge{From: fmt.Sprintf("a%d", i), To: fmt.Sprintf("b%d", i)})
	}
	add("back", "b", model.KindDataset)
	add("sink", "a", model.KindRecipe)
	edges = append(edges, model.Edge{From: "back", To: "sink"})

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, byRef)

	r := Compute(g, Options{})
	boxes := map[string]ZoneBox{}
	for _, z := range r.Zones {
		boxes[z.ID] = z
	}
	if boxes["a"].X >= boxes["b"].X {
		t.Errorf("zone A feeds B four times to B's one, so A belongs upstream: A at x=%.0f, B at x=%.0f",
			boxes["a"].X, boxes["b"].X)
	}
}

// The arrangement has to start at the origin: fit-to-viewport in the renderer
// assumes the content begins there, and relaxing the boxes moves them freely.
func TestZoneLayoutStartsAtTheOrigin(t *testing.T) {
	for _, g := range []*model.Graph{zonesAcrossLayers(), demoLike(), zonedFan()} {
		r := Compute(g, Options{})
		minX, minY := math.Inf(1), math.Inf(1)
		for _, z := range r.Zones {
			minX = math.Min(minX, z.X)
			minY = math.Min(minY, z.Y)
		}
		if minX < -0.5 || minY < -0.5 || minX > 0.5 || minY > 0.5 {
			t.Errorf("layout starts at (%.1f,%.1f), want the origin", minX, minY)
		}
		for _, n := range r.Nodes {
			if n.X+n.W > r.Width+0.5 || n.Y+n.H > r.Height+0.5 {
				t.Errorf("node %s (%.0f,%.0f) falls outside the reported %.0fx%.0f bounds",
					n.ID, n.X, n.Y, r.Width, r.Height)
			}
		}
	}
}

// A source with no predecessors belongs next to what reads it, not in a column
// of every input dataset down the left edge.
func TestSourceMovesNextToItsConsumer(t *testing.T) {
	// A long chain, plus one source feeding only its last recipe.
	g := chain(8)
	nodes := append([]model.Node{}, g.Nodes...)
	nodes = append(nodes, model.Node{ID: "late_src", Name: "late_src", Kind: model.KindDataset})
	edges := append([]model.Edge{}, g.Edges...)
	edges = append(edges, model.Edge{From: "late_src", To: "n7"})

	r := Compute(model.NewGraph("TEST", nodes, edges), Options{})
	consumer := nodeByID(t, r, "n7")
	source := nodeByID(t, r, "late_src")

	if source.Layer != consumer.Layer-1 {
		t.Errorf("source is in layer %d and its only consumer in %d: want one layer apart",
			source.Layer, consumer.Layer)
	}
}

// zonesAcrossLayers builds two zones that both span the whole flow, which is how
// zones are actually used — a functional domain, not a stage. This is the shape
// that made bounding-box bands overlap.
func zonesAcrossLayers() *model.Graph {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}

	for _, side := range []struct{ prefix, zone string }{{"a", "za"}, {"b", "zb"}} {
		for i := 0; i < 8; i++ {
			id := fmt.Sprintf("%s%d", side.prefix, i)
			kind := model.KindDataset
			if i%2 == 1 {
				kind = model.KindRecipe
			}
			nodes = append(nodes, model.Node{ID: id, Name: id, Kind: kind})
			byRef[id] = side.zone
			if i > 0 {
				edges = append(edges, model.Edge{From: fmt.Sprintf("%s%d", side.prefix, i-1), To: id})
			}
		}
	}
	// Cross-zone edges, which is what pulls a zone up in one layer and down in
	// the next once the crossing reduction tries to honour them.
	edges = append(edges,
		model.Edge{From: "a1", To: "b2"},
		model.Edge{From: "b3", To: "a4"},
		model.Edge{From: "a5", To: "b6"},
	)

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{
		{ID: "za", Name: "Domaine A", Color: "#4c8dff"},
		{ID: "zb", Name: "Domaine B", Color: "#46c0a0"},
	}, byRef)
	return g
}

// The boxes must not overlap. A zone drawn over its neighbour is worse than no
// zone at all: it hides the flow it is supposed to organise.
func TestZoneBoxesNeverOverlap(t *testing.T) {
	r := Compute(zonesAcrossLayers(), Options{})
	if len(r.Zones) != 2 {
		t.Fatalf("want 2 boxes, got %d", len(r.Zones))
	}
	assertNoOverlap(t, r.Zones)
}

func assertNoOverlap(t *testing.T, boxes []ZoneBox) {
	t.Helper()
	for i, a := range boxes {
		for _, b := range boxes[i+1:] {
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Errorf("boxes %s (x %.0f..%.0f, y %.0f..%.0f) and %s (x %.0f..%.0f, y %.0f..%.0f) overlap",
					a.ID, a.X, a.X+a.W, a.Y, a.Y+a.H, b.ID, b.X, b.X+b.W, b.Y, b.Y+b.H)
			}
		}
	}
}

// Each zone's nodes must all be inside its own box, which is the other half of
// the same promise: disjoint boxes mean nothing if a node sits outside its own.
func TestEveryNodeStaysInItsBox(t *testing.T) {
	g := zonesAcrossLayers()
	r := Compute(g, Options{})
	boxes := map[string]ZoneBox{}
	for _, b := range r.Zones {
		boxes[b.ID] = b
	}
	for _, n := range r.Nodes {
		meta, _ := g.Node(n.ID)
		box, ok := boxes[meta.Zone]
		if !ok {
			continue
		}
		if n.Y < box.Y || n.Y+n.H > box.Y+box.H || n.X < box.X || n.X+n.W > box.X+box.W {
			t.Errorf("node %s (%.0f,%.0f) is outside box %s (x %.0f..%.0f, y %.0f..%.0f)",
				n.ID, n.X, n.Y, box.ID, box.X, box.X+box.W, box.Y, box.Y+box.H)
		}
	}
}

// demoLike mimics the shape the demo server generates: wide layers, zones
// assigned round-robin across each layer, and extra sources hanging off recipes.
func demoLike() *model.Graph {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	zoneIDs := []string{"z1", "z2", "z3"}
	byLayer := [][]string{}

	for l := 0; l < 9; l++ {
		count := 7
		if l%3 == 2 {
			count = 5
		}
		cur := []string{}
		for i := 0; i < count; i++ {
			id := fmt.Sprintf("l%dn%d", l, i)
			kind := model.KindDataset
			if l%2 == 1 {
				kind = model.KindRecipe
			}
			nodes = append(nodes, model.Node{ID: id, Name: id, Kind: kind})
			cur = append(cur, id)
			if l > 0 {
				prev := byLayer[l-1]
				edges = append(edges, model.Edge{From: prev[i%len(prev)], To: id})
				edges = append(edges, model.Edge{From: prev[(i*3+1)%len(prev)], To: id})
			}
		}
		if l%2 == 1 {
			for k := 0; k < 3; k++ {
				id := fmt.Sprintf("ref_l%dk%d", l, k)
				nodes = append(nodes, model.Node{ID: id, Name: id, Kind: model.KindDataset})
				edges = append(edges, model.Edge{From: id, To: cur[k%len(cur)]})
				cur = append(cur, id)
			}
		}
		byLayer = append(byLayer, cur)
	}
	for _, refs := range byLayer {
		for i, ref := range refs {
			byRef[ref] = zoneIDs[i%len(zoneIDs)]
		}
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "z1", Name: "Z1"}, {ID: "z2", Name: "Z2"}, {ID: "z3", Name: "Z3"}}, byRef)
	return g
}

// The shape both earlier attempts broke on: wide layers, zones cutting across
// every one of them, and extra sources hanging off recipes.
func TestWideFlowKeepsEveryZoneInItsBox(t *testing.T) {
	g := demoLike()
	r := Compute(g, Options{})

	if len(r.Zones) != 3 {
		t.Fatalf("want 3 boxes, got %d", len(r.Zones))
	}
	assertNoOverlap(t, r.Zones)

	boxes := map[string]ZoneBox{}
	for _, b := range r.Zones {
		boxes[b.ID] = b
	}
	for _, n := range r.Nodes {
		meta, _ := g.Node(n.ID)
		box, ok := boxes[meta.Zone]
		if !ok {
			t.Fatalf("node %s has zone %q, which has no band", n.ID, meta.Zone)
		}
		if n.Y < box.Y || n.Y+n.H > box.Y+box.H || n.X < box.X || n.X+n.W > box.X+box.W {
			t.Errorf("node %s (%.0f,%.0f) escapes box %s (x %.0f..%.0f, y %.0f..%.0f)",
				n.ID, n.X, n.Y, box.ID, box.X, box.X+box.W, box.Y, box.Y+box.H)
		}
	}
}

// A zone nothing links to has no reason to be at any particular height, and
// aiming it at the height it happens to be at is not the same as leaving it
// alone: the separation pass pulls a column back by the displacement it had to
// introduce, so a box that re-targets itself every pass integrates that
// correction instead of being pulled out of it. It climbed four hundred units a
// pass and ended up alone in the sky above the project, with its own column
// stretched out underneath to reach it — which is what a "Zone par défaut"
// holding a few stray objects looked like on a real instance.
func TestAZoneWithNoLinksStaysWithItsColumn(t *testing.T) {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}

	// A hub that three source zones feed, and a tail after it.
	nodes = append(nodes,
		model.Node{ID: "hub_r", Name: "hub_r", Kind: model.KindRecipe},
		model.Node{ID: "hub_d", Name: "hub_d", Kind: model.KindDataset},
		model.Node{ID: "tail_r", Name: "tail_r", Kind: model.KindRecipe},
		model.Node{ID: "tail_d", Name: "tail_d", Kind: model.KindDataset})
	byRef["hub_r"], byRef["hub_d"] = "hub", "hub"
	byRef["tail_r"], byRef["tail_d"] = "tail", "tail"
	edges = append(edges,
		model.Edge{From: "hub_r", To: "hub_d"},
		model.Edge{From: "hub_d", To: "tail_r"},
		model.Edge{From: "tail_r", To: "tail_d"})

	// Source zones of uneven size, so the column is not uniform, plus one zone
	// joined to nothing at all.
	fill := func(zone string, n int, into string) {
		for i := 0; i < n; i++ {
			ds := fmt.Sprintf("%s_d%d", zone, i)
			rc := fmt.Sprintf("%s_r%d", zone, i)
			nodes = append(nodes,
				model.Node{ID: ds, Name: ds, Kind: model.KindDataset},
				model.Node{ID: rc, Name: rc, Kind: model.KindRecipe})
			edges = append(edges, model.Edge{From: ds, To: rc})
			byRef[ds], byRef[rc] = zone, zone
			if into != "" {
				edges = append(edges, model.Edge{From: rc, To: into})
			}
		}
	}
	fill("params", 1, "hub_r")
	fill("newsrc", 6, "hub_r")
	fill("oldsrc", 1, "hub_r")
	fill("orphan", 2, "")

	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{
		{ID: "orphan", Name: "Zone par défaut"},
		{ID: "params", Name: "Paramètres"},
		{ID: "newsrc", Name: "New sources"},
		{ID: "oldsrc", Name: "Old sources"},
		{ID: "hub", Name: "Comparaison"},
		{ID: "tail", Name: "Sortie"},
	}, byRef)

	r := Compute(g, Options{})
	opts := Options{}.withDefaults()
	assertNoOverlap(t, r.Zones)

	byID := map[string]ZoneBox{}
	for _, z := range r.Zones {
		byID[z.ID] = z
	}

	// The whole rank-0 column, in order, with no space between two boxes beyond
	// the gap. A void anywhere in it is the defect, wherever the orphan landed.
	column := []ZoneBox{}
	for _, id := range []string{"orphan", "params", "newsrc", "oldsrc"} {
		z := byID[id]
		if z.ID == "" {
			t.Fatalf("zone %s manquante: %+v", id, r.Zones)
		}
		column = append(column, z)
	}
	sort.Slice(column, func(a, b int) bool { return column[a].Y < column[b].Y })
	for i := 1; i < len(column); i++ {
		void := column[i].Y - (column[i-1].Y + column[i-1].H)
		if void > opts.ZoneGapY*1.5 {
			t.Errorf("trou de %.0f entre %s et %s, pour un écart attendu de %.0f",
				void, column[i-1].Name, column[i].Name, opts.ZoneGapY)
		}
	}

	// And they all still share their column.
	axis := column[0].X + column[0].W/2
	for _, z := range column {
		if math.Abs((z.X+z.W/2)-axis) > 1 {
			t.Errorf("%s n'est pas sur l'axe de sa colonne: %.0f vs %.0f", z.Name, z.X+z.W/2, axis)
		}
	}
}

// A zone DSS holds nothing in gets a box, on a shelf under the arrangement: it
// is somewhere work is meant to go, and hidden it could not even be seen to
// exist. Under and not beside, so it claims no rank it has no edge to earn.
func TestAnEmptyZoneIsShelvedUnderTheFlow(t *testing.T) {
	g := zonesAcrossLayers()
	g.Zones = append(g.Zones, model.Zone{ID: "zn", Name: "Nouvelle", Empty: true})
	r := Compute(g, Options{})

	var empty ZoneBox
	bottom := 0.0
	for _, b := range r.Zones {
		if b.ID == "zn" {
			empty = b
			continue
		}
		bottom = math.Max(bottom, b.Y+b.H)
	}
	if !empty.Empty || empty.W == 0 || empty.H == 0 {
		t.Fatalf("the empty zone has no box of its own: %+v", r.Zones)
	}
	if empty.Y < bottom {
		t.Errorf("the empty zone starts at y=%.0f, inside the arrangement that ends at y=%.0f", empty.Y, bottom)
	}
	if r.Height < empty.Y+empty.H {
		t.Errorf("the result is %.0f tall and does not reach the shelf (%.0f)", r.Height, empty.Y+empty.H)
	}
	assertNoOverlap(t, r.Zones)
}

// Several empty zones go side by side and wrap at the arrangement's width,
// rather than running off as one long row.
func TestEmptyZonesWrapAtTheArrangementsWidth(t *testing.T) {
	g := zonesAcrossLayers()
	for i := 0; i < 12; i++ {
		g.Zones = append(g.Zones, model.Zone{ID: fmt.Sprintf("e%d", i), Name: "Vide", Empty: true})
	}
	r := Compute(g, Options{})
	rows := map[float64]bool{}
	for _, b := range r.Zones {
		if b.Empty {
			rows[b.Y] = true
		}
	}
	if len(rows) < 2 {
		t.Errorf("twelve empty zones on %d row(s)", len(rows))
	}
	assertNoOverlap(t, r.Zones)
}

// proxyFlow is a zone whose recipe joins a table of its own with two from
// another zone, and writes one of its outputs into a third.
func proxyFlow() *model.Graph {
	nodes := []model.Node{
		{ID: "contrats", Name: "contrats", Kind: model.KindDataset, Zone: "src"},
		{ID: "personnes", Name: "personnes", Kind: model.KindDataset, Zone: "src"},
		{ID: "raw", Name: "raw", Kind: model.KindDataset, Zone: "work"},
		{ID: "prep", Name: "prep", Kind: model.KindRecipe, Zone: "work"},
		{ID: "enhanced", Name: "enhanced", Kind: model.KindDataset, Zone: "work"},
		{ID: "join", Name: "join", Kind: model.KindRecipe, Zone: "work"},
		{ID: "joined", Name: "joined", Kind: model.KindDataset, Zone: "work"},
		{ID: "export", Name: "export", Kind: model.KindDataset, Zone: "out"},
		{ID: "use", Name: "use", Kind: model.KindRecipe, Zone: "out"},
		{ID: "final", Name: "final", Kind: model.KindDataset, Zone: "out"},
	}
	edges := []model.Edge{
		{From: "raw", To: "prep"}, {From: "prep", To: "enhanced"},
		{From: "enhanced", To: "join"}, {From: "contrats", To: "join"}, {From: "personnes", To: "join"},
		{From: "join", To: "joined"}, {From: "join", To: "export"},
		// Read twice in its own zone, so that one proxy has to serve both.
		{From: "contrats", To: "prep"},
		{From: "export", To: "use"}, {From: "use", To: "final"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	zones := map[string]string{}
	for _, n := range nodes {
		zones[n.ID] = n.Zone
	}
	g.AttachZones([]model.Zone{{ID: "src", Name: "Sources"}, {ID: "work", Name: "Travail"}, {ID: "out", Name: "Sorties"}}, zones)
	return g
}

func proxyOf(r Result, zone, of string) (Proxy, int) {
	var found Proxy
	n := 0
	for _, p := range r.Proxies {
		if p.Zone == zone && p.Of == of {
			found = p
			n++
		}
	}
	return found, n
}

// What a recipe reads from another zone is drawn beside it, in its own box,
// wired to it: the one link between the boxes says that a zone feeds another,
// and this says what the recipe reads.
func TestAnInputFromAnotherZoneIsDrawnBesideItsRecipe(t *testing.T) {
	g := proxyFlow()
	r := Compute(g, Options{})
	join := nodeByID(t, r, "join")
	var work ZoneBox
	for _, b := range r.Zones {
		if b.ID == "work" {
			work = b
		}
	}
	for _, of := range []string{"contrats", "personnes"} {
		p, n := proxyOf(r, "work", of)
		if n != 1 {
			t.Fatalf("want one proxy of %s in the zone that reads it, got %d", of, n)
		}
		if p.X < work.X || p.Y < work.Y || p.X+p.W > work.X+work.W || p.Y+p.H > work.Y+work.H {
			t.Errorf("proxy of %s at (%.0f,%.0f) is outside the box of the zone it is drawn in", of, p.X, p.Y)
		}
		if p.X+p.W > join.X {
			t.Errorf("proxy of %s ends at x=%.0f, after the recipe that reads it at x=%.0f", of, p.X+p.W, join.X)
		}
		wired := false
		for _, e := range p.Edges {
			if e.From == of && e.To == "join" && len(e.Points) >= 2 {
				wired = true
			}
		}
		if !wired {
			t.Errorf("proxy of %s is not wired to join under the real names: %+v", of, p.Edges)
		}
		if _, n := proxyOf(r, "src", of); n != 0 {
			t.Errorf("a proxy of %s stands in its own zone", of)
		}
	}
}

// One proxy per object and zone: a table read by two recipes of a zone is one
// input with two edges, as it would be if it lived there.
func TestAProxyServesEveryRecipeOfItsZone(t *testing.T) {
	r := Compute(proxyFlow(), Options{})
	p, n := proxyOf(r, "work", "contrats")
	if n != 1 {
		t.Fatalf("want one proxy of contrats in work, got %d", n)
	}
	to := map[string]bool{}
	for _, e := range p.Edges {
		to[e.To] = true
	}
	if !to["prep"] || !to["join"] {
		t.Errorf("the proxy should feed both recipes that read contrats, feeds %v", to)
	}
}

// What a recipe writes into another zone is drawn after it, and the zone that
// holds it gets nothing: its own recipe is the one beside it there.
func TestAnOutputInAnotherZoneIsDrawnAfterItsRecipe(t *testing.T) {
	r := Compute(proxyFlow(), Options{})
	join := nodeByID(t, r, "join")
	p, n := proxyOf(r, "work", "export")
	if n != 1 {
		t.Fatalf("want one proxy of export beside the recipe writing it, got %d", n)
	}
	if p.X < join.X+join.W {
		t.Errorf("proxy of an output at x=%.0f, before the recipe writing it ends at x=%.0f", p.X, join.X+join.W)
	}
	if _, n := proxyOf(r, "out", "join"); n != 0 {
		t.Errorf("a recipe got a proxy; only the objects at the far end of a recipe do")
	}
}

// Zoomed in, the line between two zones lands on the objects it carries: it
// leaves the real card, reaches its zone's border level with it, crosses to
// the other box and runs on to the proxy — and the other way round for an
// output, which runs from the proxy beside its recipe to the real card.
func TestAProxyLinkRunsBetweenTheCardsItJoins(t *testing.T) {
	r := Compute(proxyFlow(), Options{})
	boxes := map[string]ZoneBox{}
	for _, z := range r.Zones {
		boxes[z.ID] = z
	}
	gap := DefaultOptions().ZoneLinkGap
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	check := func(name string, link []Point, from Node, fromBox ZoneBox, to Node, toBox ZoneBox) {
		t.Helper()
		if len(link) != 4 {
			t.Fatalf("%s: want card, border, border, card, got %v", name, link)
		}
		want := []Point{
			{X: from.X + from.W, Y: from.Y + from.H/2},
			{X: fromBox.X + fromBox.W + gap, Y: from.Y + from.H/2},
			{X: toBox.X - gap, Y: to.Y + to.H/2},
			{X: to.X, Y: to.Y + to.H/2},
		}
		for i, w := range want {
			if !near(link[i].X, w.X) || !near(link[i].Y, w.Y) {
				t.Errorf("%s: point %d at (%.1f,%.1f), want (%.1f,%.1f)", name, i, link[i].X, link[i].Y, w.X, w.Y)
			}
		}
	}
	in, _ := proxyOf(r, "work", "contrats")
	check("input", in.Link, nodeByID(t, r, "contrats"), boxes["src"], Node{X: in.X, Y: in.Y, W: in.W, H: in.H}, boxes["work"])
	out, _ := proxyOf(r, "work", "export")
	check("output", out.Link, Node{X: out.X, Y: out.Y, W: out.W, H: out.H}, boxes["work"], nodeByID(t, r, "export"), boxes["out"])
}

// A zone link lets the proxies' links stand for it only when they redraw every
// dependency it carries. One that no proxy can redraw — no recipe at either
// end — keeps the pair's link, or a closer look would hide that they touch.
func TestAZoneLinkIsCoveredOnlyWhenEveryDependencyIsRedrawn(t *testing.T) {
	covered := func(r Result) map[string]bool {
		out := map[string]bool{}
		for _, l := range r.ZoneLinks {
			out[l.From+">"+l.To] = l.Covered
		}
		return out
	}
	got := covered(Compute(proxyFlow(), Options{}))
	if !got["src>work"] || !got["work>out"] {
		t.Errorf("every dependency has a proxy link, want both links covered, got %v", got)
	}

	g := proxyFlow()
	nodes := append(g.Nodes, model.Node{ID: "copie", Name: "copie", Kind: model.KindDataset, Zone: "out"})
	edges := append(g.Edges, model.Edge{From: "contrats", To: "copie"}, model.Edge{From: "personnes", To: "use"})
	g2 := model.NewGraph("TEST", nodes, edges)
	zones := map[string]string{}
	for _, n := range nodes {
		zones[n.ID] = n.Zone
	}
	g2.AttachZones([]model.Zone{{ID: "src", Name: "Sources"}, {ID: "work", Name: "Travail"}, {ID: "out", Name: "Sorties"}}, zones)
	got = covered(Compute(g2, Options{}))
	if got["src>out"] {
		t.Errorf("contrats→copie has no recipe to stand a proxy beside, want src→out uncovered")
	}
	if !got["src>work"] {
		t.Errorf("src→work is still redrawn in full, want it covered")
	}
}

// A proxy is a picture of a dependency already in the payload, not an object:
// the nodes, the edges and every zone's counts are what they were.
func TestProxiesAreNotObjects(t *testing.T) {
	g := proxyFlow()
	r := Compute(g, Options{})
	if len(r.Nodes) != len(g.Nodes) {
		t.Errorf("want %d nodes, got %d", len(g.Nodes), len(r.Nodes))
	}
	if len(r.Edges) != len(g.Edges) {
		t.Errorf("want %d edges, got %d", len(g.Edges), len(r.Edges))
	}
	for _, n := range r.Nodes {
		if strings.HasPrefix(n.ID, proxyPrefix) {
			t.Errorf("proxy %s left among the nodes", n.ID)
		}
	}
	for _, e := range r.Edges {
		if strings.HasPrefix(e.From, proxyPrefix) || strings.HasPrefix(e.To, proxyPrefix) {
			t.Errorf("proxy edge %s→%s left among the edges", e.From, e.To)
		}
	}
	for _, b := range r.Zones {
		if b.ID == "work" && b.Datasets != 3 {
			t.Errorf("work holds 3 datasets of its own, counted %d", b.Datasets)
		}
	}
}

// zoneChains builds one zone per name, each holding a table, a recipe and its
// output, and wires the source zone into the recipe of the target zone for every
// pair in links. A pair given twice is a link that carries two tables.
func zoneChains(names []string, links [][2]string) *model.Graph {
	var nodes []model.Node
	var edges []model.Edge
	byRef := map[string]string{}
	var zones []model.Zone
	for _, z := range names {
		in, r, out := z+"_in", z+"_r", z+"_out"
		nodes = append(nodes,
			model.Node{ID: in, Name: in, Kind: model.KindDataset},
			model.Node{ID: r, Name: r, Kind: model.KindRecipe},
			model.Node{ID: out, Name: out, Kind: model.KindDataset})
		edges = append(edges, model.Edge{From: in, To: r}, model.Edge{From: r, To: out})
		byRef[in], byRef[r], byRef[out] = z, z, z
		zones = append(zones, model.Zone{ID: z, Name: z})
	}
	seen := map[[2]string]int{}
	for _, l := range links {
		from := l[0] + "_out"
		if k := seen[l]; k > 0 {
			from = fmt.Sprintf("%s_out%d_%s", l[0], k, l[1])
			nodes = append(nodes, model.Node{ID: from, Name: from, Kind: model.KindDataset})
			edges = append(edges, model.Edge{From: l[0] + "_r", To: from})
			byRef[from] = l[0]
		}
		seen[l]++
		edges = append(edges, model.Edge{From: from, To: l[1] + "_r"})
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones(zones, byRef)
	return g
}

func zoneBoxes(r Result) map[string]ZoneBox {
	out := map[string]ZoneBox{}
	for _, z := range r.Zones {
		out[z.ID] = z
	}
	return out
}

func zoneMiddle(b ZoneBox) float64 { return b.Y + b.H/2 }

// Every column of zones is centred on one axis, whatever it holds and whatever
// is linked to what: the tallest column fixes the axis, and a shorter one
// stands in the middle of it.
func TestEveryColumnOfZonesIsCentredOnOneAxis(t *testing.T) {
	g := zoneChains([]string{"s1", "s2", "s3", "a", "b", "c", "d"}, [][2]string{
		{"s1", "a"}, {"s2", "b"}, {"s3", "c"}, {"a", "d"}, {"b", "d"},
	})
	r := Compute(g, Options{})
	byX := map[float64][]ZoneBox{}
	for _, z := range r.Zones {
		byX[z.X] = append(byX[z.X], z)
	}
	if len(byX) < 3 {
		t.Fatalf("want three columns at least, got %d", len(byX))
	}
	axis := math.NaN()
	for x, column := range byX {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, z := range column {
			lo, hi = math.Min(lo, z.Y), math.Max(hi, z.Y+z.H)
		}
		mid := (lo + hi) / 2
		if math.IsNaN(axis) {
			axis = mid
		}
		if math.Abs(mid-axis) > 1 {
			t.Errorf("the column at x=%.0f is centred on %.0f, the others on %.0f", x, mid, axis)
		}
	}
	assertNoOverlap(t, r.Zones)
}

// A zone of many objects in one column is tall and narrow, yet its card on the
// map writes "120 datasets · 120 recipes" on one line: the box is widened for
// the counts as it is for the name, so the map neither cuts nor abbreviates them.
func TestAZoneIsWideEnoughForItsCountsOnOneLine(t *testing.T) {
	g := zoneChains([]string{"a", "b"}, [][2]string{{"a", "b"}})
	for i := 0; i < 120; i++ {
		d, r := fmt.Sprintf("d%d", i), fmt.Sprintf("r%d", i)
		g.Nodes = append(g.Nodes,
			model.Node{ID: d, Name: d, Kind: model.KindDataset, Zone: "b"},
			model.Node{ID: r, Name: r, Kind: model.KindRecipe, Zone: "b"})
		g.Edges = append(g.Edges, model.Edge{From: d, To: r})
	}
	o := DefaultOptions()
	r := Compute(g, Options{})
	b := zoneBoxes(r)
	title := o.ZoneTitleShare * math.Min(b["a"].H, b["b"].H)
	line := fmt.Sprintf("%d datasets · %d recipes", b["b"].Datasets, b["b"].Recipes)
	if need := o.ZoneTitleAround*title + MonoWidth(line, title*zoneSubRatio); b["b"].W < need {
		t.Errorf("b is %.0f wide, %q needs %.0f", b["b"].W, line, need)
	}
}
