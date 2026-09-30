package dss

import (
	"strings"
	"testing"

	"dku/internal/layout"
)

func mapOf(t *testing.T, defs ...string) *ScenarioMap {
	t.Helper()
	var views []*ScenarioView
	for _, d := range defs {
		views = append(views, ReadScenario(settingsOf(t, d)))
	}
	return MapScenarios(views, layout.Options{})
}

// The two links a scenario declares — running another, and building what
// another watches — are read in both directions, and the dataset between two
// scenarios is a node of its own.
func TestTheMapReadsCallsAndDatasetTriggers(t *testing.T) {
	m := mapOf(t,
		`{"id":"NUIT","name":"Nuit","type":"step_based","active":true,
		  "triggers":[{"type":"temporal","params":{"frequency":"Daily","hour":2,"minute":0}}],
		  "params":{"steps":[
		    {"type":"build_flowitem","params":{"builds":[{"itemId":"scores"}]}},
		    {"type":"run_scenario","params":{"scenarioId":"EXPORT"}},
		    {"type":"run_scenario","params":{"scenarioId":"DISPARU"}}]}}`,
		`{"id":"EXPORT","type":"step_based","active":true,"params":{"steps":[]}}`,
		`{"id":"ALERTE","type":"step_based","active":false,
		  "triggers":[{"type":"ds_modified","params":{"watches":[{"itemId":"scores"},{"itemId":"src"}]}}],
		  "params":{"steps":[]}}`,
		`{"id":"SEUL","type":"step_based","active":true,"params":{"steps":[]}}`,
	)

	nuit := m.Deps["NUIT"]
	if len(nuit.Calls) != 1 || nuit.Calls[0].Scenario != "EXPORT" {
		t.Errorf("calls = %+v", nuit.Calls)
	}
	if strings.Join(nuit.Missing, ",") != "DISPARU" {
		t.Errorf("missing = %v, want the scenario the step runs and the listing lacks", nuit.Missing)
	}
	if len(m.Deps["EXPORT"].CalledBy) != 1 || m.Deps["EXPORT"].CalledBy[0].Scenario != "NUIT" {
		t.Errorf("calledBy = %+v", m.Deps["EXPORT"].CalledBy)
	}
	alerte := m.Deps["ALERTE"]
	if len(alerte.TriggeredBy) != 1 || alerte.TriggeredBy[0].Scenario != "NUIT" || alerte.TriggeredBy[0].Via != "scores" {
		t.Errorf("triggeredBy = %+v", alerte.TriggeredBy)
	}
	// Declared, and switched off: ALERTE is inactive, so the link does not fire.
	if !alerte.TriggeredBy[0].Off {
		t.Error("a trigger on an inactive scenario was drawn as firing")
	}
	if strings.Join(alerte.Sources, ",") != "src" {
		t.Errorf("sources = %v, want the watched dataset nobody builds", alerte.Sources)
	}
	if strings.Join(m.Alone, ",") != "SEUL" {
		t.Errorf("alone = %v", m.Alone)
	}

	byID := map[string]MapNode{}
	for _, n := range m.Nodes {
		byID[n.ID] = n
	}
	for _, id := range []string{"s:NUIT", "s:EXPORT", "s:ALERTE", "d:scores", "d:src", "x:DISPARU"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("node %s missing from the map", id)
		}
	}
	if _, ok := byID["s:SEUL"]; ok {
		t.Error("an unlinked scenario was drawn")
	}
	if n := byID["s:NUIT"]; n.When == "" || n.W == 0 || strings.Join(n.Down, ",") != "d:scores,s:ALERTE,s:EXPORT,x:DISPARU" {
		t.Errorf("NUIT = %+v", n)
	}
	if n := byID["s:ALERTE"]; strings.Join(n.Up, ",") != "d:scores,d:src,s:NUIT" {
		t.Errorf("ALERTE up = %v", n.Up)
	}
	if len(m.Links) != 5 {
		t.Errorf("links = %d, want 5", len(m.Links))
	}
}

// A step in code may run any scenario and declares none: the scenario says so,
// rather than being drawn as calling nothing.
func TestAScenarioWithCodeIsMarkedPartialOnTheMap(t *testing.T) {
	m := mapOf(t,
		`{"id":"A","type":"step_based","active":true,"params":{"steps":[
		  {"type":"custom_python","params":{"script":"x"}},
		  {"type":"run_scenario","params":{"scenarioId":"B"}}]}}`,
		`{"id":"B","type":"step_based","active":true,"params":{"steps":[]}}`,
	)
	if !m.Deps["A"].Partial {
		t.Error("A holds a Python step and is not marked")
	}
	for _, n := range m.Nodes {
		if n.ID == "s:A" && !n.Partial {
			t.Error("node A is not marked partial")
		}
	}
}
