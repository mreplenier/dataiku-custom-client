package dss

import (
	"strings"
	"testing"
)

const realShapedScenario = `{
  "id": "MAJ_PM", "name": "MAJ_PM", "type": "step_based", "active": false,
  "automationLocal": false, "projectKey": "P", "tags": [], "reporters": [],
  "checklists": {"checklists": []}, "customFields": {},
  "creationTag": {"versionNumber": 1}, "versionTag": {"versionNumber": 1},
  "delayedTriggersBehavior": {"delayWhileRunning": true},
  "triggers": [
    {"type": "ds_modified", "active": true, "delay": 900,
     "params": {"watches": [{"itemId": "extraction", "type": "DATASET"}]}}
  ],
  "params": {"steps": [
    {"type": "build_flowitem", "id": "build_1", "name": "Step #1",
     "maxRetriesOnFail": 0, "runConditionType": "RUN_IF_STATUS_MATCH",
     "params": {"jobType": "RECURSIVE_FORCED_BUILD", "refreshHiveMetastore": true,
                "builds": [{"itemId": "extraction_pm", "partitionsSpec": "", "type": "DATASET"}]}},
    {"type": "send_report", "id": "report", "params": {}},
    {"type": "exec_sql", "id": "purge", "params": {"sql": "delete from t"}}
  ]}
}`

func TestARenderedScenarioIsReadableAndSaysWhatItLeavesOut(t *testing.T) {
	text := RenderScenario(settingsOf(t, realShapedScenario))

	for _, want := range []string{
		"scénario: MAJ_PM",
		"actif: non",
		"- construit: extraction_pm",
		"mode: tout l'amont, de force",
		"- envoie un rapport",
		"Quand extraction change",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("le rendu ne contient pas %q :\n%s", want, text)
		}
	}

	// La règle qui rend cette vue honnête : elle dit qu'elle est une vue.
	if !strings.Contains(text, "ne sont pas représentés ici") {
		t.Errorf("le rendu ne dit pas ce qu'il laisse de côté :\n%s", text)
	}
	if !strings.Contains(text, "conservés tels quels") {
		t.Error("le rendu ne dit pas que ce qu'il omet survit")
	}
	// Et une étape illisible le reste, en commentaire plutôt qu'en silence.
	if !strings.Contains(text, "exec_sql") {
		t.Errorf("l'étape illisible a disparu du rendu :\n%s", text)
	}
}

// Deux scénarios deviennent deux textes, et une différence devient un diff — ce
// pour quoi le rendu existe. Aujourd'hui elle était une phrase que quelqu'un
// avait dû écrire à la main.
func TestTwoScenariosDifferAsText(t *testing.T) {
	here := RenderScenario(settingsOf(t, realShapedScenario))
	there := RenderScenario(settingsOf(t,
		strings.Replace(realShapedScenario, `"active": false`, `"active": true`, 1)))

	lines := DiffScenarioText(here, there)
	var added, removed int
	for _, l := range lines {
		switch l.Kind {
		case "+":
			added++
			if !strings.Contains(l.Text, "actif") {
				t.Errorf("ligne ajoutée inattendue : %q", l.Text)
			}
		case "-":
			removed++
		}
	}
	if added != 1 || removed != 1 {
		t.Errorf("diff = %d ajouts, %d retraits ; attendait la seule ligne actif", added, removed)
	}
}

// Un scénario en code n'a pas d'étapes : le rendu doit le dire plutôt que de
// sortir une section vide qu'on lirait comme « il ne fait rien ».
func TestAScriptScenarioRendersWithoutInventingSteps(t *testing.T) {
	text := RenderScenario(settingsOf(t, `{"id":"S","name":"S","type":"custom_python","active":true}`))
	if strings.Contains(text, "étapes:") {
		t.Errorf("une section d'étapes est apparue pour un scénario qui n'en a pas :\n%s", text)
	}
}

// Une étape éteinte est dans le texte et marquée, pas absente.
func TestADisabledStepIsRenderedAsDisabled(t *testing.T) {
	text := RenderScenario(settingsOf(t, `{"id":"S","params":{"steps":[
      {"type":"build_flowitem","enabled":false,"params":{"builds":[{"itemId":"x"}]}}]}}`))
	if !strings.Contains(text, "désactivée: oui") {
		t.Errorf("l'étape éteinte n'est pas marquée :\n%s", text)
	}
}

// « Étape » commence par deux octets. Couper entre eux est la façon dont un
// résumé revient en mojibake — et le rendu est fait pour être lu.
func TestTheRenderingDoesNotCutRunesInHalf(t *testing.T) {
	text := RenderScenario(settingsOf(t, `{"id":"S","params":{"steps":[
      {"type":"exec_sql","params":{"sql":"delete from t"}}]}}`))
	if !strings.Contains(text, "- étape exec_sql") {
		t.Errorf("rendu = %q, attendait « étape » entier", text)
	}
	if strings.ContainsRune(text, '�') {
		t.Error("le rendu contient un caractère de remplacement : une rune a été coupée")
	}
}

// Et un résumé qui porte un nom propre le garde : seule la première lettre
// change de casse.
func TestOnlyTheFirstLetterIsLowered(t *testing.T) {
	text := RenderScenario(settingsOf(t, `{"id":"S","params":{"steps":[
      {"type":"run_scenario","params":{"scenarioId":"EXPORT_HEBDO"}}]}}`))
	if !strings.Contains(text, "EXPORT_HEBDO") {
		t.Errorf("rendu = %q, attendait le nom du scénario intact", text)
	}
}
