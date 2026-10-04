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
	c := ReadTimeline(raw, TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow}, 100)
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
	for _, s := range c.Sessions {
		for _, o := range s.Objects {
			if o.Gone {
				t.Fatalf("nothing created here was deleted later: %+v", o)
			}
		}
	}
	later := ReadTimeline(tlRaw(tlItem(5, "bob", "CREATE", "DATASET", "d"), tlItem(1, "bob", "DELETE", "DATASET", "d")),
		TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow}, 100)
	if len(later.Sessions) != 2 || !later.Sessions[1].Objects[0].Gone || later.Sessions[0].Objects[0].Gone {
		t.Fatalf("a creation deleted in a later session says so: %+v", later.Sessions)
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
	c := ReadTimeline(tlRaw(items...), TimelineWindow{Since: tlNow.Add(-30 * 24 * time.Hour), Until: tlNow}, 10)
	if !c.Partial || !strings.Contains(c.Note, "s'arrête") {
		t.Fatalf("partial=%v note=%q", c.Partial, c.Note)
	}
}

func TestAnItemWithoutAnObjectIsCountedNotDropped(t *testing.T) {
	c := ReadTimeline(tlRaw(map[string]any{"time": tlNow.UnixMilli(), "action": "EDIT"}), TimelineWindow{Since: tlNow.Add(-time.Hour), Until: tlNow}, 100)
	if c.Skipped != 1 || len(c.Objects) != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestABareListAndAnUnknownActionAreRead(t *testing.T) {
	b, _ := json.Marshal([]any{tlItem(1, "alice", "CHANGE_CONNECTION", "DATASET", "x")})
	c := ReadTimeline(b, TimelineWindow{Since: tlNow.Add(-2 * time.Hour), Until: tlNow}, 100)
	if len(c.Objects) != 1 || c.Objects[0].Actions[0] != "change connection" {
		t.Fatalf("got %+v", c.Objects)
	}
}

func TestAHiddenPersonIsLeftOutButStillListed(t *testing.T) {
	raw := tlRaw(
		tlItem(1, "me", "EDIT", "RECIPE", "mine"),
		tlItem(1, "me", "EDIT", "RECIPE", "both"),
		tlItem(2, "bob", "EDIT", "RECIPE", "both"),
		tlItem(2, "bob", "EDIT", "RECIPE", "theirs"),
	)
	c := ReadTimeline(raw, TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow, Hide: []string{"me"}}, 100)
	ids := []string{}
	for _, o := range c.Objects {
		ids = append(ids, o.ID)
		if strings.Join(o.Users, ",") != "bob" {
			t.Fatalf("what is left is what bob did: %+v", o)
		}
	}
	if strings.Join(ids, ",") != "both,theirs" {
		t.Fatalf("ids = %v", ids)
	}
	if len(c.Contributors) != 2 || len(c.Sessions) != 1 || c.Sessions[0].User != "bob" {
		t.Fatalf("contributors = %+v, sessions = %+v", c.Contributors, c.Sessions)
	}
}

func TestOnePersonsCloseActionsAreOneSession(t *testing.T) {
	at := func(minutesAgo int, user, action, id string) map[string]any {
		it := tlItem(0, user, action, "RECIPE", id)
		it["time"] = tlNow.Add(-time.Duration(minutesAgo) * time.Minute).UnixMilli()
		return it
	}
	raw := tlRaw(
		at(10, "alice", "EDIT", "a"),
		at(30, "bob", "EDIT", "b"), // bob in the middle of alice's afternoon
		at(40, "alice", "EDIT", "a"),
		at(60, "alice", "CREATE", "c"),
		at(300, "alice", "EDIT", "a"), // after a long pause: another session
	)
	c := ReadTimeline(raw, TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow}, 100)
	got := []string{}
	for _, s := range c.Sessions {
		got = append(got, fmt.Sprintf("%s:%d:%d", s.User, s.Count, len(s.Objects)))
	}
	if strings.Join(got, " ") != "alice:3:2 bob:1:1 alice:1:1" {
		t.Fatalf("sessions = %v", got)
	}
	first := c.Sessions[0]
	if first.Objects[0].ID != "a" || first.Objects[0].Count != 2 || first.Objects[1].Kind != ChangeCreated {
		t.Fatalf("a session groups its own objects: %+v", first.Objects)
	}
	if first.Day != "Aujourd'hui" {
		t.Fatalf("day = %q", first.Day)
	}
}

func TestTheOverviewSaysWhichDaysWereNotRead(t *testing.T) {
	var items []map[string]any
	for i := 0; i < 4; i++ {
		items = append(items, tlItem(i*24, "alice", "EDIT", "RECIPE", fmt.Sprintf("r%d", i)))
	}
	c := ReadTimeline(tlRaw(items...), TimelineWindow{Since: tlNow.Add(-7 * 24 * time.Hour), Until: tlNow}, 4)
	if len(c.Buckets) < 7 || len(c.Buckets) > 8 {
		t.Fatalf("a week is seven or eight days on the clock: %d", len(c.Buckets))
	}
	total, unread := 0, 0
	for _, b := range c.Buckets {
		total += b.Count
		if b.Unread {
			unread++
			if b.Count != 0 {
				t.Fatalf("an unread day has nothing in it: %+v", b)
			}
		}
	}
	if total != 4 || unread < 3 || c.Buckets[len(c.Buckets)-1].Label != "Aujourd'hui" {
		t.Fatalf("total=%d unread=%d buckets=%+v", total, unread, c.Buckets)
	}
	day := ReadTimeline(tlRaw(items...), TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow}, 100)
	if len(day.Buckets) != 24 && len(day.Buckets) != 25 {
		t.Fatalf("a day is cut in hours: %d", len(day.Buckets))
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
	c := ReadTimeline(raw, TimelineWindow{Since: tlNow.Add(-24 * time.Hour), Until: tlNow}, 100)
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
