package dss

import (
	"strings"
	"testing"

	"dku/internal/model"
)

func zonedGraph() *model.Graph {
	g := model.NewGraph("P", []model.Node{
		{ID: "a", Name: "a", Kind: model.KindDataset, Zone: "z1"},
		{ID: "r", Name: "r", Kind: model.KindRecipe, Zone: "z1"},
		{ID: "b", Name: "b", Kind: model.KindDataset},
		{ID: "c", Name: "c", Kind: model.KindDataset, Zone: "z2"},
		{ID: "O.x", Name: "x", Kind: model.KindDataset, ForeignProject: "O"},
	}, nil)
	g.Zones = []model.Zone{{ID: "z1", Name: "Collecte"}, {ID: "z2", Name: "Reporting"}}
	return g
}

// The plan says what moves and from where, what is already there, and what
// stays and why — before anything moves.
func TestAZonePlanSortsWhatMovesFromWhatDoesNot(t *testing.T) {
	plan, err := PlanZoneMove(zonedGraph(), "z2", "", []string{"a", "r", "b", "c", "O.x", "gone", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ZoneName != "Reporting" || plan.Create {
		t.Errorf("target = %q create=%v", plan.ZoneName, plan.Create)
	}
	var moving []string
	for _, m := range plan.Moving {
		moving = append(moving, m.Ref+"<"+m.FromName)
	}
	if strings.Join(moving, ",") != "a<Collecte,r<Collecte,b<Zone par défaut" {
		t.Errorf("moving = %v", moving)
	}
	if len(plan.Already) != 1 || plan.Already[0].Ref != "c" {
		t.Errorf("already = %+v", plan.Already)
	}
	if len(plan.Refused) != 2 || !strings.Contains(plan.Refused[0].Reason, "projet O") ||
		plan.Refused[1].Reason != "n'est plus dans le flow" {
		t.Errorf("refused = %+v", plan.Refused)
	}
}

// A "new" zone whose name is taken is the existing one, and the plan says so
// rather than creating a second zone of the same name.
func TestANewZoneWithATakenNameIsTheExistingOne(t *testing.T) {
	plan, err := PlanZoneMove(zonedGraph(), "", "reporting", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Create || plan.Zone != "z2" || plan.Note == "" {
		t.Errorf("plan = %+v", plan)
	}
	fresh, _ := PlanZoneMove(zonedGraph(), "", "Nouvelle", []string{"a", "c"})
	if !fresh.Create || len(fresh.Moving) != 2 || len(fresh.Already) != 0 {
		t.Errorf("fresh = %+v", fresh)
	}
}

func TestAZonePlanRefusesAnUnknownZone(t *testing.T) {
	if _, err := PlanZoneMove(zonedGraph(), "z9", "", []string{"a"}); err == nil {
		t.Error("a zone the project does not have is not a target")
	}
	if _, err := PlanZoneMove(zonedGraph(), "", "", []string{"a"}); err == nil {
		t.Error("no target is not a plan")
	}
}

// A new zone always has a colour — DSS refuses one without — and not one a
// zone of the project already wears.
func TestANewZoneGetsAColourNoOtherZoneWears(t *testing.T) {
	if c := ZoneColorFor(nil); c != zonePalette[0] {
		t.Errorf("first zone = %q", c)
	}
	taken := []model.Zone{{Color: "#2AB1AC"}, {Color: "#4c8dff"}}
	if c := ZoneColorFor(taken); c != "#9b7fe8" {
		t.Errorf("third zone = %q", c)
	}
	all := make([]model.Zone, len(zonePalette)+1)
	for i := range all {
		all[i].Color = zonePalette[i%len(zonePalette)]
	}
	if c := ZoneColorFor(all); c == "" {
		t.Error("past the palette, still a colour")
	}
}

// A zone is edited on what the instance returned: the fields not named stay as
// they were, and a colour that is not one is refused rather than written.
func TestEditingAZoneKeepsWhatItDoesNotName(t *testing.T) {
	z := map[string]any{"id": "z1", "name": "Contrats", "color": "#9b7fe8", "position": map[string]any{"x": 3}}
	changed, err := EditZone(z, "Contrats et polices", "#2AB1AC")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if z["name"] != "Contrats et polices" || z["color"] != "#2ab1ac" || z["position"] == nil || z["id"] != "z1" {
		t.Errorf("zone = %v", z)
	}
	if changed, _ := EditZone(z, "Contrats et polices", "#2ab1ac"); changed {
		t.Error("the same name and colour are not a change")
	}
	if _, err := EditZone(z, "", "bleu"); err == nil {
		t.Error("a colour that is not #rrggbb is refused")
	}
}
