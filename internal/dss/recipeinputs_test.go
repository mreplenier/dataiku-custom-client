package dss

import (
	"encoding/json"
	"testing"
)

func recipeDef(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

const twoInputs = `{"name":"compute_x","type":"sql_query","unknownField":42,
 "inputs":{"main":{"items":[{"ref":"a","deps":[{"func":"equals"}],"appendMode":false},{"ref":"b","deps":[]}]}},
 "outputs":{"main":{"items":[{"ref":"x","appendMode":false}]}}}`

// An input added takes the shape of the ones already there, with its own
// (empty) dependencies; one removed goes; everything else is left as read.
func TestEditRecipeInputsAddsAndRemoves(t *testing.T) {
	r := recipeDef(t, twoInputs)
	changed, err := EditRecipeInputs(r, []string{"c"}, []string{"b"})
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got := RecipeInputs(r); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Errorf("entrées = %v", got)
	}
	items := r["inputs"].(map[string]any)["main"].(map[string]any)["items"].([]any)
	c := items[1].(map[string]any)
	if deps, ok := c["deps"].([]any); !ok || len(deps) != 0 || c["appendMode"] != false {
		t.Errorf("nouvelle entrée = %v", c)
	}
	if r["unknownField"] != float64(42) {
		t.Error("un champ inconnu a été perdu")
	}
}

func TestEditRecipeInputsRefuses(t *testing.T) {
	if _, err := EditRecipeInputs(recipeDef(t, twoInputs), nil, []string{"a", "b"}); err == nil {
		t.Error("une recipe sans entrée a été acceptée")
	}
	if _, err := EditRecipeInputs(recipeDef(t, twoInputs), []string{"x"}, nil); err == nil {
		t.Error("sa propre sortie acceptée en entrée")
	}
	changed, err := EditRecipeInputs(recipeDef(t, twoInputs), []string{"a"}, []string{"zz"})
	if err != nil || changed {
		t.Errorf("rien à changer : changed=%v err=%v", changed, err)
	}
}
