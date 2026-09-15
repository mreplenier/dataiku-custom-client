package dss

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func snap(instance string, objects ...ObjectState) *Snapshot {
	s := &Snapshot{Instance: instance, Project: "P", Objects: map[string]ObjectState{}}
	for _, o := range objects {
		if o.Name == "" {
			o.Name = o.Ref
		}
		s.Objects[o.Ref] = o
	}
	return s
}

func verdicts(d *FlowDiff) map[string]DiffObject {
	out := map[string]DiffObject{}
	for _, o := range d.Objects {
		out[o.Ref] = o
	}
	return out
}

// The four answers a comparison can give, and the counts that go on the pill.
func TestDiffSeparatesThePresentFromTheChanged(t *testing.T) {
	here := snap("design",
		ObjectState{Ref: "clients", Kind: "dataset", Columns: []string{"id:bigint"}},
		ObjectState{Ref: "neuf", Kind: "dataset"},
		ObjectState{Ref: "scores", Kind: "dataset", Columns: []string{"id:bigint", "score:double"}},
	)
	there := snap("prod",
		ObjectState{Ref: "clients", Kind: "dataset", Columns: []string{"id:bigint"}},
		ObjectState{Ref: "scores", Kind: "dataset", Columns: []string{"id:bigint"}},
		ObjectState{Ref: "vieux", Kind: "dataset"},
	)

	d := DiffSnapshots(here, there)
	got := verdicts(d)
	if got["clients"].Status != DiffSame {
		t.Errorf("clients = %+v", got["clients"])
	}
	if got["neuf"].Status != DiffOnlyHere {
		t.Errorf("neuf = %+v", got["neuf"])
	}
	if got["vieux"].Status != DiffOnlyThere {
		t.Errorf("vieux = %+v", got["vieux"])
	}
	if got["scores"].Status != DiffChanged {
		t.Errorf("scores = %+v", got["scores"])
	}
	want := DiffCounts{Same: 1, OnlyHere: 1, OnlyThere: 1, Changed: 1}
	if d.Counts != want {
		t.Errorf("compte = %+v, attendait %+v", d.Counts, want)
	}
	// Changed first: a diff is read as a list of things to do.
	if d.Objects[0].Status != DiffChanged {
		t.Errorf("premier = %+v, attendait ce qui a changé", d.Objects[0])
	}
	if d.Objects[len(d.Objects)-1].Status != DiffSame {
		t.Errorf("dernier = %+v, attendait ce qui est identique", d.Objects[len(d.Objects)-1])
	}
}

// Each difference says what it is, in the words someone would use about it.
func TestDiffSaysWhatDiffers(t *testing.T) {
	here := snap("design",
		ObjectState{Ref: "kpi", Kind: "dataset", Address: "snow:AN.DKU.KPI",
			Columns: []string{"a:string", "b:int"}, Producer: "compute_kpi"},
		ObjectState{Ref: "compute_kpi", Kind: "recipe", SubType: "sql_query"},
	)
	there := snap("prod",
		ObjectState{Ref: "kpi", Kind: "dataset", Address: "snow_rec:AN.DKU.KPI",
			Columns: []string{"a:string"}, Producer: "compute_kpi_v2"},
		ObjectState{Ref: "compute_kpi", Kind: "recipe", SubType: "python"},
	)

	got := verdicts(DiffSnapshots(here, there))
	joined := strings.Join(got["kpi"].Reasons, " | ")
	for _, want := range []string{"adresse", "snow_rec", "écrit par compute_kpi ici", "schéma différent", "1 de plus ici"} {
		if !strings.Contains(joined, want) {
			t.Errorf("%q absent des raisons: %s", want, joined)
		}
	}
	if r := strings.Join(got["compute_kpi"].Reasons, " | "); !strings.Contains(r, "type sql_query ici, python sur prod") {
		t.Errorf("type de recipe = %q", r)
	}
}

// A dataset never built on one side declares no columns, and reporting that as
// "every column has gone" would bury the differences that are real.
func TestDiffIgnoresAnUndeclaredSchema(t *testing.T) {
	here := snap("design", ObjectState{Ref: "kpi", Kind: "dataset", Columns: []string{"a:string", "b:int"}})
	there := snap("prod", ObjectState{Ref: "kpi", Kind: "dataset"})

	if got := verdicts(DiffSnapshots(here, there))["kpi"]; got.Status != DiffSame {
		t.Errorf("kpi = %+v, attendait identique faute de schéma déclaré en face", got)
	}
}

// Two different kinds of object sharing a name have nothing else worth
// comparing: the other fields are not about the same thing.
func TestDiffStopsAtADifferentKind(t *testing.T) {
	here := snap("design", ObjectState{Ref: "x", Kind: "dataset", Address: "a"})
	there := snap("prod", ObjectState{Ref: "x", Kind: "recipe", SubType: "python"})

	got := verdicts(DiffSnapshots(here, there))["x"]
	if got.Status != DiffChanged || len(got.Reasons) != 1 {
		t.Fatalf("x = %+v", got)
	}
	if !strings.Contains(got.Reasons[0], "dataset ici, recipe là-bas") {
		t.Errorf("raison = %q", got.Reasons[0])
	}
}

// The snapshot is two requests, and reads what a comparison can see: the kind,
// the recipe type, what writes what, the schema and the address.
func TestSnapshotReadsTheFlowAndTheDatasets(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(removalFlow))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(removalDatasets))
		default:
			http.NotFound(w, r)
		}
	}))

	s, err := c.SnapshotFlow(context.Background(), "P")
	if err != nil {
		t.Fatalf("SnapshotFlow: %v", err)
	}
	scores, ok := s.Objects["scores"]
	if !ok {
		t.Fatalf("objets = %v", s.Objects)
	}
	if scores.Kind != "dataset" || scores.Producer != "compute_scores" {
		t.Errorf("scores = %+v", scores)
	}
	if scores.Address != "snow:AN.DKU.SCORES" {
		t.Errorf("adresse = %q", scores.Address)
	}
	recipe := s.Objects["compute_scores"]
	if recipe.Kind != "recipe" || recipe.SubType != "sql_query" {
		t.Errorf("compute_scores = %+v", recipe)
	}
}

// A dataset listing that cannot be read costs the schema and address, not the
// whole answer: knowing what exists on each side is most of a diff.
func TestSnapshotSurvivesAnUnreadableDatasetListing(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(removalFlow))
		default:
			http.Error(w, `{"message":"nope"}`, http.StatusForbidden)
		}
	}))

	s, err := c.SnapshotFlow(context.Background(), "P")
	if err != nil {
		t.Fatalf("SnapshotFlow: %v", err)
	}
	if len(s.Objects) == 0 {
		t.Fatal("aucun objet malgré un graphe lisible")
	}
	if s.Objects["scores"].Address != "" {
		t.Errorf("adresse = %q, attendait vide", s.Objects["scores"].Address)
	}
}

// The line comparison, and the folding that makes it readable: a change in a
// long recipe should be a few lines to read, not the whole file to scroll.
func TestRecipeLinesAreComparedAndFolded(t *testing.T) {
	var a, b []string
	for i := 0; i < 30; i++ {
		a = append(a, "identique")
		b = append(b, "identique")
	}
	a = append(a, "seulement ici")
	b = append(b, "seulement là-bas", "et ça aussi")
	for i := 0; i < 30; i++ {
		a = append(a, "fin")
		b = append(b, "fin")
	}

	lines := diffLines(a, b)
	var here, there, folded int
	for _, l := range lines {
		switch l.Kind {
		case "+":
			here++
		case "-":
			there++
		case "@":
			folded++
		}
	}
	if here != 1 || there != 2 {
		t.Errorf("+%d / -%d, attendait +1 / -2", here, there)
	}
	if folded != 2 {
		t.Errorf("%d replis, attendait un de chaque côté du changement", folded)
	}
	// Short enough to read: the context either side plus the change, not 63 lines.
	if len(lines) > 10 {
		t.Errorf("%d lignes rendues pour un changement de trois", len(lines))
	}
	for _, l := range lines {
		if l.Kind == "@" && !strings.Contains(l.Text, "28 lignes identiques") {
			t.Errorf("repli = %q", l.Text)
		}
	}
}

func TestIdenticalRecipesAreNotComparedLineByLine(t *testing.T) {
	code := `{"recipe":{"name":"r","type":"sql_query"},"payload":"SELECT 1"}`
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(code))
	}))

	d, err := CompareRecipe(context.Background(), c, c, "P", "r")
	if err != nil {
		t.Fatalf("CompareRecipe: %v", err)
	}
	if !d.Identical || len(d.Lines) != 0 {
		t.Errorf("diff = %+v", d)
	}
}
