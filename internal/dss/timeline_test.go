package dss

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var tlNow = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

func tlItem(hoursAgo int, user, action, objType, id string) map[string]any {
	return map[string]any{
		"time": tlNow.Add(-time.Duration(hoursAgo) * time.Hour).UnixMilli(),
		"user": user, "action": action, "objectType": objType, "objectId": id,
	}
}

func tlRaw(items ...map[string]any) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"items": items})
	return b
}

func TestTheTimelineIsGroupedByObjectMostRecentFirst(t *testing.T) {
	raw := tlRaw(
		tlItem(1, "alice", "EDIT", "RECIPE", "compute_a"),
		tlItem(5, "bob", "EDIT", "RECIPE", "compute_a"),
		tlItem(3, "bob", "CREATE", "DATASET", "b"),
		tlItem(2, "bob", "EDIT", "DATASET", "b"),
		tlItem(4, "alice", "DELETE", "DATASET", "c"),
		tlItem(400, "alice", "EDIT", "DATASET", "old"),
	)
	c := ReadTimeline(raw, tlNow.Add(-24*time.Hour), 100)
	if len(c.Objects) != 3 {
		t.Fatalf("objects = %+v", c.Objects)
	}
	a, b, gone := c.Objects[0], c.Objects[1], c.Objects[2]
	if a.ID != "compute_a" || a.Count != 2 || a.Kind != ChangeChanged || strings.Join(a.Users, ",") != "alice,bob" {
		t.Fatalf("a = %+v", a)
	}
	if b.ID != "b" || b.Kind != ChangeCreated {
		t.Fatalf("created then edited is created: %+v", b)
	}
	if gone.ID != "c" || gone.Kind != ChangeDeleted || gone.Actions[0] != "supprimé" {
		t.Fatalf("deleted: %+v", gone)
	}
	if c.Partial {
		t.Fatal("a read that reaches past the window is not partial")
	}
}

func TestAFullReadThatStopsInsideTheWindowSaysWhere(t *testing.T) {
	var items []map[string]any
	for i := 0; i < 10; i++ {
		items = append(items, tlItem(i, "alice", "EDIT", "RECIPE", fmt.Sprintf("r%d", i)))
	}
	c := ReadTimeline(tlRaw(items...), tlNow.Add(-30*24*time.Hour), 10)
	if !c.Partial || !strings.Contains(c.Note, "s'arrête") {
		t.Fatalf("partial=%v note=%q", c.Partial, c.Note)
	}
}

func TestAnItemWithoutAnObjectIsCountedNotDropped(t *testing.T) {
	c := ReadTimeline(tlRaw(map[string]any{"time": tlNow.UnixMilli(), "action": "EDIT"}), tlNow.Add(-time.Hour), 100)
	if c.Skipped != 1 || len(c.Objects) != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestABareListAndAnUnknownActionAreRead(t *testing.T) {
	b, _ := json.Marshal([]any{tlItem(1, "alice", "CHANGE_CONNECTION", "DATASET", "x")})
	c := ReadTimeline(b, tlNow.Add(-2*time.Hour), 100)
	if len(c.Objects) != 1 || c.Objects[0].Actions[0] != "change connection" {
		t.Fatalf("got %+v", c.Objects)
	}
}

func TestOthersKeepsObjectsSomeoneElseTouched(t *testing.T) {
	raw := tlRaw(
		tlItem(1, "me", "EDIT", "RECIPE", "mine"),
		tlItem(1, "me", "EDIT", "RECIPE", "both"),
		tlItem(2, "bob", "EDIT", "RECIPE", "both"),
		tlItem(2, "bob", "EDIT", "RECIPE", "theirs"),
	)
	c := ReadTimeline(raw, tlNow.Add(-24*time.Hour), 100).WithoutUser("me")
	ids := []string{}
	for _, o := range c.Objects {
		ids = append(ids, o.ID)
	}
	if strings.Join(ids, ",") != "both,theirs" {
		t.Fatalf("ids = %v", ids)
	}
}

// What a DSS 12.6 design node answers, trimmed: the action carries the object's
// type, the names are under details, the people beside the items.
const realTimeline = `{
  "allContributors": [{"displayName": "CARLU Ludovic", "login": "u01385"},
                      {"displayName": "Mathieu Eplenier", "login": "u04217"}],
  "items": [
    {"action": "RECIPE_EDIT", "details": {"objectDisplayName": "compute_x", "recipeType": "python", "userDisplayName": "CARLU Ludovic"},
     "objectId": "compute_x", "objectType": "RECIPE", "projectKey": "P", "time": %d, "user": "u01385"},
    {"action": "MANAGED_FOLDER_EDIT", "details": {"objectDisplayName": "gds_get", "userDisplayName": "Mathieu Eplenier"},
     "objectId": "dJXeU2ux", "objectType": "MANAGED_FOLDER", "projectKey": "P", "time": %d, "user": "u04217"}
  ]
}`

func TestTheTimelineOfARealInstanceIsRead(t *testing.T) {
	raw := json.RawMessage(fmt.Sprintf(realTimeline, tlNow.Add(-time.Hour).UnixMilli(), tlNow.Add(-2*time.Hour).UnixMilli()))
	c := ReadTimeline(raw, tlNow.Add(-24*time.Hour), 100)
	if len(c.Objects) != 2 {
		t.Fatalf("objects = %+v", c.Objects)
	}
	if a := c.Objects[0]; a.Actions[0] != "modifié" || a.Kind != ChangeChanged {
		t.Fatalf("RECIPE_EDIT is an edit: %+v", a)
	}
	if f := c.Objects[1]; f.Name != "gds_get" || f.ID != "dJXeU2ux" {
		t.Fatalf("a folder is called by its display name: %+v", f)
	}
	if c.People["u01385"] != "CARLU Ludovic" {
		t.Fatalf("people = %v", c.People)
	}
}
