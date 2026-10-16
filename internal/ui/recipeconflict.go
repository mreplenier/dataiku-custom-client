package ui

import (
	"context"
	"fmt"
	"time"

	"dku/internal/dss"
)

// A save over someone else's.
//
// The editor reads a recipe once and keeps it open for as long as the work
// takes. A colleague who saves the same recipe meanwhile has put code in DSS
// that the editor has never seen, and the round trip of a save does not help:
// it keeps their *settings*, but the code field is the whole of what the editor
// sends, so theirs would be gone. The editor therefore says what it read, and a
// save that finds the code in DSS different from that is refused, with the code
// it found. Asking again on top of that code is the deliberate overwrite.

// RecipeConflict is the answer to a save that found the code changed.
type RecipeConflict struct {
	Error    string `json:"error"`
	Conflict bool   `json:"conflict"`
	// Payload is the code DSS holds now.
	Payload string `json:"payload"`
	// By and At name the last action on the recipe in the project's feed, when
	// it could be read. They say who touched it last, not that this action is
	// the change: the feed names an object, not a field.
	By string `json:"by,omitempty"`
	At int64  `json:"at,omitempty"`
}

func (s *Server) recipeConflict(ctx context.Context, client *dss.Client, project, name, code string) *RecipeConflict {
	by, at := lastHand(ctx, client, project, name)
	out := &RecipeConflict{Conflict: true, Payload: code, By: by, At: at}
	out.Error = fmt.Sprintf("Le code de %s a changé dans DSS depuis que vous l'avez ouvert", name)
	if by != "" {
		out.Error += fmt.Sprintf(" — dernière action de %s à %s", by, time.UnixMilli(at).Format("15:04"))
	}
	out.Error += "."
	return out
}

// lastHand reads who last acted on a recipe, from the project's feed. An
// unreadable feed or a recipe the last hundred actions do not mention gives
// nothing, and the refusal is then worded without a name.
func lastHand(ctx context.Context, client *dss.Client, project, name string) (string, int64) {
	raw, err := client.Timeline(ctx, project, staleCount)
	if err != nil {
		return "", 0
	}
	changes := dss.ReadTimeline(raw, dss.TimelineWindow{}, staleCount)
	for _, o := range changes.Objects {
		if o.Type != "RECIPE" || o.ID != name || len(o.Users) == 0 {
			continue
		}
		who := o.Users[0]
		if full := changes.People[who]; full != "" {
			who = full
		}
		return who, o.Last
	}
	return "", 0
}
