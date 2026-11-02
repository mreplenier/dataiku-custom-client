package doc

import (
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

func sample(schemas []dss.DatasetSchema) *Document {
	g, r := twoZones()
	// kpi has a description; the others do not.
	for i := range g.Nodes {
		if g.Nodes[i].ID == "kpi" {
			g.Nodes[i].Details = []model.Detail{{Label: "Connexion", Value: "snowflake_prod"}, {Label: "Description", Value: "Les indicateurs du mois", Kind: "prose"}}
		}
	}
	return Build(Input{
		Project:  dss.Project{Key: "TEST", Name: "Projet test", Description: "Ce que fait le projet"},
		Instance: "dev",
		ReadAt:   time.Date(2026, 11, 2, 9, 5, 0, 0, time.UTC),
		Graph:    g,
		Layout:   r,
		Schemas:  schemas,
	})
}

var someSchemas = []dss.DatasetSchema{
	{Name: "clients", Columns: []dss.Column{{Name: "id", Type: "bigint", Comment: "Identifiant"}, {Name: "nom", Type: "string"}}},
	{Name: "kpi_mensuels", Columns: []dss.Column{}},
}

// Every link in a document leads somewhere in it: a dictionary whose "Lu par"
// points at a recipe with no entry is a dead end in the one place a reader
// follows links.
func TestEveryLinkLandsOnAnAnchor(t *testing.T) {
	d := sample(someSchemas)
	page := string(d.HTML(nil))
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`id="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		ids[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(page, -1) {
		if !ids[m[1]] {
			t.Errorf("HTML link to #%s, which nothing carries", m[1])
		}
	}

	md := string(d.Markdown()["README.md"])
	mdIDs := map[string]bool{}
	for _, m := range regexp.MustCompile(`<a id="([^"]+)"></a>`).FindAllStringSubmatch(md, -1) {
		mdIDs[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\]\(#([^)]+)\)`).FindAllStringSubmatch(md, -1) {
		if !mdIDs[m[1]] {
			t.Errorf("Markdown link to #%s, which nothing carries", m[1])
		}
	}
}

// What could not be read is said where it would have been: a dataset whose
// schema DSS does not know is not shown as a dataset with no columns.
func TestWhatCouldNotBeReadIsSaid(t *testing.T) {
	page := html.UnescapeString(string(sample(someSchemas).HTML(nil)))
	for _, want := range []string{
		"DSS ne connaît pas le schéma de ce dataset", // kpi_mensuels, listed with no columns
		"1 colonne sur 2 a un commentaire",           // clients
		"Pas de description",                         // clients has none
		"Les indicateurs du mois",                    // kpi has one
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(page, "La liste des datasets n'a pas pu être lue") {
		t.Error("a listing that was read is said to be missing")
	}
	unread := html.UnescapeString(string(sample(nil).HTML(nil)))
	if !strings.Contains(unread, "La liste des datasets n'a pas pu être lue") {
		t.Error("a listing that could not be read is not said to be missing")
	}
	if strings.Contains(unread, "DSS ne connaît pas le schéma") {
		t.Error("with no listing, each dataset is blamed on DSS instead of on the reading")
	}
}

func TestTheMarkdownKeepsItsPicturesBesideIt(t *testing.T) {
	files := sample(someSchemas).Markdown()
	md := string(files["README.md"])
	for _, name := range []string{"img/carte.svg", "img/flow.svg", "img/zone-sources.svg", "img/zone-reporting.svg"} {
		if _, ok := files[name]; !ok {
			t.Errorf("%s is not written", name)
		}
		if !strings.Contains(md, "("+name+")") {
			t.Errorf("the README does not show %s", name)
		}
	}
	// A name is a name: its underscores must not turn into emphasis.
	if !strings.Contains(md, "`raw_clients`") {
		t.Error("a dataset's name is not written as code")
	}
	if strings.Contains(md, "compute_kpi |") && !strings.Contains(md, "`compute_kpi`") {
		t.Error("a recipe's name is written as prose")
	}
}

func TestATableCellStaysOnItsRow(t *testing.T) {
	if got := mdCell("a | b\nc"); got != `a \| b c` {
		t.Errorf("got %q", got)
	}
	if got := mdCode("x`y"); got != "``x`y``" {
		t.Errorf("got %q", got)
	}
}

// The figures at the top say how much of the project is documented, counted
// over what was read: one dataset of two described, one column of two
// commented.
func TestTheStatsSayHowMuchIsDocumented(t *testing.T) {
	stats := map[string]Stat{}
	for _, s := range sample(someSchemas).Stats {
		stats[s.Label] = s
	}
	if s := stats["Datasets décrits"]; s.Sub != "1 sur 3" || !s.HasRatio {
		t.Errorf("datasets described: %+v", s)
	}
	if s := stats["Colonnes commentées"]; s.Sub != "1 sur 2" || s.Value != "50 %" {
		t.Errorf("columns commented: %+v", s)
	}
	for _, s := range sample(nil).Stats {
		if s.Label == "Colonnes commentées" {
			t.Error("columns are counted although no schema was read")
		}
	}
}
