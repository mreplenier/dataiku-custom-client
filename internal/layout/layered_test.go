package layout

import (
	"fmt"
	"math"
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
	opts := DefaultOptions()
	step := opts.NodeWidth + opts.LayerGap
	for i := 0; i < 5; i++ {
		n := nodeByID(t, r, fmt.Sprintf("n%d", i))
		if n.Layer != i {
			t.Errorf("n%d: want layer %d, got %d", i, i, n.Layer)
		}
		if want := float64(i) * step; math.Abs(n.X-want) > 0.01 {
			t.Errorf("n%d: want X %.1f, got %.1f", i, want, n.X)
		}
	}
}

// A chain is one node per layer, so every node should sit on the same
// horizontal axis. This is what centreLayers exists to guarantee, and getting
// it wrong produces the staircase look that makes a flow hard to read.
func TestChainIsHorizontallyAligned(t *testing.T) {
	r := Compute(chain(8), Options{})
	first := nodeByID(t, r, "n0")
	for i := 1; i < 8; i++ {
		n := nodeByID(t, r, fmt.Sprintf("n%d", i))
		if math.Abs(n.Y-first.Y) > 0.01 {
			t.Errorf("n%d: Y %.2f should match n0's %.2f — chain is not aligned", i, n.Y, first.Y)
		}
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
	if math.Abs(a.Y-b.Y) < DefaultOptions().NodeHeight {
		t.Errorf("a and b overlap: Y %.1f and %.1f", a.Y, b.Y)
	}
	// The two branches are symmetric, so src and sink should end up centred
	// between them.
	mid := (a.Y + b.Y) / 2
	for _, id := range []string{"src", "sink"} {
		if n := nodeByID(t, r, id); math.Abs(n.Y-mid) > 1.0 {
			t.Errorf("%s: Y %.2f should be centred on %.2f between the branches", id, n.Y, mid)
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
	// Two endpoints plus one waypoint per skipped layer (layers 1 and 2).
	if len(long.Points) != 4 {
		t.Errorf("want 4 points for a 3-layer span, got %d: %+v", len(long.Points), long.Points)
	}
	for i := 1; i < len(long.Points); i++ {
		if long.Points[i].X <= long.Points[i-1].X {
			t.Errorf("waypoints must advance in X, got %+v", long.Points)
			break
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
