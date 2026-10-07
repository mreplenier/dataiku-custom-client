package dss

import (
	"context"
	"fmt"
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

	d := DiffSnapshots(here, there, DiffOptions{})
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

	got := verdicts(DiffSnapshots(here, there, DiffOptions{}))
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

	if got := verdicts(DiffSnapshots(here, there, DiffOptions{}))["kpi"]; got.Status != DiffSame {
		t.Errorf("kpi = %+v, attendait identique faute de schéma déclaré en face", got)
	}
}

// Two different kinds of object sharing a name have nothing else worth
// comparing: the other fields are not about the same thing.
func TestDiffStopsAtADifferentKind(t *testing.T) {
	here := snap("design", ObjectState{Ref: "x", Kind: "dataset", Address: "a"})
	there := snap("prod", ObjectState{Ref: "x", Kind: "recipe", SubType: "python"})

	got := verdicts(DiffSnapshots(here, there, DiffOptions{}))["x"]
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

// Each line says where it is in each of the two files — and where it is *not*.
// A diff is about two texts, and the whole use of the numbers is reading that
// one side has drifted from the other.
func TestDiffLinesCarryBothSidesNumbering(t *testing.T) {
	a := []string{"un", "deux", "ajoutée ici", "trois"}
	b := []string{"un", "deux", "trois", "et une de plus là-bas"}

	lines := diffLines(a, b)
	got := make([]string, 0, len(lines))
	for _, l := range lines {
		got = append(got, fmt.Sprintf("%s%d/%d", l.Kind, l.Here, l.There))
	}
	// "un" et "deux" des deux côtés, la ligne ajoutée numérotée ici seulement,
	// "trois" à la ligne 4 ici et 3 là-bas — le décalage se lit —, et la
	// dernière numérotée là-bas seulement.
	want := " 1/1  2/2 +3/0  4/3 -0/4"
	if strings.Join(got, " ") != want {
		t.Errorf("numérotation = %q, attendait %q", strings.Join(got, " "), want)
	}
}

// A folded run is not a line of either file, so it carries no number at all
// rather than the number of the first line it swallowed.
func TestFoldedRunsAreNotNumbered(t *testing.T) {
	var a, b []string
	for i := 0; i < 30; i++ {
		a = append(a, "identique")
		b = append(b, "identique")
	}
	a = append(a, "seulement ici")

	for _, l := range diffLines(a, b) {
		if l.Kind == "@" && (l.Here != 0 || l.There != 0) {
			t.Errorf("repli numéroté %d/%d", l.Here, l.There)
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

// The bulk pass: the code of every recipe, on both sides, in one go — and the
// case it exists for, a recipe that matches on everything two listings can see
// and whose query has been edited here and never deployed.
func TestCompareCodeFindsWhatTheListingsCannotSee(t *testing.T) {
	payload := func(code string) string {
		return `{"recipe":{"name":"r","type":"sql_query"},"payload":"` + code + `"}`
	}
	here, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/recipes/edite"):
			w.Write([]byte(payload("SELECT a\\nFROM t\\nWHERE x > 1")))
		case strings.Contains(r.URL.Path, "/recipes/illisible"):
			w.Write([]byte(payload("SELECT 1")))
		default:
			w.Write([]byte(payload("SELECT 1")))
		}
	}))
	there, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/recipes/edite"):
			w.Write([]byte(payload("SELECT a\\nFROM t")))
		case strings.Contains(r.URL.Path, "/recipes/illisible"):
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			w.Write([]byte(payload("SELECT 1")))
		}
	}))

	verdicts := CompareCode(context.Background(), here, there, "P",
		[]string{"edite", "pareil", "illisible"})

	if v := verdicts["edite"]; !v.Differs || v.Added != 1 || v.Removed != 0 {
		t.Errorf("recipe éditée = %+v, attendait une ligne de plus ici", v)
	}
	if v := verdicts["pareil"]; v.Differs || v.Note != "" {
		t.Errorf("recipe identique = %+v", v)
	}
	// Never silently identical: a code that could not be read is said so.
	if v := verdicts["illisible"]; v.Differs || !strings.Contains(v.Note, "non lu") {
		t.Errorf("recipe illisible = %+v", v)
	}
}

// Folding the bulk pass into a comparison already made: a match becomes a
// difference, the counts follow, and it moves up to where the differences are.
func TestAddCodeDiffPromotesAMatchToADifference(t *testing.T) {
	d := &FlowDiff{
		Objects: []DiffObject{
			{Ref: "a_dataset", Kind: "dataset", Status: DiffOnlyHere},
			{Ref: "z_recipe", Kind: "recipe", Status: DiffSame},
		},
		Counts: DiffCounts{Same: 1, OnlyHere: 1},
	}
	AddCodeDiff(d, map[string]CodeVerdict{
		"z_recipe": {Differs: true, Added: 4, Removed: 2},
	})

	if d.Counts.Same != 0 || d.Counts.Changed != 1 {
		t.Errorf("comptes = %+v", d.Counts)
	}
	// Changed first, whatever the alphabet says.
	if d.Objects[0].Ref != "z_recipe" || d.Objects[0].Status != DiffChanged {
		t.Fatalf("ordre = %+v", d.Objects)
	}
	if got := strings.Join(d.Objects[0].Reasons, " "); !strings.Contains(got, "+4 ici, −2 là-bas") {
		t.Errorf("raison = %q", got)
	}
}

func boolPtr(b bool) *bool { return &b }

func scenarioOf(id string, active bool, schedule, steps []string) ObjectState {
	return ObjectState{
		Ref: ScenarioRef(id), Name: id, Kind: "scenario", SubType: "step_based",
		Active: boolPtr(active), Schedule: schedule, Steps: steps,
	}
}

// The difference a deployment does not carry and that neither flow shows: two
// projects that read identically, and one instance that has quietly stopped
// building itself.
func TestAScenarioSwitchedOffOnTheOtherSideIsTheFirstThingSaid(t *testing.T) {
	a := scenarioOf("NUIT", true, []string{"Tous les jours à 02h00"}, []string{"Construit x"})
	b := scenarioOf("NUIT", false, []string{"Tous les jours à 02h00"}, []string{"Construit x"})

	reasons := compare(a, b, "prod", DiffOptions{})
	if len(reasons) != 1 {
		t.Fatalf("reasons = %v, want exactly the one that matters", reasons)
	}
	if reasons[0] != "actif ici, désactivé sur prod" {
		t.Errorf("reason = %q", reasons[0])
	}
}

func TestATriggerMovedIsReportedInWords(t *testing.T) {
	a := scenarioOf("NUIT", true, []string{"Tous les jours à 02h00"}, nil)
	b := scenarioOf("NUIT", true, []string{"Tous les jours à 05h00"}, nil)

	reasons := compare(a, b, "prod", DiffOptions{})
	if len(reasons) != 1 || !strings.Contains(reasons[0], "02h00") || !strings.Contains(reasons[0], "05h00") {
		t.Errorf("reasons = %v, want both hours named", reasons)
	}
}

// A step count that differs is one fact; a step that changed in place is
// another, and saying which one changed is what makes the difference
// actionable.
func TestAStepThatChangedInPlaceNamesItsNumber(t *testing.T) {
	a := scenarioOf("NUIT", true, nil, []string{"Construit x", "Envoie un rapport"})
	b := scenarioOf("NUIT", true, nil, []string{"Construit x", "Étape exec_sql"})

	reasons := compare(a, b, "prod", DiffOptions{})
	if len(reasons) != 1 || !strings.Contains(reasons[0], "étape 2") {
		t.Fatalf("reasons = %v, want step 2 named", reasons)
	}
}

func TestAnExtraStepIsCounted(t *testing.T) {
	a := scenarioOf("NUIT", true, nil, []string{"Construit x"})
	b := scenarioOf("NUIT", true, nil, []string{"Construit x", "Étape exec_sql"})

	reasons := compare(a, b, "prod", DiffOptions{})
	if len(reasons) != 1 || !strings.Contains(reasons[0], "1 étapes ici, 2 sur prod") {
		t.Errorf("reasons = %v, want the counts", reasons)
	}
}

// Two identical scenarios are identical: the comparison must not invent a
// difference out of fields that do not apply to this kind of object.
func TestTwoIdenticalScenariosDifferInNothing(t *testing.T) {
	a := scenarioOf("NUIT", true, []string{"Tous les jours à 02h00"}, []string{"Construit x"})
	if reasons := compare(a, a, "prod", DiffOptions{}); len(reasons) != 0 {
		t.Errorf("reasons = %v, want none", reasons)
	}
}

// A dataset has no active flag, and the scenario comparison must not run over
// one: false and "not applicable" are different, which is why Active is a
// pointer.
func TestADatasetIsNotComparedAsAScenario(t *testing.T) {
	a := ObjectState{Ref: "clients", Name: "clients", Kind: "dataset", SubType: "Snowflake"}
	b := ObjectState{Ref: "clients", Name: "clients", Kind: "dataset", SubType: "Snowflake"}
	if reasons := compare(a, b, "prod", DiffOptions{}); len(reasons) != 0 {
		t.Errorf("reasons = %v, want none", reasons)
	}
}

// A real instance's flow graph carries no recipe type; the snapshot takes it
// from the recipe listing, as the flow view does. Without it no recipe was
// known to hold code, and the comparison compared no code at all — SQL or
// Python — while saying nothing about it.
func TestSnapshotTypesRecipesFromTheListing(t *testing.T) {
	untyped := strings.NewReplacer(`"recipeType":"sql_query",`, ``, `"recipeType": "sql_query",`, ``).Replace(removalFlow)
	serve := func(recipes int) *Client {
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
				w.Write([]byte(`[]`))
			case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
				w.Write([]byte(untyped))
			case strings.HasSuffix(r.URL.Path, "/recipes/") && recipes == http.StatusOK:
				w.Write([]byte(`[{"name":"compute_scores","type":"python"}]`))
			case strings.HasSuffix(r.URL.Path, "/recipes/"):
				http.Error(w, `{"message":"nope"}`, recipes)
			default:
				w.Write([]byte(`[]`))
			}
		}))
		return c
	}

	s, err := serve(http.StatusOK).SnapshotFlow(context.Background(), "P")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Objects["compute_scores"].SubType; got != "python" || s.TypesUnread != "" {
		t.Errorf("type = %q, illisible = %q", got, s.TypesUnread)
	}

	s, err = serve(http.StatusForbidden).SnapshotFlow(context.Background(), "P")
	if err != nil {
		t.Fatal(err)
	}
	if s.TypesUnread == "" {
		t.Error("an unreadable recipe listing was not said")
	}
}
