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

// An edge leaving its zone is marked, because it is drawn as a run between two
// boxes rather than routed like the rest.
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
// empty band floating over the graph.
func TestZoneWithNoNodeHereIsDropped(t *testing.T) {
	g := chain(4)
	g.AttachZones(
		[]model.Zone{{ID: "here", Name: "Ici"}, {ID: "elsewhere", Name: "Ailleurs"}},
		map[string]string{"n0": "here", "n1": "here", "ghost": "elsewhere"},
	)
	r := Compute(g, Options{})
	if len(r.Zones) != 1 || r.Zones[0].ID != "here" {
		t.Fatalf("want only the zone with nodes, got %+v", r.Zones)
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
