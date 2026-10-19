package layout

import (
	"testing"

	"dku/internal/model"
)

func TestARecipeChipSaysTheOperationAsDSSNamesIt(t *testing.T) {
	for subType, want := range map[string]string{
		"sql_query":      "SQL",
		"shaker":         "Prepare",
		"grouping":       "Group",
		"join":           "Join",
		"sparksql_query": "Spark SQL",
		"window_thing":   "Window thing",
	} {
		if got := RecipeLabel(model.Node{Kind: model.KindRecipe, SubType: subType}); got != want {
			t.Errorf("%s: got %q, want %q", subType, got, want)
		}
	}
	if got := RecipeLabel(model.Node{Kind: model.KindRecipe, Name: "compute_x"}); got != "compute_x" {
		t.Errorf("no type: got %q, want the name", got)
	}
}
