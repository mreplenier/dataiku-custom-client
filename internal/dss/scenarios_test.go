package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"dku/internal/model"
)

func settingsOf(t *testing.T, payload string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(payload), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

const nightlyScenario = `{
  "id": "NUIT", "name": "Nuit", "type": "step_based", "active": true,
  "triggers": [
    {"type": "temporal", "active": true,
     "params": {"repeatFrequencyUnit": "DAILY", "hour": 2, "minute": 0}}
  ],
  "params": {"steps": [
    {"id": "s1", "type": "build_flowitem", "name": "Socle",
     "params": {"buildMode": "RECURSIVE_BUILD",
                "builds": [{"type": "DATASET", "itemId": "sinistres_scores"},
                           {"type": "DATASET", "itemId": "kpi_agence"}]}},
    {"id": "s2", "type": "send_report", "name": "Rapport"},
    {"id": "s3", "type": "custom_python", "name": "Post-traitement"}
  ]}
}`

func TestAScenarioSaysWhatItBuildsAndWhatItCouldNotRead(t *testing.T) {
	v := ReadScenario(settingsOf(t, nightlyScenario))

	if v.ID != "NUIT" || !v.Active {
		t.Fatalf("scenario = %+v, want the active NUIT", v)
	}
	want := []string{"kpi_agence", "sinistres_scores"}
	if strings.Join(v.Builds, ",") != strings.Join(want, ",") {
		t.Errorf("builds = %v, want %v, sorted", v.Builds, want)
	}
	if !v.Partial {
		t.Error("a scenario holding a python step covers more than it can name, and has to say so")
	}

	if len(v.Steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(v.Steps))
	}
	if v.Steps[0].Effect != StepBuilds {
		t.Errorf("step 1 = %+v, want a build", v.Steps[0])
	}
	// The mode is in the summary because "builds it every night" and "rebuilds
	// it from scratch every night" are different facts about the same table.
	if !strings.Contains(v.Steps[0].Summary, "ce qui manque en amont") {
		t.Errorf("summary = %q, want the build mode in it", v.Steps[0].Summary)
	}
	// Understood and idle is not the same as not understood: only the second
	// makes the coverage partial.
	if v.Steps[1].Effect != StepNoBuild || v.Steps[1].Reason != "" {
		t.Errorf("step 2 = %+v, want a step known to build nothing", v.Steps[1])
	}
	if v.Steps[2].Effect != StepUnread || v.Steps[2].Reason == "" {
		t.Errorf("step 3 = %+v, want an unread step carrying its reason", v.Steps[2])
	}
}

// A disabled step is in the list because somebody may switch it back on, not
// because it runs. It covers nothing, and it does not make the scenario
// partial either — what is not running cannot be writing.
func TestADisabledStepNeitherBuildsNorObscures(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","enabled":false,
       "params":{"builds":[{"itemId":"clients"}]}},
      {"type":"custom_python","enabled":false}
    ]}}`
	v := ReadScenario(settingsOf(t, payload))
	if len(v.Builds) != 0 {
		t.Errorf("builds = %v, want none: the step is switched off", v.Builds)
	}
	if v.Partial {
		t.Error("a disabled python step writes nothing, so it hides nothing")
	}
	if v.Steps[0].Enabled {
		t.Error("the step's own state must still say it is off")
	}
}

// A build step that names nothing this client can resolve is a gap, not a build
// of nothing. Folding it into "builds nothing" would let the coverage claim a
// table is unbuilt while this very step writes it.
func TestABuildStepThatNamesNothingIsAGap(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","params":{"buildMode":"RECURSIVE_BUILD"}}
    ]}}`
	v := ReadScenario(settingsOf(t, payload))
	if v.Steps[0].Effect != StepUnread {
		t.Errorf("step = %+v, want it marked unread", v.Steps[0])
	}
	if !v.Partial {
		t.Error("the scenario's coverage is partial when a build step is unreadable")
	}
}

// A step may build another project's object, which the flow spells the same way
// everywhere else here.
func TestACrossProjectBuildKeepsTheFlowSpelling(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","params":{"builds":[
        {"type":"DATASET","projectKey":"SOURCE","itemId":"clients"}]}}
    ]}}`
	v := ReadScenario(settingsOf(t, payload))
	if len(v.Builds) != 1 || v.Builds[0] != "SOURCE.clients" {
		t.Errorf("builds = %v, want SOURCE.clients", v.Builds)
	}
}

func TestAChainedScenarioIsRead(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"run_scenario","params":{"scenarioId":"AVAL"}}
    ]}}`
	v := ReadScenario(settingsOf(t, payload))
	if len(v.Steps[0].Scenarios) != 1 || v.Steps[0].Scenarios[0] != "AVAL" {
		t.Errorf("step = %+v, want the scenario it runs", v.Steps[0])
	}
	if v.Steps[0].Effect != StepNoBuild {
		t.Errorf("effect = %q, want no_build: what AVAL builds is AVAL's to say", v.Steps[0].Effect)
	}
}

// The one place an invented answer would be believed and acted on. A schedule
// is phrased only when the fields found add up to one.
func TestATriggerIsNamedRatherThanGivenAnHourItDoesNotHave(t *testing.T) {
	for _, c := range []struct {
		name, params, summary string
		wantReason            bool
	}{
		{"quotidien", `{"repeatFrequencyUnit":"DAILY","hour":2,"minute":0}`, "Tous les jours à 02h00", false},
		{"toutes les 4 heures", `{"repeatFrequencyUnit":"HOURLY","repeatFrequency":4}`, "Toutes les 4 heures", false},
		{"hebdomadaire", `{"repeatFrequencyUnit":"WEEKLY","daysOfWeek":["MONDAY","FRIDAY"],"hour":6,"minute":30}`, "Le lundi, vendredi à 06h30", false},
		{"unité inconnue", `{"repeatFrequencyUnit":"FORTNIGHTLY","hour":2,"minute":0}`, "À 02h00", true},
		{"rien de lisible", `{}`, "Déclencheur temporel", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			payload := `{"id":"S","triggers":[{"type":"temporal","params":` + c.params + `}]}`
			v := ReadScenario(settingsOf(t, payload))
			got := v.Triggers[0]
			if got.Summary != c.summary {
				t.Errorf("summary = %q, want %q", got.Summary, c.summary)
			}
			if (got.Reason != "") != c.wantReason {
				t.Errorf("reason = %q, wantReason = %v", got.Reason, c.wantReason)
			}
		})
	}
}

// A trigger type this client has never seen is named, not given a schedule.
func TestAnUnknownTriggerTypeIsNamedNotPhrased(t *testing.T) {
	const payload = `{"id":"S","triggers":[{"type":"custom_python","active":true}]}`
	v := ReadScenario(settingsOf(t, payload))
	if v.Triggers[0].Reason == "" {
		t.Error("an unread period has to say so")
	}
	if strings.Contains(v.Triggers[0].Summary, "h") && strings.Contains(v.Triggers[0].Summary, "0") {
		t.Errorf("summary = %q, want no invented hour", v.Triggers[0].Summary)
	}
}

// A scenario whose body is a script declares nothing about the flow. Reporting
// it as covering nothing would read as "this scenario is idle".
func TestAScriptScenarioSaysItCannotBeRead(t *testing.T) {
	const payload = `{"id":"S","name":"S","type":"custom_python","active":true}`
	v := ReadScenario(settingsOf(t, payload))
	if !v.Partial || v.Note == "" {
		t.Errorf("view = %+v, want it marked partial with a note", v)
	}
	if len(v.Builds) != 0 {
		t.Errorf("builds = %v, want none claimed", v.Builds)
	}
}

// The outcome is nested under `result` on the instances seen so far. A run that
// carries it at the root means the same thing; one that carries it nowhere has
// to come back unmarked, because an empty outcome read as a success is how a
// failing nightly build goes unnoticed.
func TestARunsOutcomeIsFoundWhereverItSits(t *testing.T) {
	for _, c := range []struct{ name, payload, want string }{
		{"sous result", `{"runId":"r1","result":{"outcome":"FAILED"}}`, "FAILED"},
		{"à la racine", `{"runId":"r1","outcome":"success"}`, "SUCCESS"},
		{"nulle part", `{"runId":"r1"}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			c2, srv := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, "[%s]", c.payload)
			}))
			_ = srv
			runs, err := c2.ScenarioRuns(context.Background(), "P", "S", 5)
			if err != nil {
				t.Fatalf("ScenarioRuns: %v", err)
			}
			if len(runs) != 1 || runs[0].Outcome != c.want {
				t.Errorf("runs = %+v, want outcome %q", runs, c.want)
			}
		})
	}
}

func viewsOf(t *testing.T, payloads ...string) []*ScenarioView {
	t.Helper()
	out := make([]*ScenarioView, 0, len(payloads))
	for _, p := range payloads {
		out = append(out, ReadScenario(settingsOf(t, p)))
	}
	return out
}

// clients is a source: a recipe writes actifs, nothing writes clients.
func coverageGraph() *model.Graph {
	return model.NewGraph("P", []model.Node{
		{ID: "clients", Kind: model.KindDataset},
		{ID: "compute_actifs", Kind: model.KindRecipe},
		{ID: "actifs", Kind: model.KindDataset},
		{ID: "compute_kpi", Kind: model.KindRecipe},
		{ID: "kpi", Kind: model.KindDataset},
	}, []model.Edge{
		{From: "clients", To: "compute_actifs"}, {From: "compute_actifs", To: "actifs"},
		{From: "actifs", To: "compute_kpi"}, {From: "compute_kpi", To: "kpi"},
	})
}

// A source table nobody builds is a source table. Listing it as an orphan would
// bury the real answer under every input the project has.
func TestAnObjectNoRecipeProducesIsNotAnOrphan(t *testing.T) {
	cov := CoverageOf(coverageGraph(), viewsOf(t,
		`{"id":"NUIT","active":true,"params":{"steps":[
           {"type":"build_flowitem","params":{"builds":[{"itemId":"actifs"}]}}]}}`))

	if len(cov.Orphans) != 1 || cov.Orphans[0] != "kpi" {
		t.Fatalf("orphans = %v, want kpi alone — clients has no producer", cov.Orphans)
	}
	if got := cov.ByObject["actifs"]; len(got) != 1 || got[0] != "NUIT" {
		t.Errorf("coverage of actifs = %v, want NUIT", got)
	}
}

// A scenario that is switched off declares what it would build and builds
// nothing. Counting it would report a table as covered when nothing has
// written it since the day somebody turned the scenario off.
func TestAnInactiveScenarioCoversNothing(t *testing.T) {
	cov := CoverageOf(coverageGraph(), viewsOf(t,
		`{"id":"ETEINT","active":false,"params":{"steps":[
           {"type":"build_flowitem","params":{"builds":[{"itemId":"actifs"},{"itemId":"kpi"}]}}]}}`))

	if len(cov.ByObject) != 0 {
		t.Errorf("coverage = %v, want nothing covered", cov.ByObject)
	}
	if len(cov.Orphans) != 2 {
		t.Errorf("orphans = %v, want both built objects", cov.Orphans)
	}
}

// The orphan list is a list of candidates, not a proof, and the reason is the
// scenarios whose steps could not be read.
func TestOrphansCarryTheScenariosThatMightDisproveThem(t *testing.T) {
	cov := CoverageOf(coverageGraph(), viewsOf(t,
		`{"id":"OPAQUE","active":true,"params":{"steps":[{"type":"custom_python"}]}}`))

	if len(cov.Unsure) != 1 || cov.Unsure[0] != "OPAQUE" {
		t.Fatalf("unsure = %v, want the unreadable scenario named", cov.Unsure)
	}
	if len(cov.Orphans) != 2 {
		t.Errorf("orphans = %v, want both — but the list is a question, not an answer", cov.Orphans)
	}
}

// Two scenarios building the same object both appear: which of them ran last
// night is a different question from which of them is meant to.
func TestAnObjectBuiltTwiceNamesBoth(t *testing.T) {
	cov := CoverageOf(coverageGraph(), viewsOf(t,
		`{"id":"B","active":true,"params":{"steps":[{"type":"build_flowitem","params":{"builds":[{"itemId":"kpi"}]}}]}}`,
		`{"id":"A","active":true,"params":{"steps":[{"type":"build_flowitem","params":{"builds":[{"itemId":"kpi"}]}}]}}`))

	got := cov.ByObject["kpi"]
	if len(got) != 2 || got[0] != "A" || got[1] != "B" {
		t.Errorf("coverage of kpi = %v, want both, in id order", got)
	}
}

// A new scenario is a copy of one that already works here, with the identity
// and the history removed — and everything else, including the fields this
// version has never heard of, carried over untouched.
func TestACopiedScenarioKeepsTheShapeAndDropsTheIdentity(t *testing.T) {
	const payload = `{
      "id": "NUIT", "name": "Nuit", "type": "step_based", "active": true,
      "versionTag": {"versionNumber": 7}, "lastRun": {"outcome": "SUCCESS"},
      "aFieldThisVersionInvented": {"deep": [1, 2]},
      "triggers": [{"type": "temporal", "params": {"hour": 2}}],
      "params": {"steps": [{"type": "build_flowitem"}]}
    }`
	out := cleanScenario(settingsOf(t, payload), "NUIT_BIS", "Nuit bis")

	if out["id"] != "NUIT_BIS" || out["name"] != "Nuit bis" {
		t.Errorf("identity = %v/%v, want the new one", out["id"], out["name"])
	}
	for _, gone := range []string{"versionTag", "lastRun"} {
		if _, ok := out[gone]; ok {
			t.Errorf("%s survived the copy", gone)
		}
	}
	// The shape is the whole point of copying rather than writing one.
	if _, ok := out["aFieldThisVersionInvented"]; !ok {
		t.Error("a field this client does not know was dropped: that is what copying is for")
	}
	if out["type"] != "step_based" || out["triggers"] == nil || out["params"] == nil {
		t.Errorf("out = %#v, want the model's shape", out)
	}
	// Created switched off: something that starts writing on a schedule nobody
	// has read is not a default anyone should have to undo.
	if out["active"] != false {
		t.Errorf("active = %v, want false", out["active"])
	}
	// And the model is untouched.
	src := settingsOf(t, payload)
	if src["id"] != "NUIT" {
		t.Error("the copy modified its model")
	}
}

// Nothing to copy is an answer, not a gap to be filled with a template.
func TestCreatingWithNoModelRefuses(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a refusal must not have reached the instance: %s", r.URL.Path)
	}))
	_, err := c.NewScenario(context.Background(), "P", "", "NEW", "New")
	if err == nil || !strings.Contains(err.Error(), "aucun scénario à copier") {
		t.Fatalf("err = %v, want a refusal naming why", err)
	}
}

// ---- ce qu'une vraie instance a dit ----
//
// Les quatre formes ci-dessous viennent d'une sonde sur une instance réelle, et
// chacune corrige une supposition de ce client. Les noms sont réécrits ; les
// clés et les valeurs d'énumération sont celles qui ont été lues.

// Le mode de build est sous jobType. Sous buildMode, il n'était jamais lu — et
// « construit cette table toutes les nuits » et « la reconstruit entièrement
// toutes les nuits » ne sont pas la même phrase.
func TestTheBuildModeIsReadFromJobType(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","name":"Step #1","params":{
         "jobType":"RECURSIVE_FORCED_BUILD","autoUpdateSchemaBeforeEachRecipeRun":false,
         "builds":[{"itemId":"extraction","partitionsSpec":"","type":"DATASET"}]}}]}}`
	v := ReadScenario(settingsOf(t, payload))
	if !strings.Contains(v.Steps[0].Summary, "tout l'amont, de force") {
		t.Errorf("summary = %q, want the mode named", v.Steps[0].Summary)
	}
}

// Le déclencheur sur changement s'appelle ds_modified et met ce qu'il surveille
// sous `watches`, avec la même forme {itemId, type} qu'une étape de build.
func TestTheChangeTriggerIsReadUnderItsRealName(t *testing.T) {
	const payload = `{"id":"S","triggers":[{"type":"ds_modified","active":true,"delay":900,
      "params":{"triggerWhenAllFire":false,
                "watches":[{"itemId":"extraction","partitionsSpec":"","type":"DATASET"}]}}]}`
	v := ReadScenario(settingsOf(t, payload))
	tr := v.Triggers[0]
	if len(tr.Datasets) != 1 || tr.Datasets[0] != "extraction" {
		t.Fatalf("datasets = %v, want what it watches", tr.Datasets)
	}
	if tr.Reason != "" {
		t.Errorf("reason = %q, want none: this one was read", tr.Reason)
	}
}

// Mensuel se met en mots quand l'instance dit quelle semaine. Noter aussi la
// casse : elle répond "Monthly", pas "MONTHLY".
func TestAMonthlyTriggerIsPhrasedWhenTheWeekIsGiven(t *testing.T) {
	const payload = `{"id":"S","triggers":[{"type":"temporal","params":{
      "frequency":"Monthly","monthlyRunOn":"FIRST_WEEK","hour":6,"minute":0,
      "daysOfWeek":["MONDAY"],"timezone":"SERVER"}}]}`
	v := ReadScenario(settingsOf(t, payload))
	tr := v.Triggers[0]
	if tr.Summary != "Tous les mois, la première semaine à 06h00" || tr.Reason != "" {
		t.Errorf("trigger = %+v", tr)
	}
}

// Et quand elle ne le dit pas, le jour reste non lu plutôt qu'inventé.
func TestAMonthlyTriggerWithNoWeekKeepsItsDayUnread(t *testing.T) {
	const payload = `{"id":"S","triggers":[{"type":"temporal","params":{"frequency":"Monthly"}}]}`
	v := ReadScenario(settingsOf(t, payload))
	if v.Triggers[0].Reason == "" {
		t.Error("want the unread day said")
	}
}

// Aucune étape d'aucun des quatre projets sondés ne porte enabled ni disabled.
// Une case qui a l'air de marcher et n'écrit rien est pire que pas de case.
func TestAStepWithNoOnOffFieldIsNotToggleable(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","id":"build_x","name":"Step #1","maxRetriesOnFail":0,
       "runConditionType":"RUN_IF_STATUS_MATCH","params":{"builds":[{"itemId":"x"}]}}]}}`
	v := ReadScenario(settingsOf(t, payload))
	if v.Steps[0].Toggleable {
		t.Error("want it not offered: the instance carries no such field")
	}
	// Et elle compte quand même comme active, parce qu'elle tourne.
	if !v.Steps[0].Enabled || len(v.Builds) != 1 {
		t.Errorf("step = %+v, builds = %v, want it counted as running", v.Steps[0], v.Builds)
	}
}

func TestAStepThatCarriesTheFieldIsToggleable(t *testing.T) {
	const payload = `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"build_flowitem","enabled":true,"params":{"builds":[{"itemId":"x"}]}}]}}`
	if !ReadScenario(settingsOf(t, payload)).Steps[0].Toggleable {
		t.Error("want it offered where the instance carries it")
	}
}

// A code step carries its code in the reading, with where it was found; one
// whose code is elsewhere says so rather than showing an empty query.
func TestACodeStepCarriesItsCodeOrSaysWhereItStopped(t *testing.T) {
	v := ReadScenario(settingsOf(t, `{"id":"S","type":"step_based","params":{"steps":[
      {"type":"exec_sql","params":{"connection":"dwh","sql":"DELETE FROM t"}},
      {"type":"custom_python","params":{"script":"run()"}},
      {"type":"exec_sql","params":{"query":"SELECT 1"}},
      {"type":"build_flowitem","params":{"builds":[{"itemId":"a"}]}}]}}`))
	sql, py, lost, build := v.Steps[0].Code, v.Steps[1].Code, v.Steps[2].Code, v.Steps[3].Code
	if sql == nil || sql.Field != "sql" || sql.Text != "DELETE FROM t" || sql.Connection != "dwh" || sql.Language != "sql" {
		t.Errorf("sql = %+v", sql)
	}
	if py == nil || py.Field != "script" || py.Text != "run()" || py.Language != "python" {
		t.Errorf("python = %+v", py)
	}
	if lost == nil || lost.Field != "" || lost.Note == "" {
		t.Errorf("unfound = %+v, want no field and a note", lost)
	}
	if build != nil {
		t.Errorf("build step code = %+v, want none", build)
	}
	// Carrying its code does not make a step read: what it writes is still
	// undeclared.
	if v.Steps[0].Effect != StepUnread || !v.Partial {
		t.Errorf("effect = %v, partial = %v", v.Steps[0].Effect, v.Partial)
	}
}

// The payload endpoint may answer with the text or with {"script": text}; each
// is read and recorded as such, and anything else is said rather than guessed.
func TestAPayloadIsReadInEitherShapeAndOtherwiseSaysWhy(t *testing.T) {
	for _, c := range []struct {
		raw, text, from string
	}{
		{`"x = 1"`, "x = 1", ScriptEndpointText},
		{`{"script": "x = 1", "extension": "py"}`, "x = 1", ScriptEndpointObject},
		{`{"code": "x = 1"}`, "", ""},
		{`[1]`, "", ""},
	} {
		text, from, note := readPayload([]byte(c.raw))
		if text != c.text || from != c.from {
			t.Errorf("%s: text %q from %q, want %q from %q", c.raw, text, from, c.text, c.from)
		}
		if (from == "") != (note != "") {
			t.Errorf("%s: note %q, want one exactly when nothing was read", c.raw, note)
		}
	}
}

// A script is replaced in the settings only where one was read there.
func TestSetSettingsScriptWritesOnlyWhereItRead(t *testing.T) {
	with := settingsOf(t, `{"params":{"customScript":{"script":"a","envSelection":{}}}}`)
	if !SetSettingsScript(with, "b") {
		t.Fatal("refused a script that was there")
	}
	if got, _ := settingsScript(with); got != "b" {
		t.Errorf("script = %q", got)
	}
	without := settingsOf(t, `{"params":{"reporters":[]}}`)
	if SetSettingsScript(without, "b") {
		t.Error("wrote a script into settings that had none")
	}
	if _, ok := without["params"].(map[string]any)["customScript"]; ok {
		t.Error("created customScript")
	}
}
