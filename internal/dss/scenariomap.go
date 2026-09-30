package dss

// The scenarios of a project, as a graph of what sets off what.
//
// On the instance measured, 95% of scenarios have no trigger of their own: they
// are subroutines another scenario runs, and one of them fires fifty-seven
// others. So "when does this run" is rarely answered by the scenario itself —
// it is answered by whoever runs it, or by the dataset whose change sets it
// off, and by whoever builds that dataset. That chain is what this reads.
//
// Two kinds of link, both declared in the settings and nothing else:
//
//   - a `run_scenario` step: A runs B;
//   - a dataset-change trigger: B watches X, and A names X among what it
//     builds, so A finishing is what sets B off — drawn A → X → B, because the
//     dataset is the reason and the reason is worth a node.
//
// And what the reading cannot see is said, never filled in. A step in Python
// can run any scenario it likes and declares none of them; a recursive build
// may rebuild datasets upstream of the one it names, and set off a trigger
// watching one of those. Neither is drawn, and the scenarios where the first
// is possible carry their own mark.

import (
	"fmt"
	"sort"

	"dku/internal/layout"
	"dku/internal/model"
)

// ScenarioMap is the project's scenarios and the links between them, laid out.
type ScenarioMap struct {
	Nodes  []MapNode `json:"nodes"`
	Links  []MapLink `json:"links"`
	Width  float64   `json:"width"`
	Height float64   `json:"height"`

	// Deps is each scenario's own links, by scenario id, for the inspector:
	// the same reading as the picture, put as lists.
	Deps map[string]*ScenarioDeps `json:"deps"`

	// Alone is the scenarios that neither run, nor are run by, nor set off,
	// nor are set off by another. Named rather than drawn: a column of a
	// hundred unconnected boxes says nothing a count does not.
	Alone []string `json:"alone"`
}

// MapNode is one box of the map.
type MapNode struct {
	// ID is "s:" plus a scenario id, or "d:" plus a flow ref: a scenario and a
	// dataset may share a name.
	ID    string `json:"id"`
	Kind  string `json:"kind"` // "scenario", "dataset" or "missing"
	Ref   string `json:"ref"`  // the scenario id or the flow ref
	Label string `json:"label"`

	// For a scenario: whether it is on, what sets it off in a few words — its
	// first trigger, or who runs it, since most have no trigger at all — and
	// whether it holds a step whose effect could not be read, one that may run
	// scenarios nobody declared.
	Active  bool   `json:"active,omitempty"`
	When    string `json:"when,omitempty"`
	Partial bool   `json:"partial,omitempty"`

	// Up and Down are every node this one depends on and every node that
	// depends on it, transitively: what a click lights, worked out here.
	Up   []string `json:"up"`
	Down []string `json:"down"`

	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// MapLink is one arrow of the map.
type MapLink struct {
	From string `json:"from"`
	To   string `json:"to"`

	// Kind is "runs" (a run_scenario step), "builds" (a scenario names a
	// dataset a trigger watches) or "watches" (that dataset sets the trigger
	// off).
	Kind string `json:"kind"`

	// Off is a link that is declared and does not fire: the step is disabled,
	// the trigger switched off, or the scenario at its start is inactive.
	Off bool `json:"off,omitempty"`

	Points []layout.Point `json:"points"`
}

// ScenarioDeps is one scenario's links, in both directions.
type ScenarioDeps struct {
	Calls       []Dep `json:"calls"`
	CalledBy    []Dep `json:"calledBy"`
	TriggeredBy []Dep `json:"triggeredBy"`
	Triggers    []Dep `json:"triggers"`

	// Sources are the datasets this scenario's triggers watch that no scenario
	// of the project builds: set off by a load, another project, or a hand.
	Sources []string `json:"sources"`

	// Missing are the scenarios a step runs that are not in this project's
	// listing — deleted, renamed, or in another project.
	Missing []string `json:"missing"`

	// Partial is a step whose effect could not be read: code, which may run
	// other scenarios without declaring them.
	Partial bool `json:"partial"`
}

// Dep is one link seen from one end: the scenario at the other end, and the
// dataset it goes through when it is a trigger.
type Dep struct {
	Scenario string `json:"scenario"`
	Name     string `json:"name"`
	Via      string `json:"via,omitempty"`
	Off      bool   `json:"off,omitempty"`
}

// MapScenarios reads the links between scenarios and lays them out. Pure, over
// the readings the listing already made.
func MapScenarios(views []*ScenarioView, opts layout.Options) *ScenarioMap {
	byID := map[string]*ScenarioView{}
	for _, v := range views {
		if v != nil {
			byID[v.ID] = v
		}
	}
	nameOf := func(id string) string {
		if v := byID[id]; v != nil && v.Name != "" {
			return v.Name
		}
		return id
	}

	out := &ScenarioMap{Deps: map[string]*ScenarioDeps{}, Nodes: []MapNode{}, Links: []MapLink{}, Alone: []string{}}
	deps := func(id string) *ScenarioDeps {
		d := out.Deps[id]
		if d == nil {
			d = &ScenarioDeps{Calls: []Dep{}, CalledBy: []Dep{}, TriggeredBy: []Dep{}, Triggers: []Dep{}, Sources: []string{}, Missing: []string{}}
			out.Deps[id] = d
		}
		return d
	}

	// Who builds what, among the datasets a trigger watches.
	builders := map[string][]string{}
	for _, v := range views {
		if v == nil {
			continue
		}
		deps(v.ID).Partial = v.Partial
		for _, ref := range v.Builds {
			builders[ref] = append(builders[ref], v.ID)
		}
	}

	type edge struct {
		from, to, kind string
		off            bool
	}
	var edges []edge
	seen := map[[3]string]bool{}
	add := func(from, to, kind string, off bool) {
		key := [3]string{from, to, kind}
		if seen[key] {
			return
		}
		seen[key] = true
		edges = append(edges, edge{from, to, kind, off})
	}
	missing := map[string]bool{}

	for _, v := range views {
		if v == nil {
			continue
		}
		for _, st := range v.Steps {
			for _, target := range st.Scenarios {
				off := !st.Enabled || !v.Active
				if byID[target] == nil {
					missing[target] = true
					deps(v.ID).Missing = appendOnce(deps(v.ID).Missing, target)
					add("s:"+v.ID, "x:"+target, "runs", off)
					continue
				}
				deps(v.ID).Calls = appendDep(deps(v.ID).Calls, Dep{Scenario: target, Name: nameOf(target), Off: off})
				deps(target).CalledBy = appendDep(deps(target).CalledBy, Dep{Scenario: v.ID, Name: nameOf(v.ID), Off: off})
				add("s:"+v.ID, "s:"+target, "runs", off)
			}
		}
		for _, t := range v.Triggers {
			for _, ref := range t.Datasets {
				off := !t.Active || !v.Active
				if len(builders[ref]) == 0 {
					deps(v.ID).Sources = appendOnce(deps(v.ID).Sources, ref)
				}
				add("d:"+ref, "s:"+v.ID, "watches", off)
				for _, b := range builders[ref] {
					// A scenario that builds what it watches does not set
					// itself off in a way worth an arrow back to itself.
					if b == v.ID {
						continue
					}
					src := byID[b]
					deps(v.ID).TriggeredBy = appendDep(deps(v.ID).TriggeredBy, Dep{Scenario: b, Name: nameOf(b), Via: ref, Off: off || !src.Active})
					deps(b).Triggers = appendDep(deps(b).Triggers, Dep{Scenario: v.ID, Name: nameOf(v.ID), Via: ref, Off: off || !src.Active})
					add("s:"+b, "d:"+ref, "builds", !src.Active)
				}
			}
		}
	}

	// The graph the layout reads: only what is linked.
	linked := map[string]bool{}
	for _, e := range edges {
		linked[e.from], linked[e.to] = true, true
	}
	// By index, not by pointer: the slice grows while it is filled.
	var gNodes []model.Node
	nodes := map[string]int{}
	addNode := func(n MapNode, kind model.NodeKind) {
		if _, dup := nodes[n.ID]; !linked[n.ID] || dup {
			return
		}
		nodes[n.ID] = len(out.Nodes)
		out.Nodes = append(out.Nodes, n)
		gNodes = append(gNodes, model.Node{ID: n.ID, Name: n.Label, Kind: kind})
	}
	sorted := append([]*ScenarioView(nil), views...)
	sort.Slice(sorted, func(i, j int) bool { return idOf(sorted[i]) < idOf(sorted[j]) })
	for _, v := range sorted {
		if v == nil {
			continue
		}
		if !linked["s:"+v.ID] {
			out.Alone = append(out.Alone, v.ID)
			continue
		}
		when := whenWords(v, out.Deps[v.ID])
		addNode(MapNode{ID: "s:" + v.ID, Kind: "scenario", Ref: v.ID, Label: nameOf(v.ID),
			Active: v.Active, When: when, Partial: v.Partial}, model.KindUnknown)
	}
	var refs []string
	for _, e := range edges {
		for _, id := range []string{e.from, e.to} {
			if len(id) > 2 && id[:2] == "d:" {
				refs = append(refs, id[2:])
			}
		}
	}
	sort.Strings(refs)
	for _, ref := range refs {
		addNode(MapNode{ID: "d:" + ref, Kind: "dataset", Ref: ref, Label: ref}, model.KindDataset)
	}
	var gone []string
	for id := range missing {
		gone = append(gone, id)
	}
	sort.Strings(gone)
	for _, id := range gone {
		addNode(MapNode{ID: "x:" + id, Kind: "missing", Ref: id, Label: id}, model.KindUnknown)
	}

	gEdges := make([]model.Edge, 0, len(edges))
	for _, e := range edges {
		gEdges = append(gEdges, model.Edge{From: e.from, To: e.to})
	}
	g := model.NewGraph("", gNodes, gEdges)

	// Up and Down, walked once per node over the same edges the picture draws.
	succ, pred := map[string][]string{}, map[string][]string{}
	for _, e := range edges {
		succ[e.from] = append(succ[e.from], e.to)
		pred[e.to] = append(pred[e.to], e.from)
	}
	for i := range out.Nodes {
		n := &out.Nodes[i]
		n.Up = reach(n.ID, pred)
		n.Down = reach(n.ID, succ)
	}

	res := layout.Compute(g, opts)
	for _, ln := range res.Nodes {
		if i, ok := nodes[ln.ID]; ok {
			n := &out.Nodes[i]
			n.X, n.Y, n.W, n.H = ln.X, ln.Y, ln.W, ln.H
		}
	}
	offOf := map[[2]string]bool{}
	kindOf := map[[2]string]string{}
	for _, e := range edges {
		offOf[[2]string{e.from, e.to}] = e.off
		kindOf[[2]string{e.from, e.to}] = e.kind
	}
	for _, le := range res.Edges {
		key := [2]string{le.From, le.To}
		pts := le.Points
		if le.Reversed {
			// The layout drew a back edge the other way round to keep the
			// layers acyclic; the arrow still points where the link does.
			pts = make([]layout.Point, len(le.Points))
			for i, p := range le.Points {
				pts[len(pts)-1-i] = p
			}
		}
		out.Links = append(out.Links, MapLink{From: le.From, To: le.To, Kind: kindOf[key], Off: offOf[key], Points: pts})
	}
	out.Width, out.Height = res.Width, res.Height
	return out
}

// whenWords is the line under a scenario's name on the map.
func whenWords(v *ScenarioView, d *ScenarioDeps) string {
	out := ""
	for _, t := range v.Triggers {
		if t.Active && t.Summary != "" {
			out = t.Summary
			break
		}
	}
	if out == "" && d != nil && len(d.CalledBy) > 0 {
		out = "lancé par " + d.CalledBy[0].Name
		if n := len(d.CalledBy) - 1; n > 0 {
			out += fmt.Sprintf(" et %d autre%s", n, plural(n))
		}
	}
	if out == "" {
		out = "sans déclencheur"
	}
	if !v.Active {
		out = "inactif · " + out
	}
	return out
}

func idOf(v *ScenarioView) string {
	if v == nil {
		return ""
	}
	return v.ID
}

func reach(from string, next map[string][]string) []string {
	seen := map[string]bool{from: true}
	queue := []string{from}
	out := []string{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range next[cur] {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
				queue = append(queue, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

func appendOnce(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func appendDep(list []Dep, d Dep) []Dep {
	for _, x := range list {
		if x.Scenario == d.Scenario && x.Via == d.Via {
			return list
		}
	}
	return append(list, d)
}
