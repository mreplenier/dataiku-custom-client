package main

import (
	"strings"
	"testing"
)

func demoProjects() map[string]*project {
	return map[string]*project{
		"SINISTRES":    syntheticProject(1),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
	}
}

// Every step a query can express is served as a SQL recipe: that is the point of
// the demo's flow, and the editor is looked at against it.
func TestRecipesAreSQL(t *testing.T) {
	// The tail of the pricing project is what is left: a training recipe, the
	// scoring against its model, the evaluation and the export. None of them is
	// a query, and a flow where they were would be a flow no instance can hold.
	notQueries := map[string]bool{
		"compute_modele_tarif":     true,
		"compute_scores_test":      true,
		"compute_eval_tarif":       true,
		"compute_grille_tarifaire": true,
		// And RISQUE's Python step, which the column lineage stops at.
		"compute_neo4j_relations_expositions": true,
	}
	for key, p := range demoProjects() {
		for recipe, recipeType := range p.recipeTypes {
			if notQueries[recipe] {
				if recipeType == "sql_query" {
					t.Errorf("%s/%s: served as SQL, but it writes a model or a folder", key, recipe)
				}
				continue
			}
			if recipeType != "sql_query" {
				t.Errorf("%s/%s: type %q, want sql_query", key, recipe, recipeType)
			}
			body := p.payload(recipe)
			if !strings.HasPrefix(body, "-- "+recipe) {
				t.Errorf("%s/%s: payload does not open on the recipe's name:\n%s", key, recipe, head(body))
			}
			if !strings.Contains(body, "SELECT") || !strings.Contains(body, "FROM") {
				t.Errorf("%s/%s: payload is not a query:\n%s", key, recipe, head(body))
			}
		}
	}
}

// A payload the editor cannot open twice on the same text is a payload it cannot
// save against: the second read would come back as someone else's edit.
func TestPayloadIsStable(t *testing.T) {
	for key, p := range demoProjects() {
		for recipe := range p.recipeTypes {
			if p.payload(recipe) != p.payload(recipe) {
				t.Fatalf("%s/%s: payload changed between two reads", key, recipe)
			}
		}
	}
}

// The queries are written from the flow, so they have to name the tables the
// flow says the recipe reads. A query over a table nothing feeds is the demo
// telling the editor one story and the flow view another.
func TestQueryReadsItsInputs(t *testing.T) {
	for key, p := range demoProjects() {
		for recipe, kind := range p.recipeKinds {
			if !sqlKinds[kind] {
				continue
			}
			body := p.payload(recipe)
			for _, in := range p.nodes[recipe].Predecessors {
				if !strings.Contains(body, `"`+table(in)+`"`) {
					t.Errorf("%s/%s (%s): reads %s in the flow, never names it in its SQL", key, recipe, kind, in)
				}
			}
		}
	}
}

// And the lengths have to spread. The whole reason the queries are generated is
// that the editor should be judged against a four-line recipe and a hundred-line
// one in the same flow, not against the one payload everything used to share.
func TestLengthsSpread(t *testing.T) {
	shortest, longest := 1<<30, 0
	for _, p := range demoProjects() {
		for recipe, kind := range p.recipeKinds {
			if !sqlKinds[kind] {
				continue
			}
			n := strings.Count(p.payload(recipe), "\n")
			if n < shortest {
				shortest = n
			}
			if n > longest {
				longest = n
			}
		}
	}
	if shortest > 10 {
		t.Errorf("shortest query is %d lines: nothing in the demo is short", shortest)
	}
	if longest < 100 {
		t.Errorf("longest query is %d lines: nothing in the demo is long", longest)
	}
}

func head(s string) string {
	if i := strings.Index(s, "\n"); i >= 0 {
		return s[:i]
	}
	return s
}
