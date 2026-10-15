package main

import (
	"strings"
	"testing"
)

// A created step really grows the flow: the demo exists to show shapes, and a
// creation that answered OK without changing the graph would show none of what
// the feature is about.
func TestCreatedStepJoinsTheFlow(t *testing.T) {
	p := syntheticProject(1)
	p.settleSchemas()

	input := p.datasets[0]
	out, ok := p.createDataset(map[string]any{
		"name": "essai_sortie", "type": "Snowflake",
		"params": map[string]any{"connection": "snowflake_prod", "table": "ESSAI_SORTIE"},
	}, "")
	if !ok {
		t.Fatal("dataset refusé")
	}

	recipe, ok := p.createRecipe(map[string]any{
		"name": "compute_essai_sortie", "type": "sql_query",
		"inputs":  map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": input}}}},
		"outputs": map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": out}}}},
	})
	if !ok {
		t.Fatal("recipe refusée")
	}

	if got := p.nodes[recipe].Predecessors; len(got) != 1 || got[0] != input {
		t.Errorf("entrées = %v, attendait [%s]", got, input)
	}
	if got := p.nodes[recipe].Successors; len(got) != 1 || got[0] != out {
		t.Errorf("sorties = %v, attendait [%s]", got, out)
	}
	// In the zone of what it reads — a new step belongs with the work it is part
	// of, not in whichever zone happens to be first.
	if p.zoneOf[recipe] != p.zoneOf[input] || p.zoneOf[out] != p.zoneOf[input] {
		t.Errorf("zones = %q / %q, attendait %q", p.zoneOf[recipe], p.zoneOf[out], p.zoneOf[input])
	}
	if !strings.Contains(p.flowJSON(true), recipe) {
		t.Errorf("la recipe n'est pas dans le graphe servi")
	}

	// And the new dataset declares nothing until something writes it, which is
	// what makes the editor's schema question worth asking on the first save.
	if cols := p.columnsOf(out); len(cols) != 0 {
		t.Errorf("%d colonnes déclarées sur un dataset jamais écrit", len(cols))
	}
	// The address is the one that was posted, not one derived from the name.
	def := p.datasetDef(out)
	params, _ := def["params"].(map[string]any)
	if params["table"] != "ESSAI_SORTIE" || params["connection"] != "snowflake_prod" {
		t.Errorf("adresse = %v", params)
	}
}

func TestCreationRefusesWhatWouldBreakTheFlow(t *testing.T) {
	p := syntheticProject(1)

	if _, ok := p.createDataset(map[string]any{"name": p.datasets[0]}, ""); ok {
		t.Error("un nom déjà pris a été accepté")
	}
	// A recipe reading something that does not exist would be a flow with an
	// edge to nowhere, which is precisely what the real API refuses too.
	if _, ok := p.createRecipe(map[string]any{
		"name": "compute_fantome", "type": "sql_query",
		"inputs":  map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": "inconnu"}}}},
		"outputs": map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": p.datasets[0]}}}},
	}); ok {
		t.Error("une entrée inexistante a été acceptée")
	}
}

// Deleting has to change the graph, not just answer OK: an edge to something
// that is not there is the one state a flow payload must never be in.
func TestRemovedObjectLeavesNoDanglingEdge(t *testing.T) {
	p := syntheticProject(1)
	p.settleSchemas()

	var recipe string
	for _, ref := range p.order {
		if len(p.nodes[ref].Predecessors) > 0 && p.recipeTypes[ref] != "" {
			recipe = ref
			break
		}
	}
	if recipe == "" {
		t.Fatal("aucune recipe dans le projet de démo")
	}
	if !p.removeObject(recipe) {
		t.Fatal("suppression refusée")
	}
	if _, still := p.nodes[recipe]; still {
		t.Error("l'objet est encore là")
	}
	for _, ref := range p.order {
		n := p.nodes[ref]
		for _, list := range [][]string{n.Predecessors, n.Successors} {
			for _, other := range list {
				if other == recipe {
					t.Fatalf("%s pointe encore vers %s", ref, recipe)
				}
			}
		}
	}
	if strings.Contains(p.flowJSON(true), recipe) {
		t.Error("le graphe servi le contient encore")
	}
}

// Moving is the whole of a zone change: DSS holds an object in exactly one zone.
func TestMoveToZoneTakesItOutOfTheLastOne(t *testing.T) {
	p := syntheticProject(1)
	target := p.zones[len(p.zones)-1].id
	ref := p.datasets[0]
	if p.zoneOf[ref] == target {
		t.Skip("déjà dans la zone visée")
	}
	if !p.moveToZone(ref, target) {
		t.Fatal("déplacement refusé")
	}
	if p.zoneOf[ref] != target {
		t.Errorf("zone = %q", p.zoneOf[ref])
	}
	// And it appears exactly once in the zone listing.
	count := strings.Count(p.zonesJSON(), `"objectId":"`+ref+`"`)
	if count != 1 {
		t.Errorf("%s apparaît %d fois dans les zones", ref, count)
	}
	if p.moveToZone(ref, "z-inexistante") {
		t.Error("une zone inconnue a été acceptée")
	}
}

// A table someone else fills exists in the database with its columns while the
// dataset pointed at it declares none; one a recipe is going to write does not
// exist yet. Declaring the columns read from the table is a save like another.
func TestImportedTableIsKnownToTheDatabaseBeforeDSS(t *testing.T) {
	p := syntheticProject(1)
	params := map[string]any{"connection": "snowflake_prod", "table": "REF_PAYS"}

	imported, _ := p.createDataset(map[string]any{"name": "ref_pays", "type": "Snowflake", "params": params}, "")
	built, _ := p.createDataset(map[string]any{"name": "sortie", "type": "Snowflake", "managed": true, "params": params}, "")

	if len(p.columnsOf(imported)) != 0 || len(p.tableColumns(imported)) == 0 {
		t.Errorf("déclarées %d, dans la table %d", len(p.columnsOf(imported)), len(p.tableColumns(imported)))
	}
	if len(p.tableColumns(built)) != 0 {
		t.Error("une table que personne n'a écrite a des colonnes")
	}

	p.saveDatasetDef(imported, map[string]any{"schema": map[string]any{"columns": []any{
		map[string]any{"name": "pays_id", "type": "bigint"},
	}}})
	if cols := p.columnsOf(imported); len(cols) != 1 || cols[0].Name != "pays_id" {
		t.Errorf("schéma déclaré = %v", cols)
	}
	// A save that carries no column must not wipe what was declared.
	p.saveDatasetDef(imported, map[string]any{"schema": map[string]any{"columns": []any{}}})
	if len(p.columnsOf(imported)) != 1 {
		t.Error("une sauvegarde sans colonne a vidé le schéma")
	}
}
