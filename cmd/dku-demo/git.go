package main

// The project's Git history, demo side.
//
// DSS commits every save of a project into a repository of its own, and the
// client reads it to show what one save changed and what changed since a
// bundle. The demo keeps one too: seeded from the colleagues' edits the
// timeline already tells about — each with an older version of the recipe it
// touched — and grown by every save the demo answers. A bundle is a tag on a
// commit, as on a real instance.
//
// The answers are spelled as a DSS 12.6.6 design node spells them:
// /git/actions/log with entries, nextCommit and tags; /git/actions/diff with
// one unified patch per file.

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type demoCommit struct {
	id      string
	author  string
	time    time.Time
	message string
	// files is what the commit wrote: path → the content before and after.
	files map[string][2]string
	tags  []demoTag
}

// demoTag is a bundle's tag: built at its own time, from whatever commit was
// the newest then.
type demoTag struct {
	name string
	at   time.Time
}

func commitID(seed string) string {
	sum := sha1.Sum([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// commitFile records one save of one file, keeping the history in time order.
func (p *project) commitFile(author string, at time.Time, message, path, before, after string) *demoCommit {
	c := &demoCommit{
		id:     commitID(fmt.Sprintf("%s|%s|%d|%d", path, message, at.UnixNano(), len(p.commits))),
		author: author, time: at, message: message,
		files: map[string][2]string{path: {before, after}},
	}
	p.commits = append(p.commits, c)
	sort.SliceStable(p.commits, func(i, j int) bool { return p.commits[i].time.Before(p.commits[j].time) })
	return c
}

// seedGit writes the colleagues' recipe edits of the timeline as commits, each
// with the version it replaced, and tags a bundle a few days back.
func (p *project) seedGit(key string) {
	type edit struct {
		at   time.Time
		user string
	}
	byRecipe := map[string][]edit{}
	for _, e := range p.timeline {
		if e.ObjectType == "RECIPE" && e.Action == "EDIT" {
			byRecipe[e.ObjectID] = append(byRecipe[e.ObjectID], edit{time.UnixMilli(e.Time), e.User})
		}
	}
	for name, edits := range byRecipe {
		if p.recipeTypes[name] != "sql_query" {
			continue
		}
		// Newest first, walking back from the version on screen: each older
		// version is the newer one with one thing undone.
		sort.Slice(edits, func(i, j int) bool { return edits[i].at.After(edits[j].at) })
		after := p.payload(name)
		for i, e := range edits {
			before := olderVersion(after, name, i)
			p.commitFile(e.user, e.at, "Saved recipe: "+key+"."+name, "recipes/"+name+".sql", before, after)
			after = before
		}
	}
	// Every SQL recipe was created a few weeks ago, by someone: the first
	// commit of its file, holding the oldest version the edits walked back to.
	for _, ref := range p.order {
		if p.recipeTypes[ref] != "sql_query" {
			continue
		}
		first := p.payload(ref)
		for _, c := range p.commits {
			if f, ok := c.files["recipes/"+ref+".sql"]; ok {
				first = f[0]
				break
			}
		}
		at := time.Now().Add(-time.Duration(30*24+newRNG("created:"+ref).next(200)) * time.Hour)
		author := colleagues[newRNG("author:"+ref).next(len(colleagues))]
		p.commitFile(author, at, "Created recipe "+key+"."+ref, "recipes/"+ref+".sql", "", first)
	}
	p.seedScenarioGit(key)
	// Bundles built two days, nine days and four weeks ago: each from the
	// newest commit at that time, which is some other object's save for most
	// of them — the timeline has to place them between an object's saves.
	for _, days := range []int{2, 9, 28} {
		cut := time.Now().Add(-time.Duration(days*24) * time.Hour)
		for i := len(p.commits) - 1; i >= 0; i-- {
			if p.commits[i].time.Before(cut) {
				p.commits[i].tags = append(p.commits[i].tags, demoTag{"dss-bundle-" + key + "-" + cut.Format("20060102") + "_01", cut})
				break
			}
		}
	}
}

// seedScenarioGit writes each scenario's creation, and the colleague's edits
// the timeline tells about, as commits of its JSON file — and of its script,
// for a script-bodied one.
func (p *project) seedScenarioGit(key string) {
	edits := map[string][]time.Time{}
	editors := map[string][]string{}
	for _, e := range p.timeline {
		if e.ObjectType == "SCENARIO" && e.Action == "EDIT" {
			edits[e.ObjectID] = append(edits[e.ObjectID], time.UnixMilli(e.Time))
			editors[e.ObjectID] = append(editors[e.ObjectID], e.User)
		}
	}
	for _, id := range p.scenarioOrder {
		s := p.scenarios[id]
		after := scenarioFile(s.settings)
		for i, at := range edits[id] {
			before := olderScenario(s.settings, i)
			p.commitFile(editors[id][i], at, savedScenario(key, id), "scenarios/"+id+".json", before, after)
			after = before
		}
		at := time.Now().Add(-time.Duration(30*24+newRNG("created:"+id).next(200)) * time.Hour)
		author := colleagues[newRNG("author:"+id).next(len(colleagues))]
		c := p.commitFile(author, at, "Created scenario "+key+"."+id, "scenarios/"+id+".json", "", after)
		if s.servesPayload() {
			c.files["scenarios/"+id+".py"] = [2]string{"", s.payload}
		}
	}
}

// savedScenario is the message DSS commits a scenario's save under.
func savedScenario(key, id string) string {
	return fmt.Sprintf("Saved scenario %s.%s (id: %s)", key, id, id)
}

// scenarioFile is a scenario's settings as DSS writes them in the repository.
func scenarioFile(settings map[string]any) string {
	b, _ := json.MarshalIndent(settings, "", "  ")
	return string(b)
}

// olderScenario undoes something plausible on a scenario: the run condition a
// real instance's history is full of, or the last step, not yet added.
func olderScenario(settings map[string]any, step int) string {
	var m map[string]any
	json.Unmarshal([]byte(scenarioFile(settings)), &m)
	params, _ := m["params"].(map[string]any)
	steps, _ := params["steps"].([]any)
	switch {
	case len(steps) > 1 && step%2 == 1:
		params["steps"] = steps[:len(steps)-1]
	case len(steps) > 0:
		if st, ok := steps[len(steps)-1].(map[string]any); ok {
			st["runConditionType"] = "DISABLED"
		}
	default:
		m["active"] = !(m["active"] == true)
	}
	return scenarioFile(m)
}

// olderVersion undoes something plausible: a date moved, or a line added.
func olderVersion(sql, seed string, step int) string {
	lines := strings.Split(sql, "\n")
	if step%2 == 0 && strings.Contains(sql, "'2020-01-01'") {
		return strings.Replace(sql, "'2020-01-01'", "'2019-01-01'", 1)
	}
	// Drop one line of the body, never the first ones (the header comments).
	if len(lines) > 12 {
		at := 8 + newRNG(seed+strconv.Itoa(step)).next(len(lines)-10)
		return strings.Join(append(append([]string{}, lines[:at]...), lines[at+1:]...), "\n")
	}
	return sql + "\n-- version précédente"
}

// touches reports whether a commit wrote a path.
func (c *demoCommit) touches(path string) bool {
	_, ok := c.files[path]
	return ok
}

func (p *project) commitJSON(key string, c *demoCommit) map[string]any {
	out := map[string]any{
		"commit": c.id, "author": c.author, "message": c.message,
		"timestamp": c.time.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if len(c.tags) > 0 {
		tags := []map[string]any{}
		for _, t := range c.tags {
			tags = append(tags, map[string]any{
				"name": t.name, "shortName": t.name, "author": "api:demo",
				"message":   "Created Bundle for project " + key,
				"timestamp": t.at.UTC().Format("2006-01-02T15:04:05.000Z"),
			})
		}
		out["tags"] = tags
	}
	return out
}

// serveGit answers the two read endpoints of the project's repository.
func (p *project) serveGit(key string, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch {
	case strings.HasSuffix(r.URL.Path, "/git/actions/log"):
		count, _ := strconv.Atoi(q.Get("count"))
		if count <= 0 {
			count = 20
		}
		path, start := q.Get("path"), q.Get("startCommit")
		entries := []map[string]any{}
		next := ""
		started := start == ""
		for i := len(p.commits) - 1; i >= 0; i-- {
			c := p.commits[i]
			if !started {
				started = c.id == start
				if !started {
					continue
				}
			}
			if path != "" && !c.touches(path) {
				continue
			}
			if len(entries) == count {
				next = c.id
				break
			}
			entries = append(entries, p.commitJSON(key, c))
		}
		out := map[string]any{"entries": entries}
		if next != "" {
			out["nextCommit"] = next
		}
		json.NewEncoder(w).Encode(out)
	case strings.HasSuffix(r.URL.Path, "/git/actions/diff"):
		from, to := p.commitByID(q.Get("commitFrom")), p.commitByID(q.Get("commitTo"))
		if from == nil || (q.Get("commitTo") != "" && to == nil) {
			http.Error(w, `{"message":"commit inconnu"}`, http.StatusNotFound)
			return
		}
		var files map[string][2]string
		if to == nil {
			files = from.files
		} else {
			files = p.between(from, to)
		}
		out := map[string]any{"commitFrom": p.commitJSON(key, from), "entries": patchEntries(files)}
		if to != nil {
			out["commitTo"] = p.commitJSON(key, to)
		}
		json.NewEncoder(w).Encode(out)
	default:
		http.NotFound(w, r)
	}
}

func (p *project) commitByID(id string) *demoCommit {
	for _, c := range p.commits {
		if c.id == id {
			return c
		}
	}
	return nil
}

// between is each file as it was after from and as it is after to.
func (p *project) between(from, to *demoCommit) map[string][2]string {
	out := map[string][2]string{}
	for _, c := range p.commits {
		if !c.time.After(from.time) || c.time.After(to.time) {
			continue
		}
		for path, v := range c.files {
			prev, seen := out[path]
			if !seen {
				prev[0] = v[0]
			}
			out[path] = [2]string{prev[0], v[1]}
		}
	}
	return out
}

func patchEntries(files map[string][2]string) []map[string]any {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := []map[string]any{}
	for _, path := range paths {
		v := files[path]
		if v[0] == v[1] {
			continue
		}
		patch, added, removed := unifiedPatch(v[0], v[1])
		out = append(out, map[string]any{
			"changeType": "MODIFY", "oldPath": path, "newPath": path,
			"fileChange": map[string]any{"patch": patch, "addedLines": added, "removedLines": removed},
		})
	}
	return out
}

// unifiedPatch is git's unified diff with three lines of context, from a plain
// longest common subsequence: the files are one recipe each.
func unifiedPatch(before, after string) ([]string, int, int) {
	// An empty side is no line at all, as git has it for a creation
	// (@@ -0,0 +1,N @@), not one empty line removed.
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}
	a, b := lines(before), lines(after)
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	type op struct {
		kind byte
		text string
		ai   int // line in a, 1-based, before the op
		bi   int
	}
	var ops []op
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], i + 1, j + 1})
			i, j = i+1, j+1
		case j == len(b) || (i < len(a) && lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i], i + 1, j + 1})
			i++
		default:
			ops = append(ops, op{'+', b[j], i + 1, j + 1})
			j++
		}
	}
	// Every line within three of a change is kept; each run of kept lines is
	// a hunk.
	const ctx = 3
	keep := make([]bool, len(ops))
	for k, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for m := max(0, k-ctx); m <= min(len(ops)-1, k+ctx); m++ {
			keep[m] = true
		}
	}
	var out []string
	added, removed := 0, 0
	for k := 0; k < len(ops); {
		if !keep[k] {
			k++
			continue
		}
		start := k
		for k < len(ops) && keep[k] {
			k++
		}
		oldLen, newLen := 0, 0
		var body []string
		for _, o := range ops[start:k] {
			body = append(body, string(o.kind)+o.text)
			switch o.kind {
			case ' ':
				oldLen++
				newLen++
			case '-':
				oldLen++
				removed++
			case '+':
				newLen++
				added++
			}
		}
		out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", ops[start].ai, oldLen, ops[start].bi, newLen))
		out = append(out, body...)
	}
	return out, added, removed
}
