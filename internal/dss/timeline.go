package dss

// What changed in a project, and who changed it.
//
// DSS keeps a timeline per project: one item per action, with who, when, on
// what. Read raw it is a log; what a person opening a shared project wants is
// the other way round — which objects moved, and since when — so the items are
// grouped by object here, each object keeping its last change, everyone who
// touched it, and whether it was born or died inside the window.
//
// The timeline is read with a count, not a date, so the window asked for may
// reach further back than the items read. When it does, that is said: "nothing
// changed before Tuesday" and "the history read stops at Tuesday" look the same
// in a list, and only one of them is true.
//
// Client-only shape: the endpoint is what the Python client's get_timeline
// calls, and its items are read defensively — field by field, with the
// spellings seen so far — by ReadTimeline, which the tests feed directly.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TimelineCount is how many items a read asks for. A busy shared project
// writes a few hundred a week; a month of it may not fit, and that is what
// Partial is for.
const TimelineCount = 1000

// Timeline reads a project's timeline, raw.
func (c *Client) Timeline(ctx context.Context, projectKey string, count int) (json.RawMessage, error) {
	var raw json.RawMessage
	q := url.Values{"itemCount": {strconv.Itoa(count)}}
	if err := c.get(ctx, "/projects/"+escape(projectKey)+"/timeline", q, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Whoami is the login the API key acts as, from /auth/info. It is how "my
// changes" can be told from everyone else's; a personal key is its owner.
func (c *Client) Whoami(ctx context.Context) (string, error) {
	var info map[string]any
	if err := c.get(ctx, "/auth/info", nil, &info); err != nil {
		return "", err
	}
	if who := firstString(info, "authIdentifier", "login", "userLogin"); who != "" {
		return who, nil
	}
	return "", fmt.Errorf("/auth/info ne nomme personne")
}

// The kinds of change an object can have had in the window.
const (
	ChangeCreated = "created"
	ChangeChanged = "changed"
	ChangeDeleted = "deleted"
)

// ObjectChange is one object and what happened to it in the window.
type ObjectChange struct {
	Type string `json:"type"` // DSS's word: DATASET, RECIPE, SCENARIO…
	ID   string `json:"id"`
	Name string `json:"name"`

	Kind string `json:"kind"`
	// Actions are the distinct things done to it, most recent first, in words.
	Actions []string `json:"actions"`
	Count   int      `json:"count"`
	Last    int64    `json:"last"` // ms since the epoch
	Users   []string `json:"users"`

	// Ref is the object's card on the flow, when it has one. Filled by whoever
	// holds the graph; empty for what the flow does not draw — a scenario, a
	// notebook, the project itself — and for what no longer exists.
	Ref string `json:"ref,omitempty"`
}

// Changes is a timeline read for one window.
type Changes struct {
	Since   int64          `json:"since"`
	Objects []ObjectChange `json:"objects"`
	Users   []string       `json:"users"`

	// People are the names behind the logins: a timeline says u01385, and a
	// person reads CARLU Ludovic.
	People map[string]string `json:"people,omitempty"`

	// Read is how many items the timeline gave; Oldest the date of the oldest.
	Read   int   `json:"read"`
	Oldest int64 `json:"oldest,omitempty"`

	// Partial says the items read do not reach back to Since, and Note says
	// where they stop.
	Partial bool   `json:"partial,omitempty"`
	Note    string `json:"note,omitempty"`

	// Skipped counts items that named no object — the shape of one this reader
	// does not know. Counted rather than dropped in silence.
	Skipped int `json:"skipped,omitempty"`
}

type timelineItem struct {
	time              int64
	user, action      string
	objType, id, name string
}

// ReadTimeline groups a raw timeline by object, over the items at or after
// since. count is what was asked for: a read that came back full may have been
// cut short.
func ReadTimeline(raw json.RawMessage, since time.Time, count int) *Changes {
	items, people := timelineItems(raw)
	out := &Changes{Since: since.UnixMilli(), Objects: []ObjectChange{}, Users: []string{}, Read: len(items), People: people}
	cut := since.UnixMilli()

	byObject := map[string]*ObjectChange{}
	var order []string
	users := map[string]bool{}
	created := map[string]bool{}
	for _, it := range items {
		if out.Oldest == 0 || it.time < out.Oldest {
			out.Oldest = it.time
		}
		if it.time < cut {
			continue
		}
		if it.id == "" || it.objType == "" {
			out.Skipped++
			continue
		}
		key := it.objType + "\x00" + it.id
		oc := byObject[key]
		if oc == nil {
			oc = &ObjectChange{Type: it.objType, ID: it.id, Name: nonEmpty(it.name, it.id), Actions: []string{}, Users: []string{}}
			byObject[key] = oc
			order = append(order, key)
		}
		oc.Count++
		if it.time > oc.Last {
			oc.Last = it.time
			// The latest action decides whether the object is gone.
			if it.action == "DELETE" {
				oc.Kind = ChangeDeleted
			} else if oc.Kind == ChangeDeleted {
				oc.Kind = ""
			}
		}
		if it.action == "CREATE" {
			created[key] = true
		}
		word := actionWord(it.action)
		if word != "" && !contains(oc.Actions, word) {
			oc.Actions = append(oc.Actions, word)
		}
		if it.user != "" {
			if !contains(oc.Users, it.user) {
				oc.Users = append(oc.Users, it.user)
			}
			users[it.user] = true
		}
	}
	for _, key := range order {
		oc := byObject[key]
		if oc.Kind == "" {
			oc.Kind = ChangeChanged
			if created[key] {
				oc.Kind = ChangeCreated
			}
		}
		out.Objects = append(out.Objects, *oc)
	}
	sort.SliceStable(out.Objects, func(i, j int) bool { return out.Objects[i].Last > out.Objects[j].Last })
	for u := range users {
		out.Users = append(out.Users, u)
	}
	sort.Strings(out.Users)

	if len(items) >= count && out.Oldest > cut {
		out.Partial = true
		out.Note = fmt.Sprintf("L'historique lu s'arrête au %s (%d actions lues) : ce qui a changé avant n'est pas compté.",
			time.UnixMilli(out.Oldest).Format("02/01 15:04"), len(items))
	}
	return out
}

// timelineItems reads the items, whatever they are wrapped in: a bare list,
// or an object carrying them under items or allItems — and, from the same
// answer, the display name of each login.
//
// Spelled as a DSS 12.6 design node answers: the action is prefixed with the
// object's type (RECIPE_EDIT, MANAGED_FOLDER_EDIT), the object's display name
// and the user's are under details, and the contributors are listed beside
// the items. A managed folder is an id like dJXeU2ux and is called gds_get.
func timelineItems(raw json.RawMessage) ([]timelineItem, map[string]string) {
	people := map[string]string{}
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil {
		var wrapped map[string]json.RawMessage
		if json.Unmarshal(raw, &wrapped) != nil {
			return nil, people
		}
		for _, key := range []string{"items", "allItems", "timeline"} {
			if v, ok := wrapped[key]; ok && json.Unmarshal(v, &list) == nil {
				break
			}
		}
		var contributors []map[string]any
		if v, ok := wrapped["allContributors"]; ok && json.Unmarshal(v, &contributors) == nil {
			for _, c := range contributors {
				if login, name := firstString(c, "login"), firstString(c, "displayName"); login != "" && name != "" {
					people[login] = name
				}
			}
		}
	}
	out := make([]timelineItem, 0, len(list))
	for _, m := range list {
		details, _ := m["details"].(map[string]any)
		it := timelineItem{
			time:    int64Of(m["time"]),
			user:    firstString(m, "user", "userLogin", "login"),
			objType: strings.ToUpper(firstString(m, "objectType")),
			id:      firstString(m, "objectId"),
			name:    nonEmpty(firstString(details, "objectDisplayName"), firstString(m, "objectDisplayName", "objectName")),
		}
		it.action = strings.TrimPrefix(strings.ToUpper(firstString(m, "action")), it.objType+"_")
		if it.time == 0 {
			it.time = int64Of(m["timestamp"])
		}
		if name := firstString(details, "userDisplayName"); it.user != "" && name != "" && people[it.user] == "" {
			people[it.user] = name
		}
		out = append(out, it)
	}
	return out, people
}

// TimelinePeople is the names behind the logins, from a timeline read. Other
// views that only have logins — the Git history — borrow them from here.
func TimelinePeople(raw json.RawMessage) map[string]string {
	_, people := timelineItems(raw)
	return people
}

func int64Of(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

// actionWord says an action in French. An action this reader has never met
// keeps DSS's own word, in lower case, rather than being filed under one it
// knows.
func actionWord(action string) string {
	switch action {
	case "CREATE":
		return "créé"
	case "EDIT", "MODIFY", "SAVE", "UPDATE":
		return "modifié"
	case "DELETE":
		return "supprimé"
	case "RENAME":
		return "renommé"
	case "COMMENT":
		return "commenté"
	case "":
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(action, "_", " "))
}

// WithoutUser keeps the objects someone other than who touched. An object
// changed by me and by someone else stays: the other change is the news.
func (c *Changes) WithoutUser(who string) *Changes {
	if who == "" {
		return c
	}
	out := *c
	out.Objects = []ObjectChange{}
	for _, o := range c.Objects {
		for _, u := range o.Users {
			if u != who {
				out.Objects = append(out.Objects, o)
				break
			}
		}
	}
	return &out
}
