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

const buildStepDef = `{"id":"S","params":{"steps":[
  {"type":"build_flowitem","id":"build_1","name":"Step #1","maxRetriesOnFail":0,
   "runConditionType":"RUN_IF_STATUS_MATCH",
   "params":{"jobType":"RECURSIVE_BUILD","refreshHiveMetastore":true,
             "builds":[{"itemId":"clients","partitionsSpec":"","type":"DATASET"}]}},
  {"type":"send_report","id":"report","params":{}}
]}}`

// Ajouter un objet copie la forme d'un item déjà là plutôt que d'en écrire un :
// un item porte plus que le nom — la spec de partition, et ce que cette version
// de DSS y ajoute — et une copie les garde.
func TestAddingAnObjectCopiesTheShapeOfOneAlreadyThere(t *testing.T) {
	settings := defOf(t, buildStepDef)
	changed, err := applyScenarioChange(settings, scenarioUpdate{
		Objects: &stepObjects{Index: 1, Add: "contrats", Kind: "DATASET"},
	})
	if err != nil || !changed {
		t.Fatalf("= %v, %v", changed, err)
	}
	steps, _ := stepsOf(settings)
	builds := steps[0]["params"].(map[string]any)["builds"].([]any)
	if len(builds) != 2 {
		t.Fatalf("builds = %v, want two", builds)
	}
	added := builds[1].(map[string]any)
	if added["itemId"] != "contrats" || added["type"] != "DATASET" {
		t.Errorf("added = %#v", added)
	}
	if _, ok := added["partitionsSpec"]; !ok {
		t.Error("la forme du modèle n'a pas été copiée : partitionsSpec manque")
	}
	// Et le modèle n'a pas bougé.
	if builds[0].(map[string]any)["itemId"] != "clients" {
		t.Error("l'ajout a modifié l'item qui lui servait de modèle")
	}
}

// Un objet d'un autre projet s'écrit en deux moitiés, comme DSS l'attend.
func TestAddingACrossProjectObjectSplitsTheRef(t *testing.T) {
	settings := defOf(t, buildStepDef)
	applyScenarioChange(settings, scenarioUpdate{
		Objects: &stepObjects{Index: 1, Add: "AUTRE.table", Kind: "DATASET"},
	})
	steps, _ := stepsOf(settings)
	builds := steps[0]["params"].(map[string]any)["builds"].([]any)
	added := builds[len(builds)-1].(map[string]any)
	if added["projectKey"] != "AUTRE" || added["itemId"] != "table" {
		t.Errorf("added = %#v, want the two halves", added)
	}
}

// Sans rien à copier, on refuse — la même règle que créer un scénario sans
// modèle.
func TestAddingToAStepThatBuildsNothingRefuses(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"build_flowitem","params":{"jobType":"RECURSIVE_BUILD"}}]}}`)
	_, err := applyScenarioChange(settings, scenarioUpdate{
		Objects: &stepObjects{Index: 1, Add: "clients", Kind: "DATASET"},
	})
	if err == nil {
		t.Fatal("want a refusal rather than an item written from nothing")
	}
}

func TestDroppingAnObjectLeavesTheOthers(t *testing.T) {
	settings := defOf(t, buildStepDef)
	applyScenarioChange(settings, scenarioUpdate{Objects: &stepObjects{Index: 1, Add: "contrats"}})
	changed, err := applyScenarioChange(settings, scenarioUpdate{Objects: &stepObjects{Index: 1, Drop: "clients"}})
	if err != nil || !changed {
		t.Fatalf("= %v, %v", changed, err)
	}
	steps, _ := stepsOf(settings)
	builds := steps[0]["params"].(map[string]any)["builds"].([]any)
	if len(builds) != 1 || builds[0].(map[string]any)["itemId"] != "contrats" {
		t.Errorf("builds = %v, want contrats alone", builds)
	}
}

// Le mode s'écrit là où l'instance l'a mis. Écrire les deux orthographes
// laisserait un scénario portant deux modes, et lequel gagne serait l'affaire de
// DSS plutôt que celle de l'utilisateur.
func TestTheModeIsWrittenWhereItWasRead(t *testing.T) {
	settings := defOf(t, buildStepDef)
	applyScenarioChange(settings, scenarioUpdate{
		Mode: &stepMode{Index: 1, Mode: "RECURSIVE_FORCED_BUILD"},
	})
	steps, _ := stepsOf(settings)
	params := steps[0]["params"].(map[string]any)
	if params["jobType"] != "RECURSIVE_FORCED_BUILD" {
		t.Errorf("jobType = %v", params["jobType"])
	}
	if _, ok := params["buildMode"]; ok {
		t.Error("une seconde orthographe a été introduite")
	}
	if params["refreshHiveMetastore"] != true {
		t.Error("le reste des paramètres a bougé")
	}
}

// Dupliquer une étape la copie entière — c'est le seul moyen d'en ajouter une
// sans écrire une charge utile que personne n'a vue DSS accepter — et lui donne
// une identité propre.
func TestDuplicatingAStepKeepsItsShapeAndChangesItsIdentity(t *testing.T) {
	settings := defOf(t, buildStepDef)
	changed, err := applyScenarioChange(settings, scenarioUpdate{Copy: &stepRef{Index: 1}})
	if err != nil || !changed {
		t.Fatalf("= %v, %v", changed, err)
	}
	steps, _ := stepsOf(settings)
	if len(steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(steps))
	}
	clone := steps[1]
	if clone["id"] == steps[0]["id"] {
		t.Error("la copie a gardé l'identifiant de son modèle")
	}
	if clone["runConditionType"] != "RUN_IF_STATUS_MATCH" {
		t.Error("la copie a perdu un champ que ce client ne lit pas")
	}
	// Et modifier la copie ne touche pas l'original.
	clone["params"].(map[string]any)["jobType"] = "AUTRE"
	if steps[0]["params"].(map[string]any)["jobType"] != "RECURSIVE_BUILD" {
		t.Error("la copie partage ses paramètres avec son modèle")
	}
}

func TestMovingAStepReordersThem(t *testing.T) {
	settings := defOf(t, buildStepDef)
	applyScenarioChange(settings, scenarioUpdate{Move: &stepMove{Index: 1, To: 2}})
	steps, _ := stepsOf(settings)
	if steps[0]["type"] != "send_report" || steps[1]["type"] != "build_flowitem" {
		t.Errorf("order = %v/%v", steps[0]["type"], steps[1]["type"])
	}
}

func TestRemovingAStepLeavesTheOthers(t *testing.T) {
	settings := defOf(t, buildStepDef)
	applyScenarioChange(settings, scenarioUpdate{Remove: &stepRef{Index: 1}})
	steps, _ := stepsOf(settings)
	if len(steps) != 1 || steps[0]["type"] != "send_report" {
		t.Errorf("steps = %v", steps)
	}
}

// Une étape dont les paramètres n'ont pas été lus n'en reçoit pas : créer la
// carte pour écrire dedans serait inventer la moitié de l'étape qui compte.
func TestAStepWithNoReadableParamsRefusesTheChange(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[{"type":"build_flowitem"}]}}`)
	_, err := applyScenarioChange(settings, scenarioUpdate{Mode: &stepMode{Index: 1, Mode: "RECURSIVE_BUILD"}})
	if err == nil {
		t.Fatal("want a refusal")
	}
	steps, _ := stepsOf(settings)
	if _, ok := steps[0]["params"]; ok {
		t.Error("le refus a laissé une carte de paramètres derrière lui")
	}
}

// A code step's query is written where the read found it, and everything else
// in the step — the connection, the fields this client has never heard of —
// goes back as it came.
func TestACodeStepIsWrittenWhereItsCodeWasRead(t *testing.T) {
	const payload = `{"id":"S","params":{"steps":[
      {"type":"build_flowitem","params":{"builds":[]}},
      {"type":"exec_sql","name":"Purge","params":{"connection":"dwh","sql":"DELETE FROM t","extraConf":[1]}}]}}`
	settings := defOf(t, payload)
	was := "DELETE FROM t"
	changed, err := applyScenarioChange(settings, scenarioUpdate{Code: &stepCode{Index: 2, Text: "DELETE FROM u", Was: &was}})
	if err != nil || !changed {
		t.Fatalf("= %v, %v; want a change", changed, err)
	}
	steps, _ := stepsOf(settings)
	params := steps[1]["params"].(map[string]any)
	want := defOf(t, payload)
	wantParams := want["params"].(map[string]any)["steps"].([]any)[1].(map[string]any)["params"].(map[string]any)
	wantParams["sql"] = "DELETE FROM u"
	if !reflect.DeepEqual(params, wantParams) {
		t.Errorf("params = %#v, want %#v", params, wantParams)
	}

	// The same text again is not a save.
	if changed, err := applyScenarioChange(settings, scenarioUpdate{Code: &stepCode{Index: 2, Text: "DELETE FROM u"}}); err != nil || changed {
		t.Errorf("same text = %v, %v; want nothing written", changed, err)
	}
}

// Somebody changed the query in DSS since the editor opened: the keystroke here
// does not get to overwrite it.
func TestACodeEditMadeAgainstAnOlderTextIsRefusedAsStale(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"custom_python","params":{"script":"x = 2"}}]}}`)
	was := "x = 1"
	_, err := applyScenarioChange(settings, scenarioUpdate{Code: &stepCode{Index: 1, Text: "x = 3", Was: &was}})
	if _, ok := err.(errStale); !ok {
		t.Fatalf("err = %v, want a stale refusal", err)
	}
	steps, _ := stepsOf(settings)
	if steps[0]["params"].(map[string]any)["script"] != "x = 2" {
		t.Error("the text DSS holds was replaced anyway")
	}
}

// A code step whose text is not where this client looks is not given one: a
// key written in would be a save the instance never reads. And a step that is
// not code has no code to replace.
func TestCodeIsNeverWrittenUnderAKeyThatWasNotRead(t *testing.T) {
	settings := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"exec_sql","params":{"query":"SELECT 1"}},
      {"type":"build_flowitem","params":{"builds":[]}}]}}`)
	before := defOf(t, `{"id":"S","params":{"steps":[
      {"type":"exec_sql","params":{"query":"SELECT 1"}},
      {"type":"build_flowitem","params":{"builds":[]}}]}}`)
	for _, i := range []int{1, 2} {
		if _, err := applyScenarioChange(settings, scenarioUpdate{Code: &stepCode{Index: i, Text: "SELECT 2"}}); err == nil {
			t.Errorf("step %d: want a refusal", i)
		}
	}
	if !reflect.DeepEqual(settings, before) {
		t.Errorf("settings changed: %#v", settings)
	}
}
