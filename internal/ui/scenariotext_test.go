package ui

import (
	"strings"
	"testing"

	"dku/internal/dss"
)

const textScenario = `{
  "id": "NUIT", "name": "Nuit", "type": "step_based", "active": true,
  "versionTag": {"versionNumber": 3},
  "triggers": [{"type":"temporal","params":{"frequency":"Daily","hour":2,"minute":0}}],
  "params": {"steps": [
    {"type":"build_flowitem","id":"b1","runConditionType":"RUN_IF_STATUS_MATCH",
     "params":{"jobType":"RECURSIVE_BUILD",
               "builds":[{"itemId":"clients","partitionsSpec":"","type":"DATASET"}]}},
    {"type":"send_report","id":"r1","params":{}}
  ]}
}`

// Le rendu de ce client doit se relire lui-même : sinon aucune édition n'est
// possible et le texte est un cul-de-sac.
func TestTheRenderingParsesBackIntoItself(t *testing.T) {
	settings := defOf(t, textScenario)
	text := dss.RenderScenario(settings)
	parsed, err := dss.ParseScenario(text)
	if err != nil {
		t.Fatalf("le rendu ne se relit pas : %v\n%s", err, text)
	}
	if parsed.ID != "NUIT" || !parsed.Active || len(parsed.Steps) != 2 {
		t.Fatalf("parsed = %+v", parsed)
	}
	if len(parsed.Steps[0].Builds) != 1 || parsed.Steps[0].Builds[0] != "clients" {
		t.Errorf("étape 1 = %+v", parsed.Steps[0])
	}
	// Et un texte inchangé ne produit aucun changement : sans ça, ouvrir le
	// panneau et le fermer écrirait une version dans l'historique du projet.
	plan, err := planScenarioText(settings, text)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan) != 0 {
		t.Errorf("plan = %+v, attendait aucun changement", plan)
	}
}

func TestChangingActiveInTheTextPlansOneChange(t *testing.T) {
	settings := defOf(t, textScenario)
	text := strings.Replace(dss.RenderScenario(settings), "actif: oui", "actif: non", 1)
	plan, err := planScenarioText(settings, text)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan) != 1 || plan[0].Active == nil || *plan[0].Active {
		t.Fatalf("plan = %+v", plan)
	}
}

// Changer les objets d'une étape : un retrait et un ajout, dans cet ordre.
func TestReplacingAnObjectPlansADropThenAnAdd(t *testing.T) {
	settings := defOf(t, textScenario)
	text := strings.Replace(dss.RenderScenario(settings),
		"construit: clients", "construit: contrats", 1)
	plan, err := planScenarioText(settings, text)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan) != 2 {
		t.Fatalf("plan = %+v, attendait un retrait et un ajout", plan)
	}
	if plan[0].Objects == nil || plan[0].Objects.Drop != "clients" {
		t.Errorf("premier changement = %+v, attendait le retrait", plan[0])
	}
	if plan[1].Objects == nil || plan[1].Objects.Add != "contrats" {
		t.Errorf("second changement = %+v, attendait l'ajout", plan[1])
	}
}

func TestChangingTheModeInTheTextPlansIt(t *testing.T) {
	settings := defOf(t, textScenario)
	text := strings.Replace(dss.RenderScenario(settings),
		"mode: ce qui manque en amont", "mode: cet objet seul", 1)
	plan, err := planScenarioText(settings, text)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan) != 1 || plan[0].Mode == nil || plan[0].Mode.Mode != "NON_RECURSIVE_FORCED_BUILD" {
		t.Fatalf("plan = %+v", plan)
	}
}

// Ce que le texte ne sait pas exprimer est refusé en disant où le faire, plutôt
// qu'appliqué à moitié.
func TestWhatTheTextCannotExpressIsRefusedWithWhereToDoIt(t *testing.T) {
	settings := defOf(t, textScenario)
	base := dss.RenderScenario(settings)
	for _, c := range []struct{ name, text, want string }{
		{"étape supprimée", strings.Replace(base, "  - envoie un rapport\n", "", 1), "dans le panneau"},
		{"déclencheur changé", strings.Replace(base, "02h00", "05h00", 1), "déclencheurs"},
		{"renommage", strings.Replace(base, "scénario: NUIT", "scénario: JOUR", 1), "renommé"},
		{"mode inconnu", strings.Replace(base, "mode: ce qui manque en amont", "mode: à fond", 1), "mode inconnu"},
		{"clé inconnue", base + "\nlubie: oui\n", "clé inconnue"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := planScenarioText(settings, c.text)
			if err == nil {
				t.Fatal("attendait un refus")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("refus = %q, attendait qu'il contienne %q", err, c.want)
			}
		})
	}
}

// Les commentaires du rendu — dont celui qui dit ce qu'il ne porte pas — ne
// doivent pas gêner la relecture.
func TestCommentsAreIgnoredOnTheWayBack(t *testing.T) {
	settings := defOf(t, textScenario)
	text := dss.RenderScenario(settings) + "\n# une note ajoutée à la main\n"
	if _, err := planScenarioText(settings, text); err != nil {
		t.Fatalf("un commentaire a fait échouer la relecture : %v", err)
	}
}
