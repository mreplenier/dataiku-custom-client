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
