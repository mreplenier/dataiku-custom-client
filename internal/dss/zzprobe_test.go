package dss

// Throwaway probe: finds out what a real instance actually answers, for the
// endpoints that are not in the published REST reference and whose payloads
// therefore cannot be written against with any confidence. Run it against a
// project you can read:
//
//	PROBE_PROJECT=MY_PROJECT go test ./internal/dss -run ZZProbe -v
//
// Deleted once the adapter it informs is written.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"dku/internal/config"
	"dku/internal/model"
	"dku/internal/secret"
)

func probeClient(t *testing.T) (*Client, string) {
	t.Helper()
	project := os.Getenv("PROBE_PROJECT")
	if project == "" {
		t.Skip("no PROBE_PROJECT")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	inst, err := cfg.Instance(os.Getenv("PROBE_INSTANCE"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := secret.Open(config.Dir())
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := inst.ResolveAPIKey(store)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewWithKey(inst, key)
	if err != nil {
		t.Fatal(err)
	}
	return c, project
}

// TestZZProbe asks where a dataset's build state lives.
//
// Three places are plausible and only the instance can say: the flow graph may
// already carry it on each node, the dataset listing may carry it per dataset,
// or it may have an endpoint of its own. The probe prints one whole node and
// one whole dataset entry rather than guessing at field names, and tries the
// candidate endpoints to see which exist at all.
func TestZZProbe(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	base := "/projects/" + escape(project)

	// 1. One entire node of the flow graph, fields and all.
	var graph struct {
		Nodes map[string]json.RawMessage `json:"nodes"`
	}
	if err := c.get(ctx, base+"/flow/graph/", nil, &graph); err != nil {
		fmt.Printf("=== flow/graph err=%v\n", err)
	} else {
		fmt.Printf("=== flow/graph: %d noeuds\n", len(graph.Nodes))
		for _, ref := range firstKeys(graph.Nodes, 2) {
			fmt.Printf("--- noeud %s\n%s\n", ref, indent(graph.Nodes[ref]))
		}
	}

	// 2. One entire entry of the dataset listing.
	var datasets []json.RawMessage
	if err := c.get(ctx, base+"/datasets/", nil, &datasets); err != nil {
		fmt.Printf("=== datasets err=%v\n", err)
	} else if len(datasets) > 0 {
		fmt.Printf("=== datasets: %d\n--- premier\n%s\n", len(datasets), indent(datasets[0]))
	}

	// 3. Candidate endpoints for the state itself. A 404 here is an answer.
	for _, path := range []string{
		base + "/flow/state/",
		base + "/flow/build-state/",
		base + "/flow/recipes-and-datasets-state/",
		base + "/jobs/",
	} {
		var raw json.RawMessage
		start := time.Now()
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %-48s err=%v %7d octets en %v\n", path, err, len(raw), time.Since(start))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 40))
		}
	}
}

// TestZZProbeJob dumps one job whole. Run it with the id of a build you have
// just started — the one thing a job payload cannot be guessed from is a job
// that is not running:
//
//	PROBE_PROJECT=MY_PROJECT PROBE_JOB=Build_xxx go test ./internal/dss -run ZZProbeJob -v
func TestZZProbeJob(t *testing.T) {
	job := os.Getenv("PROBE_JOB")
	if job == "" {
		t.Skip("no PROBE_JOB")
	}
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Both spellings, because which one answers is itself the question.
	for _, path := range []string{
		"/projects/" + escape(project) + "/jobs/" + escape(job) + "/",
		"/projects/" + escape(project) + "/jobs/" + escape(job),
	} {
		var raw json.RawMessage
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %s\n    err=%v %d octets\n", path, err, len(raw))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 120))
		}
	}

	// On a failed build: where the step's message is, and what the log
	// endpoint answers. ExplainFailure reads both, and which one a version
	// fills is only known from here.
	j, err := c.Job(ctx, project, job)
	if err != nil || !j.Failed {
		return
	}
	for _, a := range j.Activities {
		if a.Failed {
			fmt.Printf("=== étape en échec %s → %s\n    message lu dans le job: %q\n", a.ID, a.Target, a.Error)
		}
	}
	f := c.ExplainFailure(ctx, project, j)
	fmt.Printf("=== ExplainFailure\n    source=%s message=%q note=%q\n    %d lignes de log\n", f.Source, f.Message, f.Note, len(f.Log))
	for _, l := range f.Log {
		fmt.Printf("    | %s\n", l)
	}
}

// TestZZProbeSchema asks a real instance the two questions the schema flow is
// written against, and prints what it answers.
//
// Neither endpoint is in the published REST reference — they are the ones
// Dataiku's Python client reaches as recipe.compute_schema_updates() — so what
// they are called and what shape they answer in can only be settled against an
// instance. Point it at a SQL recipe:
//
//	PROBE_PROJECT=MY_PROJECT PROBE_RECIPE=compute_x go test ./internal/dss -run ZZProbeSchema -v
//
// Nothing here writes: the update is read and printed, never applied.
func TestZZProbeSchema(t *testing.T) {
	recipe := os.Getenv("PROBE_RECIPE")
	if recipe == "" {
		t.Skip("no PROBE_RECIPE")
	}
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	base := "/projects/" + escape(project) + "/recipes/" + escape(recipe)

	for _, path := range []string{
		base + "/schema-update",
		base + "/schema-update/",
	} {
		var raw json.RawMessage
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %-60s err=%v %d octets\n", path, err, len(raw))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 80))
		}
	}

	// And what this client reads out of it.
	updates, err := c.OutputSchemaUpdates(ctx, project, recipe)
	fmt.Printf("=== OutputSchemaUpdates err=%v n=%d\n", err, len(updates))
	for _, u := range updates {
		fmt.Printf("    %s (%s) +%v -%v ~%v\n", u.Object, u.Type, u.Added, u.Removed, u.Changed)
	}
}

// TestZZProbeDataset dumps one dataset's definition whole, which is what the
// settings panel is written against:
//
//	PROBE_PROJECT=MY_PROJECT PROBE_DATASET=clients go test ./internal/dss -run ZZProbeDataset -v
//
// Read-only: it prints the definition and the settings this client lifts out of
// it, and renames nothing.
func TestZZProbeDataset(t *testing.T) {
	name := os.Getenv("PROBE_DATASET")
	if name == "" {
		t.Skip("no PROBE_DATASET")
	}
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	def, err := c.Dataset(ctx, project, name)
	if err != nil {
		t.Fatalf("dataset: %v", err)
	}
	raw, _ := json.Marshal(def)
	fmt.Printf("=== définition de %s\n%s\n", name, head(indent(raw), 120))

	settings, err := c.DatasetSettings(ctx, project, name)
	fmt.Printf("=== DatasetSettings err=%v\n", err)
	if err == nil {
		out, _ := json.Marshal(settings)
		fmt.Printf("%s\n", indent(out))
	}
	conns, err := c.ProjectConnections(ctx, project)
	fmt.Printf("=== connexions du projet err=%v %v\n", err, conns)
}

// TestZZProbeConnections asks the instance for its connections of each type
// the project's datasets have — the list the storage panel checks a new
// connection against. It prints what comes back, refusals included: a 403 here
// is a plan that says "type non vérifié", not a broken one.
func TestZZProbeConnections(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	defs, err := c.ListDatasets(ctx, project)
	if err != nil {
		t.Fatalf("datasets: %v", err)
	}
	types := map[string]bool{}
	for _, def := range defs {
		if typ := firstString(def, "type"); typ != "" {
			types[typ] = true
		}
	}
	for _, typ := range sortedKeys(types) {
		names, err := c.ConnectionNames(ctx, typ)
		fmt.Printf("=== %s err=%v %v\n", typ, err, names)
	}
	names, err := c.ConnectionNames(ctx, "all")
	fmt.Printf("=== all err=%v %d connexions\n", err, len(names))
}

func firstKeys(m map[string]json.RawMessage, n int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > n {
		keys = keys[:n]
	}
	return keys
}

func indent(raw json.RawMessage) string {
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return string(raw)
	}
	pretty, err := json.MarshalIndent(out, "   ", "  ")
	if err != nil {
		return string(raw)
	}
	return "   " + string(pretty)
}

func head(s string, lines int) string {
	n := 0
	for i, r := range s {
		if r != '\n' {
			continue
		}
		if n++; n == lines {
			return s[:i] + "\n   […]"
		}
	}
	return s
}

// TestZZProbeScenarios dumps a project's scenarios whole.
//
// The listing is in the published reference; what a scenario *is* — its
// triggers, its steps and their parameters — is not, and it is the part every
// reading of a scenario has to be written against. Step types are strings a
// plugin can add to and DSS has renamed trigger fields between versions, so
// nothing here should be guessed from the Python client's source.
//
// Prints the listing, then one scenario's settings in full, then its payload
// and its last runs:
//
//	PROBE_PROJECT=MY_PROJECT go test ./internal/dss -run ZZProbeScenarios -v
//
// PROBE_SCENARIO picks which one; without it, the first of the listing. Ask it
// of a project whose scenarios are not all alike — a step-based one and a
// custom Python one answer very differently.
func TestZZProbeScenarios(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	base := "/projects/" + escape(project)

	var listing []map[string]any
	if err := c.get(ctx, base+"/scenarios/", nil, &listing); err != nil {
		fmt.Printf("=== scenarios/ err=%v\n", err)
		return
	}
	fmt.Printf("=== scenarios/: %d\n", len(listing))
	// The whole of the first entry, then just the shape of the rest: the
	// listing's own fields are the cheap half of the answer.
	if len(listing) > 0 {
		raw, _ := json.Marshal(listing[0])
		fmt.Printf("--- première entrée du listing\n%s\n", indent(raw))
	}
	for _, s := range listing {
		fmt.Printf("    %-28s type=%-16v active=%v\n", s["id"], s["type"], s["active"])
	}

	// Where a code step keeps its code. The editor writes a query back under
	// the key it was read from and refuses when none of the expected ones is
	// there; this is what says whether the expected ones are the real ones.
	codeKeys := map[string]map[string]int{}
	for _, s := range listing {
		id, _ := s["id"].(string)
		var def map[string]any
		if err := c.get(ctx, base+"/scenarios/"+escape(id)+"/", nil, &def); err != nil {
			continue
		}
		params, _ := def["params"].(map[string]any)
		for _, step := range mapsAt(params, "steps") {
			t := firstString(step, "type")
			if codeSteps[t] == "" {
				continue
			}
			if codeKeys[t] == nil {
				codeKeys[t] = map[string]int{}
			}
			sp, _ := step["params"].(map[string]any)
			for k, v := range sp {
				if _, ok := v.(string); ok {
					codeKeys[t][k]++
				}
			}
		}
	}
	for t, keys := range codeKeys {
		fmt.Printf("=== étapes %s : champs texte de params %v\n", t, keys)
	}

	want := os.Getenv("PROBE_SCENARIO")
	if want == "" && len(listing) > 0 {
		want, _ = listing[0]["id"].(string)
	}
	if want == "" {
		fmt.Println("=== aucun scénario à ouvrir")
		return
	}

	// The settings, the payload and the runs, each tried separately: a 404 on
	// one of them is an answer about this DSS version, not a failure of the
	// probe.
	for _, path := range []string{
		base + "/scenarios/" + escape(want) + "/",
		base + "/scenarios/" + escape(want) + "/payload",
		base + "/scenarios/" + escape(want) + "/payload?extension=py",
		base + "/scenarios/" + escape(want) + "/light",
		base + "/scenarios/" + escape(want) + "/get-last-runs/",
	} {
		var raw json.RawMessage
		start := time.Now()
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %-64s err=%v %7d octets en %v\n", path, err, len(raw), time.Since(start))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 120))
		}
	}
}

// TestZZProbeVariables prints a project's variables object whole — to see what
// it carries besides the two scopes — and what the instance's variables answer
// to this key.
//
//	PROBE_PROJECT=MY_PROJECT go test ./internal/dss -run ZZProbeVariables -v
func TestZZProbeVariables(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := c.get(ctx, "/projects/"+escape(project)+"/variables/", nil, &raw); err != nil {
		fmt.Printf("=== variables err=%v\n", err)
	} else {
		fmt.Printf("=== variables\n%s\n", indent(raw))
	}
	if vars, err := c.InstanceVariables(ctx); err != nil {
		fmt.Printf("=== admin/variables err=%v\n", err)
	} else {
		fmt.Printf("=== admin/variables: %d variables\n", len(vars))
	}
}

// TestZZProbeRows reads the first rows of a dataset, and — for a sql_query
// recipe — prints where its query would run and what would be sent. The query
// is only sent with PROBE_RUN=1: it is a SELECT with a limit, but it is the
// instance's database that runs it.
//
//	PROBE_PROJECT=P PROBE_DATASET=d [PROBE_FILTER=col=val] [PROBE_RANDOM=1] [PROBE_TABLE=1] PROBE_RECIPE=r [PROBE_RUN=1] go test ./internal/dss -run ZZProbeRows -v
func TestZZProbeRows(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if name := os.Getenv("PROBE_DATASET"); name != "" {
		s, err := c.DatasetSample(ctx, project, name, nil, 5, ReadSpec{})
		if err != nil {
			fmt.Printf("=== data err=%v\n", err)
		} else {
			fmt.Printf("=== data: %d colonnes, %d lignes, more=%v\n%v\n", len(s.Columns), len(s.Rows), s.More, s.Rows)
		}
		// PROBE_FILTER=colonne=valeur asks whether this instance applies the
		// data endpoint's filter parameter: the rows come back checked against
		// it, and Ignored says it was not.
		if col, val, ok := strings.Cut(os.Getenv("PROBE_FILTER"), "="); ok {
			var schema []Column
			if settings, err := c.DatasetSettings(ctx, project, name); err == nil {
				for _, col := range settings.Columns {
					schema = append(schema, Column{Name: col.Name, Type: col.Type})
				}
			}
			s, err := c.DatasetSample(ctx, project, name, schema, 5, ReadSpec{Filter: []FilterTerm{{Column: col, Op: "eq", Value: val}}})
			if err != nil {
				fmt.Printf("=== filter err=%v\n", err)
			} else {
				fmt.Printf("=== filter %q: %d lignes, more=%v, ignored=%d\n%v\n", s.Source.Formula, len(s.Rows), s.More, s.Filter.Ignored, s.Rows)
			}
		}
		// PROBE_RANDOM=1 asks whether it applies the sampling parameter: the
		// draw is compared with the first rows.
		if os.Getenv("PROBE_RANDOM") != "" {
			s, err := c.DatasetSample(ctx, project, name, nil, 5, ReadSpec{Random: true})
			if err != nil {
				fmt.Printf("=== random err=%v\n", err)
			} else {
				fmt.Printf("=== random: applied=%v %v\n%v\n", s.Random, s.Notes[0], s.Rows)
			}
		}
		// PROBE_TABLE=1 prints how the table would be queried directly, and
		// with PROBE_RUN=1 reads five rows that way — through the query API,
		// which needs the right to run SQL on the dataset's connection.
		if os.Getenv("PROBE_TABLE") != "" {
			def, err := c.Dataset(ctx, project, name)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := c.ProjectVariables(ctx, project)
			plan, why := PlanTable(def, SourcesOf(project, raw))
			if plan == nil {
				fmt.Printf("=== table: pas de lecture directe : %s\n", why)
			} else {
				sql, _ := plan.Select(ReadSpec{}, nil, 5)
				fmt.Printf("=== table: %s sur %s\n%s\n", plan.Table, plan.Target.Connection, sql)
				if os.Getenv("PROBE_RUN") != "" {
					s, err := c.DatasetTableSample(ctx, project, plan, 5, ReadSpec{})
					if err != nil {
						fmt.Printf("=== table err=%v\n", err)
					} else {
						fmt.Printf("=== table: %d lignes, more=%v\n%v\n", len(s.Rows), s.More, s.Rows)
					}
				}
			}
		}
	}
	name := os.Getenv("PROBE_RECIPE")
	if name == "" {
		return
	}
	r, err := c.Recipe(ctx, project, name)
	if err != nil {
		t.Fatal(err)
	}
	in, out := RecipeInputs(r.Recipe), RecipeOutputs(r.Recipe)
	fmt.Printf("=== recipe %s (%s) inputs=%v outputs=%v\n", name, r.Type(), in, out)
	defs := map[string]map[string]any{}
	for _, ref := range append(in, out...) {
		if d, err := c.Dataset(ctx, project, ref); err == nil {
			defs[ref] = d
		}
	}
	target, err := QueryTargetOf(in, out, defs)
	fmt.Printf("=== target %+v err=%v\n", target, err)
	if err != nil {
		return
	}
	raw, _ := c.ProjectVariables(ctx, project)
	text, refs, missing := Substitute(r.Payload, SourcesOf(project, raw))
	fmt.Printf("=== variables %+v missing=%v\n", refs, missing)
	if len(missing) > 0 {
		return
	}
	q, err := PrepareQuery(text, target.Type, 5)
	fmt.Printf("=== prepared bounded=%v why=%q err=%v\n%s\n", q.Bounded, q.Why, err, q.SQL)
	if err != nil || os.Getenv("PROBE_RUN") != "1" {
		return
	}
	res, err := c.RunQuery(ctx, project, target, q, 5)
	if err != nil {
		fmt.Printf("=== run err=%v\n", err)
		return
	}
	fmt.Printf("=== run: %d lignes en %d ms, more=%v\n%v\n", len(res.Rows), res.ElapsedMS, res.More, res.Rows)
}

// TestZZProbeTimeline prints the first items of a project's timeline whole —
// the grouping reads them field by field, with spellings only seen in the
// Python client — and who the key acts as.
//
//	PROBE_PROJECT=MY_PROJECT go test ./internal/dss -run ZZProbeTimeline -v
func TestZZProbeTimeline(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	who, err := c.Whoami(ctx)
	fmt.Printf("=== auth/info: %q err=%v\n", who, err)
	raw, err := c.Timeline(ctx, project, 5)
	if err != nil {
		fmt.Printf("=== timeline err=%v\n", err)
		return
	}
	fmt.Printf("=== timeline\n%s\n", indent(raw))
	ch := ReadTimeline(raw, TimelineWindow{Since: time.Now().AddDate(0, 0, -30)}, 5)
	fmt.Printf("=== lu: %d actions, %d objets, %d sans objet, partial=%v\n", ch.Read, len(ch.Objects), ch.Skipped, ch.Partial)
}

// TestZZProbeGit asks which of the project's internal Git history endpoints a
// real instance answers, all by GET: the history of an object is what a diff
// within one instance would be read from.
//
//	PROBE_PROJECT=P [PROBE_PATH=recipes/x.json] go test ./internal/dss -run ZZProbeGit -v
func TestZZProbeGit(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	base := "/projects/" + escape(project) + "/git"
	try := func(path string, q url.Values) json.RawMessage {
		var raw json.RawMessage
		err := c.get(ctx, path, q, &raw)
		if err != nil {
			fmt.Printf("=== GET %s %v -> %v\n", path, q, err)
			return nil
		}
		s := indent(raw)
		if len(s) > 3000 {
			s = s[:3000] + "\n…"
		}
		fmt.Printf("=== GET %s %v ->\n%s\n", path, q, s)
		return raw
	}
	// The Python client's DSSProjectGit spells them under /git/actions/, which
	// is where a first probe that tried /git/log did not look.
	try(base+"/status", nil)
	try(base+"/current-branch", nil)
	log := try(base+"/actions/log", url.Values{"count": {"3"}})
	if p := os.Getenv("PROBE_PATH"); p != "" {
		try(base+"/actions/log", url.Values{"path": {p}, "count": {"3"}})
	}
	var parsed struct {
		Entries []map[string]any `json:"entries"`
	}
	json.Unmarshal(log, &parsed)
	if len(parsed.Entries) > 0 {
		id := firstString(parsed.Entries[0], "commit", "commitId", "id", "sha")
		try(base+"/actions/diff", url.Values{"commitFrom": {id}})
	}
}

// TestZZProbeColumnTrail says where the column trail stops on a real project:
// which recipe types it crosses and cannot read, and which impasses it reports,
// counted by reason with the names taken out. It answers whether the next thing
// worth reading is another kind of SQL or another kind of recipe — a visual
// join or group, whose settings are structured and need no guessing at all.
//
// Read-only: lists the project's datasets and recipes and reads each recipe the
// trails cross, once. PROBE_DATASETS caps how many datasets are traced (default
// 40), taking the first three columns of each.
func TestZZProbeColumnTrail(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	graph, err := c.FlowGraph(ctx, project)
	if err != nil {
		t.Fatalf("FlowGraph: %v", err)
	}
	// What the flow says each recipe is, before any of them is read.
	types := map[string]int{}
	for _, n := range graph.Nodes {
		if n.Kind == model.KindRecipe {
			types[n.SubType]++
		}
	}
	fmt.Printf("=== recettes du flow, par type\n")
	for _, k := range probeKeys(types) {
		fmt.Printf("  %-24s %d\n", k, types[k])
	}

	cap := 40
	if v, err := strconv.Atoi(os.Getenv("PROBE_DATASETS")); err == nil && v > 0 {
		cap = v
	}
	defs, err := c.ListDatasets(ctx, project)
	if err != nil {
		t.Fatalf("ListDatasets: %v", err)
	}
	traced, steps := 0, 0
	lost, born := map[string]int{}, map[string]int{}
	byKind := map[string]int{}
	for _, def := range defs {
		if traced >= cap {
			break
		}
		name := firstString(def, "name")
		cols := readDatasetSettings(name, def).Columns
		if name == "" || len(cols) == 0 {
			continue
		}
		traced++
		for i, col := range cols {
			if i == 3 {
				break
			}
			tr, err := c.TraceColumn(ctx, project, graph, name, col.Name)
			if err != nil {
				t.Fatalf("TraceColumn %s.%s: %v", name, col.Name, err)
			}
			steps += len(tr.Steps)
			for _, s := range tr.Steps {
				if s.Derived {
					byKind[s.Kind]++
				}
			}
			for _, l := range tr.Lost {
				reason := probeNormalise(l.Reason)
				if l.Origin {
					born[reason]++
				} else {
					lost[reason]++
				}
			}
		}
	}
	fmt.Printf("=== %d datasets suivis, %d étapes\n", traced, steps)
	fmt.Printf("=== colonnes calculées, par nature\n")
	for _, k := range probeKeys(byKind) {
		fmt.Printf("  %-8s %d\n", k, byKind[k])
	}
	fmt.Printf("=== colonnes nées en route\n")
	for _, k := range probeKeys(born) {
		fmt.Printf("  %4d  %s\n", born[k], k)
	}
	fmt.Printf("=== impasses, par raison\n")
	for _, k := range probeKeys(lost) {
		fmt.Printf("  %4d  %s\n", lost[k], k)
	}
}

// probeNormalise takes the names out of a reason, so that the same impasse on a
// hundred columns is counted once.
func probeNormalise(reason string) string {
	for _, pair := range [][2]string{{"«", "»"}, {"(", ")"}} {
		for {
			a := strings.Index(reason, pair[0])
			if a < 0 {
				break
			}
			b := strings.Index(reason[a:], pair[1])
			if b < 0 {
				break
			}
			reason = reason[:a] + "…" + reason[a+b+len(pair[1]):]
		}
	}
	if len(reason) > 120 {
		reason = reason[:120] + "…"
	}
	return reason
}

func probeKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
