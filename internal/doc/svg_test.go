package doc

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"dku/internal/layout"
	"dku/internal/model"
)

// twoZones is a source zone feeding a reporting zone, with a recipe in the
// second reading a table of the first.
func twoZones() (*model.Graph, *layout.Result) {
	nodes := []model.Node{
		{ID: "raw", Name: "raw_clients", Kind: model.KindDataset, SubType: "PostgreSQL"},
		{ID: "compute_clients", Name: "compute_clients", Kind: model.KindRecipe, SubType: "sql_query"},
		{ID: "clients", Name: "clients", Kind: model.KindDataset, SubType: "Snowflake"},
		{ID: "compute_kpi", Name: "compute_kpi", Kind: model.KindRecipe, SubType: "python"},
		{ID: "kpi", Name: "kpi_mensuels", Kind: model.KindDataset, SubType: "Snowflake"},
	}
	edges := []model.Edge{
		{From: "raw", To: "compute_clients"}, {From: "compute_clients", To: "clients"},
		{From: "clients", To: "compute_kpi"}, {From: "compute_kpi", To: "kpi"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	g.AttachZones([]model.Zone{{ID: "src", Name: "Sources", Color: "#2ab1ac"}, {ID: "rep", Name: "Reporting", Color: "#ff9900"}},
		map[string]string{"raw": "src", "compute_clients": "src", "clients": "src", "compute_kpi": "rep", "kpi": "rep"})
	r := layout.Compute(g, layout.Options{})
	return g, &r
}

// wellFormed fails the test when svg is not XML a browser would load: an
// unescaped name in an SVG file gives an image that does not open at all.
func wellFormed(t *testing.T, svg []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(svg))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, svg)
		}
	}
}

func TestTheWholeFlowShowsEveryObjectAndZone(t *testing.T) {
	g, r := twoZones()
	svg := FlowSVG(g, r)
	wellFormed(t, svg)
	for _, want := range []string{"raw_clients", "clients", "kpi_mensuels", "Sources", "Reporting", ">SQL<", ">Python<", "PostgreSQL"} {
		if !bytes.Contains(svg, []byte(want)) {
			t.Errorf("the flow does not say %q", want)
		}
	}
}

// A zone's picture holds its own objects and the stand-ins for what it reads
// from elsewhere, and nothing of the zones around it.
func TestAZoneIsDrawnWithItsOwnObjectsAndItsInputsFromElsewhere(t *testing.T) {
	g, r := twoZones()
	svg := ZoneSVG(g, r, "rep")
	wellFormed(t, svg)
	s := string(svg)
	if !strings.Contains(s, "kpi_mensuels") {
		t.Error("the zone's own table is missing")
	}
	if !strings.Contains(s, "dans Sources") {
		t.Error("the table read from Sources is not drawn as coming from there")
	}
	if strings.Contains(s, "raw_clients") {
		t.Error("an object of another zone, which this one does not read, is drawn in it")
	}
	if ZoneSVG(g, r, "nowhere") != nil {
		t.Error("a zone the layout has no box for still gives a picture")
	}
}

func TestTheMapSaysWhatEachZoneHolds(t *testing.T) {
	g, r := twoZones()
	svg := MapSVG(r)
	wellFormed(t, svg)
	if !bytes.Contains(svg, []byte("2 datasets · 1 recipe")) {
		t.Errorf("the source zone's card does not say what it holds:\n%s", svg)
	}
	plain := model.NewGraph("TEST", g.Nodes, g.Edges)
	for i := range plain.Nodes {
		plain.Nodes[i].Zone = ""
	}
	flat := layout.Compute(plain, layout.Options{})
	if MapSVG(&flat) != nil {
		t.Error("a project without zones has a map")
	}
}

// Names and colours are whatever a project's authors typed. Neither may break
// the file, and a colour may not carry anything into an attribute.
func TestNamesAndColoursCannotBreakThePicture(t *testing.T) {
	nodes := []model.Node{
		{ID: "a", Name: `ventes <2024> & "retours"`, Kind: model.KindDataset},
		{ID: "r", Name: "r", Kind: model.KindRecipe, SubType: "sync"},
		{ID: "b", Name: "b", Kind: model.KindDataset},
	}
	g := model.NewGraph("TEST", nodes, []model.Edge{{From: "a", To: "r"}, {From: "r", To: "b"}})
	g.AttachZones([]model.Zone{{ID: "z", Name: "Zone <&>", Color: `red" onload="x`}}, map[string]string{"a": "z", "r": "z", "b": "z"})
	r := layout.Compute(g, layout.Options{})
	for _, svg := range [][]byte{FlowSVG(g, &r), MapSVG(&r), ZoneSVG(g, &r, "z")} {
		wellFormed(t, svg)
		if bytes.Contains(svg, []byte("onload")) {
			t.Errorf("a zone's colour reached an attribute as written:\n%s", svg)
		}
	}
}

func TestALongNameKeepsBothEnds(t *testing.T) {
	got := truncateMiddle("NUMERO_DOSSIER_ETABLISSEMENT_REFERENT", 12*monoAdvance*15)
	head, tail, cut := strings.Cut(got, "…")
	if !cut || !strings.HasPrefix(got, "NUMERO") || !strings.HasSuffix(got, "FERENT") {
		t.Errorf("got %q", got)
	}
	// The end is what tells these names apart, so it gets the odd character.
	if len(tail) < len(head) {
		t.Errorf("%q keeps less of its end than of its start", got)
	}
	if n := len([]rune(got)); n != 15 {
		t.Errorf("%q is %d characters, room for 15", got, n)
	}
}
