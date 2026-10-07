package ui

import (
	"testing"

	"dku/internal/dss"
	"dku/internal/model"
)

// Reading something downstream of the recipe would make the flow a loop.
func TestAnInputDownstreamIsALoop(t *testing.T) {
	g := model.NewGraph("P", []model.Node{
		{ID: "a", Kind: model.KindDataset}, {ID: "r", Kind: model.KindRecipe},
		{ID: "b", Kind: model.KindDataset}, {ID: "r2", Kind: model.KindRecipe},
		{ID: "c", Kind: model.KindDataset}, {ID: "z", Kind: model.KindDataset},
	}, []model.Edge{{From: "a", To: "r"}, {From: "r", To: "b"}, {From: "b", To: "r2"}, {From: "r2", To: "c"}})
	if got := downstreamOf(g, "r", []string{"z", "c"}); got != "c" {
		t.Errorf("boucle = %q, attendait c", got)
	}
	if got := downstreamOf(g, "r", []string{"z"}); got != "" {
		t.Errorf("boucle = %q, attendait aucune", got)
	}
}

// What an input change leaves in the code is said from the text, for a code
// recipe only.
func TestCodeNotesReadTheText(t *testing.T) {
	rp := &dss.RecipeAndPayload{Recipe: map[string]any{"type": "sql_query"}, Payload: `SELECT * FROM "DKU"."CLIENTS"`}
	notes := codeNotes(rp, []string{"contrats"}, []string{"P.clients"})
	if len(notes) != 2 {
		t.Errorf("notes = %q", notes)
	}
	visual := &dss.RecipeAndPayload{Recipe: map[string]any{"type": "join"}}
	if notes := codeNotes(visual, []string{"contrats"}, nil); notes != nil {
		t.Errorf("une recipe visuelle a des notes de code : %q", notes)
	}
}
