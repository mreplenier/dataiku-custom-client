package model

import "testing"

// Subset is what isolating a lineage is built on: it has to keep the edges
// between what it kept, drop the ones reaching outside, and forget the zones
// that no longer hold anything — a zone box drawn around nothing is the one
// thing an isolated view must not show.
func TestSubsetKeepsOnlyWhatIsInsideIt(t *testing.T) {
	g := NewGraph("TEST", []Node{
		{ID: "a", Kind: KindDataset, Zone: "z1"},
		{ID: "mk", Kind: KindRecipe, Zone: "z1"},
		{ID: "b", Kind: KindDataset, Zone: "z1"},
		{ID: "side", Kind: KindDataset, Zone: "z2"},
	}, []Edge{
		{From: "a", To: "mk"}, {From: "mk", To: "b"}, {From: "b", To: "side"},
	})
	g.Zones = []Zone{{ID: "z1", Name: "Un"}, {ID: "z2", Name: "Deux"}}

	sub := g.Subset(map[string]bool{"a": true, "mk": true, "b": true})

	if len(sub.Nodes) != 3 {
		t.Fatalf("want the three kept objects, got %d", len(sub.Nodes))
	}
	if len(sub.Edges) != 2 {
		t.Errorf("want the two edges between them, got %d", len(sub.Edges))
	}
	for _, e := range sub.Edges {
		if e.To == "side" || e.From == "side" {
			t.Errorf("an edge reaching outside the subset survived: %s→%s", e.From, e.To)
		}
	}
	if len(sub.Zones) != 1 || sub.Zones[0].ID != "z1" {
		t.Errorf("want only the zone that still holds something, got %+v", sub.Zones)
	}
	// The graph it was cut out of is untouched: going back to it has to be
	// instant, which it is not if the cut mutated it.
	if len(g.Nodes) != 4 || len(g.Edges) != 3 || len(g.Zones) != 2 {
		t.Errorf("the original graph was modified: %d nodes, %d edges, %d zones",
			len(g.Nodes), len(g.Edges), len(g.Zones))
	}
}

// A zone holding objects the graph does not show is dropped; a zone holding
// nothing at all is kept and said to be empty — the two look alike from the
// graph and are not the same thing.
func TestAttachZonesKeepsATrulyEmptyZone(t *testing.T) {
	g := NewGraph("P", []Node{{ID: "a", Kind: KindDataset}}, nil)
	g.AttachZones(
		[]Zone{{ID: "here"}, {ID: "elsewhere"}, {ID: "new"}},
		map[string]string{"a": "here", "ghost": "elsewhere"},
	)
	got := map[string]bool{}
	for _, z := range g.Zones {
		got[z.ID] = z.Empty
	}
	if empty, ok := got["here"]; !ok || empty {
		t.Errorf("the zone holding a: %v %v", ok, empty)
	}
	if _, ok := got["elsewhere"]; ok {
		t.Errorf("a zone holding only objects outside the graph was kept")
	}
	if empty, ok := got["new"]; !ok || !empty {
		t.Errorf("the empty zone: kept=%v empty=%v", ok, empty)
	}
	if sub := g.Subset(map[string]bool{"a": true}); len(sub.Zones) != 1 {
		t.Errorf("a subset keeps %d zones, want only the one holding a", len(sub.Zones))
	}
}

// The default zone can be renamed and recoloured; the objects it holds are
// listed in no zone, so they must land in it or its name never reaches the box.
func TestAttachZonesPutsUnzonedObjectsInTheDeclaredDefaultZone(t *testing.T) {
	g := NewGraph("P", []Node{{ID: "a", Kind: KindDataset}, {ID: "b", Kind: KindDataset}}, nil)
	g.AttachZones(
		[]Zone{{ID: "default", Name: "Socle", Color: "#4c8dff"}, {ID: "x", Name: "X"}},
		map[string]string{"b": "x"},
	)
	if n, _ := g.Node("a"); n.Zone != "default" {
		t.Errorf("a is in zone %q, want default", n.Zone)
	}
	for _, z := range g.Zones {
		if z.ID == "default" && z.Empty {
			t.Errorf("the default zone is drawn as empty")
		}
	}
}
