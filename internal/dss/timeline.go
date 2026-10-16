package dss

// What changed in a project, and who changed it.
//
// DSS keeps a timeline per project: one item per action, with who, when, on
// what. Read raw it is a log; what a person opening a shared project wants is
// which objects moved, by whom, and when. So the items are told three ways
// here: by object, each keeping its last change, everyone who touched it and
// whether it was born or died inside the window; by session, one person's run
// of work; and by hour or day, the shape of the window at a glance.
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

	// Gone says that, within a session, the object was deleted later on: what
	// was created here no longer exists, and has no card for that reason.
	Gone bool `json:"gone,omitempty"`
}

// Changes is a timeline read for one window.
type Changes struct {
	Since   int64          `json:"since"`
	Until   int64          `json:"until"`
	Objects []ObjectChange `json:"objects"`

	// Sessions are the same actions told the other way: who worked, when, on
	// what — the timeline itself, most recent first.
	Sessions []Session `json:"sessions"`
	// Buckets are the window cut in hours (a day) or days (longer), with how
	// many actions fell in each: the shape of the activity at a glance.
	Buckets []Bucket `json:"buckets"`

	// Contributors are everyone who did something in the window, the most
	// active first — hidden ones included, so that they can be shown again.
	Contributors []Contributor `json:"contributors"`
	Hidden       []string      `json:"hidden,omitempty"`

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

// Session is a run of one person's actions with no long pause between two of
// them. A timeline read action by action says "edited compute_x" nine times in
// a row; what happened is that someone spent the afternoon on it.
type Session struct {
	User  string `json:"user"`
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	// Day is the heading the session falls under, by its end: « Aujourd'hui »,
	// « Hier », « lundi 28 septembre ».
	Day     string         `json:"day"`
	Count   int            `json:"count"`
	Objects []ObjectChange `json:"objects"`
}

// Bucket is one slice of the window. Unread says the history read stops after
// it ends: an empty bar there is not a quiet day, it is a day not read.
type Bucket struct {
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
	Unread bool   `json:"unread,omitempty"`
}

// Contributor is one person and how many actions they did in the window.
type Contributor struct {
	Login string `json:"login"`
	Count int    `json:"count"`
}

// TimelineWindow is what part of a timeline is wanted: from Since to Until,
// without the actions of the Hide logins.
type TimelineWindow struct {
	Since, Until time.Time
	Hide         []string
}

// sessionGap is the pause that ends a session. Long enough for a coffee and a
// build, short enough that the morning and the afternoon are told apart.
const sessionGap = 45 * time.Minute

type timelineItem struct {
	time              int64
	user, action      string
	objType, id, name string
}

// ReadTimeline reads a raw timeline over a window: grouped by object for the
// flow, by session for the list, by hour or day for the overview. count is
// what was asked for: a read that came back full may have been cut short.
func ReadTimeline(raw json.RawMessage, w TimelineWindow, count int) *Changes {
	items, people := timelineItems(raw)
	if w.Until.IsZero() {
		w.Until = time.Now()
	}
	cut := w.Since.UnixMilli()
	out := &Changes{
		Since: cut, Until: w.Until.UnixMilli(), Read: len(items), People: people,
		Objects: []ObjectChange{}, Sessions: []Session{}, Contributors: []Contributor{},
	}
	hidden := map[string]bool{}
	for _, h := range w.Hide {
		hidden[h] = true
		out.Hidden = append(out.Hidden, h)
	}

	activity := map[string]int{}
	var kept []timelineItem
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
		if it.user != "" {
			activity[it.user]++
		}
		if hidden[it.user] {
			continue
		}
		kept = append(kept, it)
	}
	// Oldest first: what an object became is decided by its last action, and a
	// session is extended by the next one.
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].time < kept[j].time })

	out.Objects = byObject(kept)
	out.Sessions = bySession(kept, w.Until)
	deleted := map[string]bool{}
	for _, o := range out.Objects {
		if o.Kind == ChangeDeleted {
			deleted[o.Type+"\x00"+o.ID] = true
		}
	}
	for i := range out.Sessions {
		for j := range out.Sessions[i].Objects {
			o := &out.Sessions[i].Objects[j]
			o.Gone = o.Kind != ChangeDeleted && deleted[o.Type+"\x00"+o.ID]
		}
	}
	for u, n := range activity {
		out.Contributors = append(out.Contributors, Contributor{Login: u, Count: n})
	}
	sort.Slice(out.Contributors, func(i, j int) bool {
		a, b := out.Contributors[i], out.Contributors[j]
		return a.Count > b.Count || a.Count == b.Count && a.Login < b.Login
	})

	if len(items) >= count && out.Oldest > cut {
		out.Partial = true
		out.Note = fmt.Sprintf("L'historique lu s'arrête au %s (%d actions lues) : ce qui a changé avant n'est pas compté.",
			time.UnixMilli(out.Oldest).Format("02/01 15:04"), len(items))
	}
	out.Buckets = buckets(kept, w.Since, w.Until, out.Partial, out.Oldest)
	return out
}

// byObject groups items, oldest first, by object, the most recently touched
// first.
func byObject(items []timelineItem) []ObjectChange {
	objects := map[string]*ObjectChange{}
	var order []string
	created := map[string]bool{}
	for _, it := range items {
		key := it.objType + "\x00" + it.id
		oc := objects[key]
		if oc == nil {
			oc = &ObjectChange{Type: it.objType, ID: it.id, Name: nonEmpty(it.name, it.id), Actions: []string{}, Users: []string{}}
			objects[key] = oc
			order = append(order, key)
		}
		oc.Count++
		oc.Last = it.time
		// The latest action decides whether the object is gone.
		if it.action == "DELETE" {
			oc.Kind = ChangeDeleted
		} else if oc.Kind == ChangeDeleted {
			oc.Kind = ""
		}
		if it.action == "CREATE" {
			created[key] = true
		}
		// Most recent first, and a word or a person met again moves to the
		// front.
		if word := actionWord(it.action); word != "" {
			oc.Actions = append([]string{word}, without(oc.Actions, word)...)
		}
		if it.user != "" {
			oc.Users = append([]string{it.user}, without(oc.Users, it.user)...)
		}
	}
	out := make([]ObjectChange, 0, len(order))
	for _, key := range order {
		oc := objects[key]
		if oc.Kind == "" {
			oc.Kind = ChangeChanged
			if created[key] {
				oc.Kind = ChangeCreated
			}
		}
		out = append(out, *oc)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last > out[j].Last })
	return out
}

// bySession cuts items, oldest first, into runs of one person's work, the
// most recent first. Two people working at once make two sessions that
// overlap in time; the list shows them one under the other, by when each
// ended.
func bySession(items []timelineItem, now time.Time) []Session {
	open := map[string]int{} // user → index of their running session
	var runs [][]timelineItem
	var last []int64
	for _, it := range items {
		i, ok := open[it.user]
		if ok && it.time-last[i] <= sessionGap.Milliseconds() {
			runs[i] = append(runs[i], it)
			last[i] = it.time
			continue
		}
		open[it.user] = len(runs)
		runs = append(runs, []timelineItem{it})
		last = append(last, it.time)
	}
	out := make([]Session, 0, len(runs))
	for _, run := range runs {
		s := Session{User: run[0].user, Start: run[0].time, End: run[len(run)-1].time, Count: len(run), Objects: byObject(run)}
		s.Day = dayLabel(time.UnixMilli(s.End), now)
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].End > out[j].End })
	return out
}

// buckets cuts the window in hours when it is a day or less, in days
// otherwise, on the local clock: a day is the user's day, not UTC's.
func buckets(items []timelineItem, since, until time.Time, partial bool, oldest int64) []Bucket {
	since, until = since.Local(), until.Local()
	hourly := until.Sub(since) <= 25*time.Hour
	var start time.Time
	if hourly {
		start = since.Truncate(time.Hour)
	} else {
		start = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.Local)
	}
	var out []Bucket
	for t := start; t.Before(until); {
		var next time.Time
		var label string
		if hourly {
			next = t.Add(time.Hour)
			label = fmt.Sprintf("%s, %d h", dayLabel(t, until), t.Hour())
		} else {
			next = t.AddDate(0, 0, 1)
			label = dayLabel(t, until)
		}
		out = append(out, Bucket{Start: t.UnixMilli(), End: next.UnixMilli(), Label: label,
			Unread: partial && next.UnixMilli() <= oldest})
		t = next
	}
	for _, it := range items {
		i := sort.Search(len(out), func(i int) bool { return out[i].End > it.time })
		if i < len(out) {
			out[i].Count++
		}
	}
	return out
}

var (
	frWeekdays = []string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}
	frMonths   = []string{"", "janvier", "février", "mars", "avril", "mai", "juin", "juillet",
		"août", "septembre", "octobre", "novembre", "décembre"}
)

// dayLabel names t's day as seen from now, on the local clock.
func dayLabel(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.Local) }
	switch d := day(now).Sub(day(t)); {
	case d <= 0:
		return "Aujourd'hui"
	case d <= 36*time.Hour:
		return "Hier"
	}
	label := fmt.Sprintf("%s %d %s", frWeekdays[t.Weekday()], t.Day(), frMonths[t.Month()])
	if t.Year() != now.Year() {
		label += fmt.Sprintf(" %d", t.Year())
	}
	return strings.ToUpper(label[:1]) + label[1:]
}

func without(list []string, drop string) []string {
	out := list[:0:0]
	for _, s := range list {
		if s != drop {
			out = append(out, s)
		}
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

// TimelineNewest is the time of the newest action a timeline read holds, on
// DSS's own clock, or zero when it holds none. A later read is compared with it
// rather than with this machine's clock, which may not agree with the server's.
func TimelineNewest(raw json.RawMessage) int64 {
	var newest int64
	items, _ := timelineItems(raw)
	for _, it := range items {
		newest = max(newest, it.time)
	}
	return newest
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
