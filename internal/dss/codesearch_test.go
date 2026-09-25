package dss

import (
	"strings"
	"testing"

	"dku/internal/model"
)

func indexOf(sources map[string]string) *CodeIndex {
	ix := NewCodeIndex()
	for ref, code := range sources {
		ix.Replace(ref, code)
	}
	ix.finish()
	return ix
}

func TestSearchFindsTheLineAndSaysWhere(t *testing.T) {
	ix := indexOf(map[string]string{
		"SINISTRES.compute_actifs": "SELECT *\nFROM ANALYTICS.PUBLIC.CONTRATS\nWHERE statut = 'CLOS'",
		"RISQUE.compute_expo":      "SELECT 1",
	})
	res := ix.Search("contrats", SearchOptions{})

	if res.Matched != 1 || len(res.Hits) != 1 {
		t.Fatalf("matched = %d, hits = %d, want one of each", res.Matched, len(res.Hits))
	}
	hit := res.Hits[0]
	if hit.Project != "SINISTRES" || hit.Name != "compute_actifs" {
		t.Errorf("hit = %+v, want the recipe split into its project and name", hit)
	}
	if len(hit.Lines) != 1 || hit.Lines[0].N != 2 {
		t.Fatalf("lines = %+v, want line 2 alone", hit.Lines)
	}
	// The line arrives already split, so the caller underlines the match
	// without doing arithmetic on a string it did not search.
	line := hit.Lines[0]
	if strings.ToLower(line.Match) != "contrats" {
		t.Errorf("match = %q, want the query as the code spells it", line.Match)
	}
	if whole := line.Before + line.Match + line.After; !strings.Contains(strings.ToLower(whole), "from analytics") {
		t.Errorf("the three pieces do not rebuild the line: %q", whole)
	}
}

// A query is a table name, not a pattern: what the reader typed matches
// whatever case the code happens to use.
func TestSearchIgnoresCase(t *testing.T) {
	ix := indexOf(map[string]string{"P.r": "select MontantPrime from t"})
	if res := ix.Search("montantprime", SearchOptions{}); len(res.Hits) != 1 {
		t.Fatalf("hits = %+v, want the one recipe", res.Hits)
	}
}

// Count is every occurrence; Lines is what fits in a row. Conflating them would
// make "3 occurrences" mean "3 lines shown", which is the cap talking.
func TestCountIsNotTheNumberOfLinesShown(t *testing.T) {
	code := strings.Repeat("where statut = 'CLOS'\n", 9)
	ix := indexOf(map[string]string{"P.r": code})
	res := ix.Search("statut", SearchOptions{MaxLines: 2})
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(res.Hits))
	}
	if res.Hits[0].Count != 9 {
		t.Errorf("count = %d, want all 9 occurrences", res.Hits[0].Count)
	}
	if len(res.Hits[0].Lines) != 2 {
		t.Errorf("lines = %d, want the cap of 2", len(res.Hits[0].Lines))
	}
}

// Matched counts everything; Hits stops at the cap. A list of sixty with no
// count would read as "sixty recipes" when there are four hundred.
func TestMatchedCountsPastTheCap(t *testing.T) {
	sources := map[string]string{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		sources["P."+name] = "from contrats"
	}
	res := indexOf(sources).Search("contrats", SearchOptions{MaxHits: 2})
	if len(res.Hits) != 2 {
		t.Errorf("hits = %d, want the cap of 2", len(res.Hits))
	}
	if res.Matched != 5 {
		t.Errorf("matched = %d, want all 5", res.Matched)
	}
}

// A generated query can be one line of forty thousand characters. What comes
// back has to fit a row, and has to still contain what was searched for.
func TestALongLineIsCutAroundTheMatch(t *testing.T) {
	code := strings.Repeat("x", 4000) + "NEEDLE" + strings.Repeat("y", 4000)
	res := indexOf(map[string]string{"P.r": code}).Search("needle", SearchOptions{})
	line := res.Hits[0].Lines[0]
	whole := line.Before + line.Match + line.After
	if len(whole) > maxLineText+8 {
		t.Errorf("line is %d characters, want it cut to about %d", len(whole), maxLineText)
	}
	if line.Match != "NEEDLE" {
		t.Errorf("the cut lost the match: %q", line.Match)
	}
}

// A search over nine hundred recipes out of a thousand is an answer — as long
// as it says it is nine hundred.
func TestASearchCarriesHowMuchOfTheInstanceItCovered(t *testing.T) {
	ix := NewCodeIndex()
	ix.Replace("P.a", "from contrats")
	ix.lost = append(ix.lost, LostRecipe{Ref: "P.b", Reason: "recipe illisible"})
	res := ix.Search("contrats", SearchOptions{})
	if res.Progress.Done {
		t.Error("an index still filling must not report itself as whole")
	}
	if len(res.Lost) != 1 || res.Lost[0].Ref != "P.b" {
		t.Errorf("lost = %+v, want the unread recipe named on every search", res.Lost)
	}
}

// Only recipes whose payload is source. A visual recipe's payload is a settings
// blob, and matching a query against its JSON answers with column names dressed
// up as code.
func TestOnlyCodeRecipesAreIndexed(t *testing.T) {
	g := model.NewGraph("", []model.Node{
		{ID: "P.compute_a", Name: "compute_a", Kind: model.KindRecipe, SubType: "sql_query", Project: "P"},
		{ID: "P.compute_b", Name: "compute_b", Kind: model.KindRecipe, SubType: "join", Project: "P"},
		{ID: "P.clients", Name: "clients", Kind: model.KindDataset, Project: "P"},
	}, nil)

	refs := CodeRefsOf(g)
	if len(refs) != 1 || refs[0].Name != "compute_a" {
		t.Fatalf("refs = %+v, want only the SQL recipe", refs)
	}
	if refs[0].Project != "P" {
		t.Errorf("project = %q, want the node's own owner", refs[0].Project)
	}
}

// The split has to survive a comment with an accent in it, which is where a
// byte offset and a browser's idea of a string index stop agreeing.
func TestTheSplitSurvivesNonASCII(t *testing.T) {
	ix := indexOf(map[string]string{"P.r": "-- rapprochement des quittances réglées\nfrom quittances"})
	res := ix.Search("réglées", SearchOptions{})
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %+v, want the one recipe", res.Hits)
	}
	line := res.Hits[0].Lines[0]
	if line.Match != "réglées" {
		t.Errorf("match = %q, want the accented word whole", line.Match)
	}
	if line.Before != "-- rapprochement des quittances " {
		t.Errorf("before = %q, want everything up to the match", line.Before)
	}
}
