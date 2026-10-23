package layout

import (
	"testing"

	"dku/internal/model"
)

func TestASourceGridColumnHoldsItsLongestName(t *testing.T) {
	long := "int_r_core_spider_t_cartes_nationales_identite"
	nodes := []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset},
		{ID: long, Name: long, Kind: model.KindDataset},
		{ID: "b", Name: "b", Kind: model.KindDataset},
	}
	opts := DefaultOptions()
	res := gridLayout(nodes, 2, opts)
	want, _ := sizeOf(nodes[1], opts)
	if want <= opts.NodeWidth {
		t.Fatalf("test needs a name wider than a default card, got %v", want)
	}
	for _, n := range res.Nodes {
		switch n.ID {
		case "a", long:
			if n.W != want {
				t.Errorf("%s: width %v, want the column's %v", n.ID, n.W, want)
			}
		case "b":
			if n.W != opts.NodeWidth {
				t.Errorf("b: width %v, want the default %v", n.W, opts.NodeWidth)
			}
			if n.X != want+opts.LayerGap {
				t.Errorf("b: x %v, want %v", n.X, want+opts.LayerGap)
			}
		}
	}
	if res.Width != want+opts.LayerGap+opts.NodeWidth {
		t.Errorf("width %v", res.Width)
	}
}
