package ui

import (
	"encoding/json"
	"reflect"
	"testing"
)

func defOf(t *testing.T, payload string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(payload), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// The point of reaching into the map rather than rebuilding it: everything this
// client has never heard of goes back exactly as DSS sent it. A save that
// dropped these would be the silent data loss the round-trip rule exists for.
func TestAChangeLeavesEverythingElseUntouched(t *testing.T) {
	const payload = `{
      "id": "NUIT", "active": false, "type": "step_based",
      "aFieldThisVersionInvented": {"nested": [1, 2, {"deep": true}]},
      "params": {"steps": [{"type": "build_flowitem", "enabled": true}],
                 "reporters": [{"type": "mail", "recipients": ["x@y.z"]}]}
    }`
	settings := defOf(t, payload)
	before := defOf(t, payload)

	yes := true
	changed, err := applyScenarioChange(settings, scenarioUpdate{Active: &yes})
	if err != nil || !changed {
		t.Fatalf("applyScenarioChange = %v, %v; want a change", changed, err)
	}

	if settings["active"] != true {
		t.Errorf("active = %v, want true", settings["active"])
	}
	// Everything but the one field is byte-for-byte what came in.
	delete(settings, "active")
	delete(before, "active")
	if !reflect.DeepEqual(settings, before) {
		t.Errorf("the rest of the definition changed:\n got %#v\nwant %#v", settings, before)
	}
}

// Asking for a change that is already the state is not a change: writing it
// anyway puts a new version of the scenario in the project's history for a
// click that did nothing.
func TestSettingActiveToWhatItAlreadyIsWritesNothing(t *testing.T) {
	settings := defOf(t, `{"id":"S","active":true}`)
	yes := true
	changed, err := applyScenarioChange(settings, scenarioUpdate{Active: &yes})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if changed {
		t.Error("want no write when nothing differs")
	}
}

// Both spellings are kept in step: leaving a stale "disabled" beside a fresh
// "enabled" makes the result depend on which one the instance reads first.
func TestTogglingAStepKeepsBothSpellingsInStep(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"build_flowitem","enabled":true,"disabled":false}]}}`)
	changed, err := applyScenarioChange(settings, scenarioUpdate{Step: &stepToggle{Index: 1}})
	if err != nil || !changed {
		t.Fatalf("= %v, %v", changed, err)
	}
	steps, _ := stepsOf(settings)
	if steps[0]["enabled"] != false || steps[0]["disabled"] != true {
		t.Errorf("step = %#v, want both spellings agreeing that it is off", steps[0])
	}
}

func TestAStepOutOfRangeIsRefused(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[{"type":"build_flowitem"}]}}`)
	if _, err := applyScenarioChange(settings, scenarioUpdate{Step: &stepToggle{Index: 4}}); err == nil {
		t.Error("want a refusal naming the count, not a silent no-op")
	}
}

// A trigger whose shape was never read cannot have an hour written into it:
// that is how a trigger of a kind this client does not know gets quietly
// rewritten into one it does.
func TestATriggerWithNoReadableShapeRefusesTheChange(t *testing.T) {
	settings := defOf(t, `{"id":"S","triggers":[{"type":"custom_python"}]}`)
	_, err := applyScenarioChange(settings, scenarioUpdate{Trigger: &triggerTime{Index: 1, Hour: 3}})
	if err == nil {
		t.Fatal("want a refusal rather than a params map invented for it")
	}
	if _, ok := settings["triggers"].([]any)[0].(map[string]any)["params"]; ok {
		t.Error("the refusal must not have left a params map behind")
	}
}

func TestATriggerHourIsWrittenWhereItWasRead(t *testing.T) {
	settings := defOf(t, `{"id":"S","triggers":[
      {"type":"temporal","params":{"repeatFrequencyUnit":"DAILY","hour":2,"minute":0,"kept":"yes"}}]}`)
	changed, err := applyScenarioChange(settings, scenarioUpdate{Trigger: &triggerTime{Index: 1, Hour: 4, Minute: 30}})
	if err != nil || !changed {
		t.Fatalf("= %v, %v", changed, err)
	}
	params := settings["triggers"].([]any)[0].(map[string]any)["params"].(map[string]any)
	if params["hour"] != 4 || params["minute"] != 30 {
		t.Errorf("params = %#v, want 04:30", params)
	}
	if params["kept"] != "yes" || params["repeatFrequencyUnit"] != "DAILY" {
		t.Errorf("params = %#v, want the rest of the trigger untouched", params)
	}
}

func TestAnEmptyUpdateIsRefused(t *testing.T) {
	settings := defOf(t, `{"id":"S"}`)
	if _, err := applyScenarioChange(settings, scenarioUpdate{}); err == nil {
		t.Error("want a refusal rather than a save of nothing")
	}
}

// Sur une vraie instance, une étape ne porte pas d'état activé/désactivé. Y en
// écrire un serait écrire un champ que l'instance ne lit pas : l'interrupteur
// aurait l'air de marcher et ne ferait rien.
func TestTogglingAStepWithNoSuchFieldIsRefused(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"build_flowitem","id":"build_x","params":{"builds":[{"itemId":"x"}]}}]}}`)
	_, err := applyScenarioChange(settings, scenarioUpdate{Step: &stepToggle{Index: 1}})
	if err == nil {
		t.Fatal("want a refusal rather than a field invented for it")
	}
	steps, _ := stepsOf(settings)
	if _, ok := steps[0]["enabled"]; ok {
		t.Error("the refusal must not have left an enabled field behind")
	}
}
