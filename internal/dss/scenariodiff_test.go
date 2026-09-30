package dss

import (
	"fmt"
	"strings"
	"testing"
)

const purgeScenario = `{
  "id": "BALE", "name": "Bâle", "type": "step_based", "active": true,
  "versionTag": {"versionNumber": %d},
  "triggers": [
    {"id": "t1", "name": "Mensuel", "type": "temporal", "active": true,
     "params": {"frequency": "Monthly", "hour": 3, "minute": 0}}
  ],
  "params": {"reporters": [], "steps": [
    {"id": "s1", "type": "build_flowitem", "name": "RWA",
     "params": {"jobType": "RECURSIVE_BUILD", "builds": [{"type": "DATASET", "itemId": "rwa"}]}},
    {"id": "s2", "type": "exec_sql", "name": "Purge",
     "params": {"connection": "dwh", "sql": "DELETE FROM tmp\nWHERE d < current_date - %d"}}
  ]}
}`

func purgeDef(t *testing.T, version, days int) *ScenarioDefinition {
	t.Helper()
	return &ScenarioDefinition{Settings: settingsOf(t, fmt.Sprintf(purgeScenario, version, days))}
}

// The case the whole drill-down exists for: two SQL steps that read the same in
// words — "Exécute du SQL" on both sides — and differ in their query.
func TestAStepThatReadsTheSameAndIsNotSaysWhichFieldMoved(t *testing.T) {
	d := DiffScenarios("BALE", purgeDef(t, 3, 90), purgeDef(t, 3, 30), "prod", DiffOptions{})

	if d.Identical {
		t.Fatal("two purges with different retention are not identical")
	}
	if len(d.Steps) != 2 || d.Steps[0].Kind != " " || d.Steps[1].Kind != "~" {
		t.Fatalf("steps = %+v, want the build kept and the purge changed", d.Steps)
	}
	f := d.Steps[1].Fields
	if len(f) != 1 || f[0].Path != "params.sql" {
		t.Fatalf("fields = %+v, want params.sql alone", f)
	}
	// A query is text of several lines, and is read the way code is.
	var added, removed int
	for _, l := range f[0].Lines {
		switch l.Kind {
		case "+":
			added++
		case "-":
			removed++
		}
	}
	if added != 1 || removed != 1 {
		t.Errorf("lines = %+v, want the one line that moved, once each way", f[0].Lines)
	}
}

// The history each instance keeps of its own copy differs by construction, and
// is named as left out rather than reported or silently dropped.
func TestTheVersionNumberIsNotADifferenceButIsSaidToBeLeftOut(t *testing.T) {
	d := DiffScenarios("BALE", purgeDef(t, 3, 90), purgeDef(t, 7, 90), "prod", DiffOptions{})
	if !d.Identical {
		t.Fatalf("diff = %+v, want identical", d)
	}
	if strings.Join(d.Ignored, ",") != "versionTag" {
		t.Errorf("ignored = %v, want versionTag named", d.Ignored)
	}
	if got := d.Summary("dev", "prod"); got != "dev → prod · identiques" {
		t.Errorf("summary = %q", got)
	}
}

// A step inserted in the middle is one step added, not every step after it
// changed: steps are aligned, not compared by position.
func TestAStepInsertedIsOneStepAdded(t *testing.T) {
	a := purgeDef(t, 3, 90)
	b := purgeDef(t, 3, 90)
	steps := a.Settings["params"].(map[string]any)["steps"].([]any)
	extra := map[string]any{"id": "s9", "type": "send_report", "name": "Rapport"}
	a.Settings["params"].(map[string]any)["steps"] = []any{steps[0], extra, steps[1]}

	d := DiffScenarios("BALE", a, b, "prod", DiffOptions{})
	kinds := ""
	for _, p := range d.Steps {
		kinds += p.Kind
	}
	if kinds != " + " {
		t.Fatalf("kinds = %q, want %q", kinds, " + ")
	}
	if d.Steps[1].Here == nil || d.Steps[1].Here.Index != 2 || d.Steps[1].There != nil {
		t.Errorf("added step = %+v, want step 2 here and nothing there", d.Steps[1])
	}
	if got := d.Summary("dev", "prod"); !strings.Contains(got, "1 étape de plus ici") {
		t.Errorf("summary = %q", got)
	}
}

// A field this client has never heard of still differs, under its own path —
// the raw settings are compared, not the reading of them.
func TestAnUnknownSettingIsComparedUnderItsPath(t *testing.T) {
	a := purgeDef(t, 3, 90)
	b := purgeDef(t, 3, 90)
	b.Settings["runAsUser"] = "svc_prod"
	b.Settings["params"].(map[string]any)["reporters"] = []any{map[string]any{"channel": "mail"}}

	d := DiffScenarios("BALE", a, b, "prod", DiffOptions{})
	paths := []string{}
	for _, f := range d.Settings {
		paths = append(paths, f.Kind+f.Path)
	}
	// An empty list against a list of objects is two paths — the empty one
	// here, the entry there — which is what they are in the JSON.
	if strings.Join(paths, ",") != "+params.reporters,-params.reporters[0].channel,-runAsUser" {
		t.Errorf("settings = %v", paths)
	}
}

// "We could not look" is not "it matches": a script unread on one side leaves
// the scenario not identical, and says where it stopped.
func TestAScriptUnreadOnOneSideIsNeverIdentical(t *testing.T) {
	settings := `{"id": "ALERTE", "type": "custom_python", "active": true, "params": {}}`
	a := &ScenarioDefinition{Settings: settingsOf(t, settings), Payload: "x = 1", PayloadRead: true}
	b := &ScenarioDefinition{Settings: settingsOf(t, settings)}

	d := DiffScenarios("ALERTE", a, b, "prod", DiffOptions{})
	if d.Identical || d.Script == nil || !strings.Contains(d.Script.Note, "prod") {
		t.Fatalf("diff = %+v, script = %+v", d, d.Script)
	}

	b.Payload, b.PayloadRead = "x = 2", true
	d = DiffScenarios("ALERTE", a, b, "prod", DiffOptions{})
	if d.Identical || len(d.Script.Lines) != 2 {
		t.Errorf("script = %+v, want one line each way", d.Script)
	}
}

// The flow comparison carries what its words cannot: the purge that reads
// "Exécute du SQL" on both sides becomes a reason naming its step and field.
func TestTheFlowComparisonNamesADifferenceItsWordsCannotSee(t *testing.T) {
	a := scenarioState("BALE", ReadScenario(purgeDef(t, 3, 90).Settings))
	a.scenario = purgeDef(t, 3, 90)
	b := scenarioState("BALE", ReadScenario(purgeDef(t, 3, 30).Settings))
	b.scenario = purgeDef(t, 3, 30)

	reasons := compare(a, b, "prod", DiffOptions{})
	if len(reasons) != 1 || reasons[0] != "étape 2 « Purge » : params.sql diffère" {
		t.Errorf("reasons = %q", reasons)
	}
}

// The user a scenario runs as differs between design and automation by policy,
// and a setting leaves it out. Left out is still said: the verdict of
// "identiques" names the field it did not look at. And runAsync, which starts
// with the same letters, is not who a scenario runs as.
func TestRunAsIsWaivedOnlyWhenAskedAndThenNamed(t *testing.T) {
	a := purgeDef(t, 3, 90)
	b := purgeDef(t, 3, 90)
	a.Settings["runAsUser"] = "meplenier"
	b.Settings["runAsUser"] = "svc_prod"
	b.Settings["runAsync"] = true

	d := DiffScenarios("BALE", a, b, "prod", DiffOptions{})
	if d.Identical || len(d.Settings) != 2 || len(d.Waived) != 0 {
		t.Fatalf("without the setting: settings = %+v, waived = %v", d.Settings, d.Waived)
	}

	d = DiffScenarios("BALE", a, b, "prod", DiffOptions{IgnoreRunAs: true})
	if len(d.Settings) != 1 || d.Settings[0].Path != "runAsync" {
		t.Fatalf("with the setting: settings = %+v, want runAsync alone", d.Settings)
	}
	if strings.Join(d.Waived, ",") != "runAsUser" {
		t.Errorf("waived = %v, want runAsUser named", d.Waived)
	}

	delete(b.Settings, "runAsync")
	if d = DiffScenarios("BALE", a, b, "prod", DiffOptions{IgnoreRunAs: true}); !d.Identical {
		t.Errorf("diff = %+v, want identical once run-as is set aside", d)
	}
}

// A script the settings carry is compared once, as a script: not a second time
// as a settings field holding one long string.
func TestAScriptInTheSettingsIsComparedAsAScriptOnly(t *testing.T) {
	def := func(script string) *ScenarioDefinition {
		s := settingsOf(t, `{"id":"R","type":"custom_python","active":true,
		  "params":{"customScript":{"script":"","envSelection":{"envMode":"INHERIT"}}}}`)
		SetSettingsScript(s, script)
		return &ScenarioDefinition{Settings: s, Payload: script, PayloadRead: true, PayloadFrom: ScriptInSettings}
	}
	d := DiffScenarios("R", def("a\nb"), def("a\nc"), "prod", DiffOptions{})
	if len(d.Settings) != 0 {
		t.Errorf("settings = %+v, want the script left to the script comparison", d.Settings)
	}
	if d.Identical || d.Script == nil || len(d.Script.Lines) != 3 {
		t.Errorf("script = %+v", d.Script)
	}
}
