package main

import (
	"encoding/json"
	"testing"
)

// The recipe listing is where the client reads which recipes hold code: a
// listing that missed one would leave it out of every code search.
func TestTheRecipeListingNamesEveryRecipeWithItsType(t *testing.T) {
	p := syntheticProject(1)
	var listed []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(p.recipesJSON()), &listed); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range listed {
		if r.Type == "" || r.Type != p.recipeTypes[r.Name] {
			t.Fatalf("%s listed as %q, served as %q", r.Name, r.Type, p.recipeTypes[r.Name])
		}
		seen[r.Name] = true
	}
	for ref, n := range p.nodes {
		if n.Type == "RUNNABLE_RECIPE" && !seen[ref] {
			t.Fatalf("recipe %s is missing from the listing", ref)
		}
	}
}
