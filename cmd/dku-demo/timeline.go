package main

// The project timeline, demo side.
//
// Seeded with a few weeks of other people's work, so that opening a project
// shows something changed by someone else — the case the view is for — and
// then kept by every write this demo answers: a save, a creation, a deletion, a
// move, a rename. Those are written as the key's owner, so that "without mine"
// has something to hide.

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// demoUser is who the demo's API key acts as.
const demoUser = "meplenier"

var colleagues = []string{"cdurand", "mlefevre", "abenali"}

type timelineEntry struct {
	Time       int64  `json:"time"`
	User       string `json:"user"`
	Action     string `json:"action"`
	ObjectType string `json:"objectType"`
	ObjectID   string `json:"objectId"`
	ProjectKey string `json:"projectKey"`
}

// record adds one action by the key's owner, now.
func (p *project) record(objectType, objectID, action string) {
	p.timeline = append(p.timeline, timelineEntry{
		Time: time.Now().UnixMilli(), User: demoUser, Action: action,
		ObjectType: objectType, ObjectID: objectID,
	})
}

// seedTimeline writes what colleagues did over the last weeks, from the
// project's own objects so that it lands on real cards.
func (p *project) seedTimeline(key string) {
	now := time.Now()
	r := newRNG("timeline:" + key)
	add := func(hoursAgo int, user, action, objType, id string) {
		p.timeline = append(p.timeline, timelineEntry{
			Time: now.Add(-time.Duration(hoursAgo) * time.Hour).UnixMilli(), User: user,
			Action: action, ObjectType: objType, ObjectID: id, ProjectKey: key,
		})
	}
	i := 0
	for _, ref := range p.order {
		n := p.nodes[ref]
		if n.Type != "RUNNABLE_RECIPE" || r.next(3) != 0 {
			continue
		}
		// Spread over five weeks, the recent ones more often: a project is
		// worked on in bursts, and the last day should not be empty.
		hours := []int{3, 20, 50, 120, 300, 700}[i%6] + r.next(10)
		who := colleagues[r.next(len(colleagues))]
		add(hours, who, "EDIT", "RECIPE", ref)
		if i%3 == 0 {
			add(hours+2, who, "EDIT", "RECIPE", ref)
		}
		i++
	}
	// A dataset a colleague created this week, and one they dropped.
	for _, ref := range p.order {
		if n := p.nodes[ref]; n.Type == "COMPUTABLE_DATASET" && len(n.Predecessors) > 0 {
			add(30, colleagues[0], "CREATE", "DATASET", ref)
			add(28, colleagues[0], "EDIT", "DATASET", ref)
			break
		}
	}
	add(60, colleagues[1], "CREATE", "DATASET", "tmp_controle_2025")
	add(26, colleagues[1], "DELETE", "DATASET", "tmp_controle_2025")
	for _, id := range p.scenarioOrder {
		add(44, colleagues[2], "EDIT", "SCENARIO", id)
		break
	}
	add(80, demoUser, "EDIT", "PROJECT", key)
}

// timelineJSON is the newest n actions, newest first, the way DSS lists them.
func (p *project) timelineJSON(r *http.Request) string {
	n, _ := strconv.Atoi(r.URL.Query().Get("itemCount"))
	items := append([]timelineEntry(nil), p.timeline...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	if n > 0 && len(items) > n {
		items = items[:n]
	}
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}
