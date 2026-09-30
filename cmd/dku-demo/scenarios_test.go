package main

// The scenarios are read here through the client's own reader rather than
// checked field by field, because what matters about them is not their shape but
// what that shape lets the client say. Three of these assertions are the whole
// reason the set is as varied as it is: a step that builds, a step that builds
// nothing and is known to, and a step nobody can read. A demo that served three
// nightly builds would pass a field-by-field test and exercise one branch.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"dku/internal/config"
	"dku/internal/dss"
)

// demoClient serves the given projects and points the real client at them.
func demoClient(t *testing.T, projects map[string]*project) *dss.Client {
	t.Helper()
	srv := newDSS(projects, true, "", true, nil)
	t.Cleanup(srv.Close)
	c, err := dss.NewWithKey(config.Instance{
		Name: "demo", URL: srv.URL, Role: config.RoleDesign,
	}, "demo")
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	return c
}

func designProjects() map[string]*project {
	projects := map[string]*project{
		"SINISTRES":    syntheticProject(1),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
	}
	for _, p := range projects {
		p.settleSchemas()
		p.freshen()
	}
	linkForeign(projects)
	withScenarios(projects)
	return projects
}

// readAll is every scenario of every project, as the client reads it.
func readAll(t *testing.T, projects map[string]*project) map[string]*dss.ScenarioView {
	t.Helper()
	c := demoClient(t, projects)
	ctx := context.Background()
	out := map[string]*dss.ScenarioView{}
	for key := range projects {
		listing, err := c.ListScenarios(ctx, key)
		if err != nil {
			t.Fatalf("listing %s: %v", key, err)
		}
		for _, s := range listing {
			def, err := c.ScenarioDef(ctx, key, s.ID)
			if err != nil {
				t.Fatalf("%s/%s: %v", key, s.ID, err)
			}
			view := dss.ReadScenario(def.Settings)
			t.Logf("%s/%s actif=%v partiel=%v construit=%v", key, view.ID, view.Active, view.Partial, view.Builds)
			for _, step := range view.Steps {
				t.Logf("    %-14s %-16s actif=%v %s %s", step.Effect, step.Type, step.Enabled, step.Summary, step.Reason)
			}
			for _, trig := range view.Triggers {
				t.Logf("    déclencheur %-18s %s %s", trig.Type, trig.Summary, trig.Reason)
			}
			out[key+"/"+s.ID] = view
		}
	}
	return out
}

func TestTheDemoReachesAllThreeReadingsOfAStep(t *testing.T) {
	views := readAll(t, designProjects())

	seen := map[dss.StepEffect]bool{}
	for _, v := range views {
		for _, step := range v.Steps {
			seen[step.Effect] = true
			// An unread step says why, and a read one has nothing to say: the
			// two are told apart by that alone.
			if (step.Effect == dss.StepUnread) != (step.Reason != "") {
				t.Errorf("%s / %s : effet %q, raison %q", v.ID, step.Name, step.Effect, step.Reason)
			}
		}
	}
	for _, effect := range []dss.StepEffect{dss.StepBuilds, dss.StepNoBuild, dss.StepUnread} {
		if !seen[effect] {
			t.Errorf("aucune étape %q servie : cette branche de la lecture n'est jamais regardée", effect)
		}
	}
}

// Every object a step names has to be in the flow that same instance serves.
// The flows are generated — and repeated by -scale — so a step spelling a name
// outright is a step that builds nothing the day somebody runs the demo bigger.
func TestEveryStepBuildsSomethingTheFlowHolds(t *testing.T) {
	for _, scale := range []int{1, 2} {
		projects := map[string]*project{
			"SINISTRES":    syntheticProject(scale),
			"TARIFICATION": tarificationProject(),
			"RISQUE":       risqueProject(),
		}
		for _, p := range projects {
			p.settleSchemas()
		}
		linkForeign(projects)
		withScenarios(projects)

		for key, p := range projects {
			for _, id := range p.scenarioOrder {
				v := dss.ReadScenario(p.scenarios[id].settings)
				for _, step := range v.Steps {
					if step.Effect == dss.StepBuilds && len(step.Builds) == 0 {
						t.Errorf("scale %d : %s/%s, étape %q ne nomme rien", scale, key, id, step.Name)
					}
					for _, ref := range step.Builds {
						if _, held := p.nodes[ref]; !held {
							t.Errorf("scale %d : %s/%s construit %q, absent du flow", scale, key, id, ref)
						}
					}
				}
			}
		}
	}
}

// The three shapes the set exists for, each named: the one that reads whole, the
// one a python step makes partial, and the one that is nothing but a script.
func TestTheSetHoldsTheThreeShapesOfScenario(t *testing.T) {
	views := readAll(t, designProjects())

	nightly := views["SINISTRES/BUILD_NOCTURNE"]
	if nightly == nil || nightly.Partial {
		t.Fatalf("build nocturne = %+v, attendait une lecture complète", nightly)
	}
	if len(nightly.Builds) != 4 {
		t.Errorf("construit %v, attendait les quatre objets des étapes actives", nightly.Builds)
	}
	// The step that is switched off is in the list and out of the count.
	off := 0
	for _, step := range nightly.Steps {
		if !step.Enabled {
			off++
		}
	}
	if off != 1 {
		t.Errorf("%d étape(s) désactivée(s), attendait 1", off)
	}

	scoring := views["TARIFICATION/SCORING_TARIFS"]
	if scoring == nil || !scoring.Partial {
		t.Fatalf("scoring = %+v, attendait une couverture partielle", scoring)
	}

	derive := views["TARIFICATION/ALERTE_DERIVE"]
	if derive == nil || !derive.Partial || derive.Note == "" {
		t.Fatalf("alerte dérive = %+v, attendait un scénario en code, noté comme illisible", derive)
	}
	if len(derive.Builds) != 0 {
		t.Errorf("construit %v : un scénario en code ne déclare rien", derive.Builds)
	}

	// The chain, read from the step that runs it.
	refresh := views["SINISTRES/REFRESH_SINISTRES"]
	if refresh == nil {
		t.Fatal("rafraîchissement absent")
	}
	chained := ""
	for _, step := range refresh.Steps {
		if len(step.Scenarios) > 0 {
			chained = step.Scenarios[0]
		}
	}
	if chained != "EXPORT_HEBDO" {
		t.Errorf("enchaîne %q, attendait EXPORT_HEBDO", chained)
	}
	if views["SINISTRES/"+chained].Active {
		t.Error("le scénario enchaîné devait être celui qui est éteint")
	}
	// Deux déclencheurs, et les deux comportements qui comptent. Le mensuel est
	// une forme qu'une vraie instance rend, et elle se met en mots. Le second
	// est d'un type que ce client n'a jamais vu : il revient nommé, avec sa
	// période explicitement non lue, plutôt qu'avec une heure inventée.
	monthly := views["RISQUE/BALE_MENSUEL"]
	if monthly == nil || len(monthly.Triggers) != 2 {
		t.Fatalf("bâle mensuel = %+v, attendait deux déclencheurs", monthly)
	}
	if monthly.Triggers[0].Reason != "" || !strings.Contains(monthly.Triggers[0].Summary, "première semaine") {
		t.Errorf("mensuel = %+v, attendait une période lue", monthly.Triggers[0])
	}
	unread := monthly.Triggers[1]
	if unread.Reason == "" {
		t.Errorf("déclencheur inconnu = %+v, attendait sa période dite non lue", unread)
	}
	if strings.Contains(unread.Summary, "h0") {
		t.Errorf("déclencheur inconnu = %q, attendait aucune heure inventée", unread.Summary)
	}
}

// A save has to change what the next read returns, and to keep everything it was
// not asked to change — the fields DSS carries and this client does not know are
// exactly what a demo that rebuilt the settings would lose.
func TestSavingAScenarioReallyChangesIt(t *testing.T) {
	c := demoClient(t, designProjects())
	ctx := context.Background()

	def, err := c.ScenarioDef(ctx, "SINISTRES", "BUILD_NOCTURNE")
	if err != nil {
		t.Fatalf("lecture : %v", err)
	}
	def.Settings["active"] = false
	if err := c.SaveScenario(ctx, "SINISTRES", "BUILD_NOCTURNE", def.Settings); err != nil {
		t.Fatalf("écriture : %v", err)
	}

	again, err := c.ScenarioDef(ctx, "SINISTRES", "BUILD_NOCTURNE")
	if err != nil {
		t.Fatalf("relecture : %v", err)
	}
	if dss.ReadScenario(again.Settings).Active {
		t.Error("le scénario est toujours actif après avoir été éteint")
	}
	if _, held := again.Settings["versionTag"]; !held {
		t.Error("versionTag perdu : la sauvegarde doit rendre ce qu'elle a reçu")
	}
	// And the listing agrees with the settings, because it is read from them.
	listing, err := c.ListScenarios(ctx, "SINISTRES")
	if err != nil {
		t.Fatalf("listing : %v", err)
	}
	for _, s := range listing {
		if s.ID == "BUILD_NOCTURNE" && s.Active {
			t.Error("le listing dit encore actif ce que les réglages disent éteint")
		}
	}
}

// A script-bodied scenario has a payload endpoint and a step-based one has none,
// which is what tells "this scenario has no script" apart from "its script could
// not be read".
func TestOnlyAScriptScenarioHasAPayload(t *testing.T) {
	c := demoClient(t, designProjects())
	ctx := context.Background()

	script, err := c.ScenarioDef(ctx, "TARIFICATION", "ALERTE_DERIVE")
	if err != nil {
		t.Fatalf("lecture : %v", err)
	}
	if !script.PayloadRead || !strings.Contains(script.Payload, "build_dataset") {
		t.Fatalf("payload = %q, lu = %v", script.Payload, script.PayloadRead)
	}
	if script.PayloadFrom != dss.ScriptEndpointObject {
		t.Errorf("lu depuis %q, attendu l'objet de l'endpoint payload", script.PayloadFrom)
	}
	if err := c.SaveScenarioPayload(ctx, "TARIFICATION", "ALERTE_DERIVE", "print('remplacé')", script.PayloadFrom); err != nil {
		t.Fatalf("écriture : %v", err)
	}
	again, _ := c.ScenarioDef(ctx, "TARIFICATION", "ALERTE_DERIVE")
	if again.Payload != "print('remplacé')" {
		t.Errorf("payload = %q après sauvegarde", again.Payload)
	}

	steps, err := c.ScenarioDef(ctx, "SINISTRES", "BUILD_NOCTURNE")
	if err != nil {
		t.Fatalf("lecture : %v", err)
	}
	if steps.PayloadRead {
		t.Error("un scénario à étapes ne devrait pas avoir de payload")
	}
}

// The deployed instance has to differ in ways worth looking at, and each of them
// is a different kind of difference: a flag, a schedule, a step, a whole
// scenario.
func TestTheDeployedInstanceDriftsWhereItMatters(t *testing.T) {
	design := designProjects()
	prod := driftedProjects(1)
	linkForeign(prod)

	dev := dss.ReadScenario(design["SINISTRES"].scenarios["BUILD_NOCTURNE"].settings)
	dep := dss.ReadScenario(prod["SINISTRES"].scenarios["BUILD_NOCTURNE"].settings)
	if !dev.Active || dep.Active {
		t.Errorf("build nocturne : dev actif=%v, prod actif=%v", dev.Active, dep.Active)
	}

	devHour := dss.ReadScenario(design["TARIFICATION"].scenarios["ALERTE_DERIVE"].settings).Triggers[0].Summary
	depHour := dss.ReadScenario(prod["TARIFICATION"].scenarios["ALERTE_DERIVE"].settings).Triggers[0].Summary
	if devHour == depHour {
		t.Errorf("alerte dérive : même heure des deux côtés (%q)", devHour)
	}

	devSteps := len(dss.ReadScenario(design["RISQUE"].scenarios["BALE_MENSUEL"].settings).Steps)
	depSteps := len(dss.ReadScenario(prod["RISQUE"].scenarios["BALE_MENSUEL"].settings).Steps)
	if depSteps != devSteps+1 {
		t.Errorf("bâle mensuel : %d étapes sur dev, %d sur prod", devSteps, depSteps)
	}

	if _, held := prod["RISQUE"].scenarios["CONTROLES_QUOTIDIENS"]; held {
		t.Error("les contrôles quotidiens ne devaient exister que sur dev")
	}
}

// A run history has to look like one: runs in a readable order, durations that
// are not all the same, outcomes that are not all SUCCESS, and one scenario whose
// *last* run failed — a panel where everything went well says nothing about the
// view that exists to find the night it did not.
func TestTheRunHistoryHasSomethingToShow(t *testing.T) {
	projects := designProjects()
	srv := newDSS(projects, true, "", true, nil)
	defer srv.Close()

	runsOf := func(key, id string) []map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/projects/" + key + "/scenarios/" + id + "/get-last-runs/")
		if err != nil {
			t.Fatalf("%s/%s : %v", key, id, err)
		}
		defer resp.Body.Close()
		var runs []map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&runs); err != nil {
			t.Fatalf("%s/%s : %v", key, id, err)
		}
		return runs
	}

	outcomes := map[string]int{}
	for key, p := range projects {
		for _, id := range p.scenarioOrder {
			runs := runsOf(key, id)
			if len(runs) != scenarioRunCount {
				t.Fatalf("%s/%s : %d exécutions", key, id, len(runs))
			}
			previous := float64(0)
			for i, run := range runs {
				start, _ := run["start"].(float64)
				end, _ := run["end"].(float64)
				if end <= start {
					t.Errorf("%s/%s : exécution de durée nulle", key, id)
				}
				if i > 0 && start >= previous {
					t.Errorf("%s/%s : exécutions hors ordre, la plus récente d'abord", key, id)
				}
				previous = start
				result, _ := run["result"].(map[string]any)
				outcome, _ := result["outcome"].(string)
				outcomes[outcome]++
			}
		}
	}
	for _, outcome := range []string{"SUCCESS", "FAILED", "WARNING"} {
		if outcomes[outcome] == 0 {
			t.Errorf("aucune exécution %q servie", outcome)
		}
	}

	last, _ := runsOf("SINISTRES", "EXPORT_HEBDO")[0]["result"].(map[string]any)
	if last["outcome"] != "FAILED" {
		t.Errorf("dernière exécution de l'export hebdomadaire = %v, attendait un échec", last["outcome"])
	}
}

// The other place a script lives: in the settings. Found there without asking
// the payload endpoint, which answers nothing for this scenario.
func TestAScriptInTheSettingsIsReadFromThem(t *testing.T) {
	c := demoClient(t, designProjects())
	def, err := c.ScenarioDef(context.Background(), "RISQUE", "RECALCUL_RATIOS")
	if err != nil {
		t.Fatalf("lecture : %v", err)
	}
	if !def.PayloadRead || def.PayloadFrom != dss.ScriptInSettings || !strings.Contains(def.Payload, "ratio_solvabilite") {
		t.Fatalf("script = %q, lu = %v, depuis %q", def.Payload, def.PayloadRead, def.PayloadFrom)
	}
}
