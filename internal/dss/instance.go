package dss

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// Reading a whole instance: every project's graph, joined into one.
//
// DSS answers "what does this project depend on" and stops at the project
// border: an object another project owns comes back as a PROJECTKEY.name
// reference with no successors of its own. That is fine for drawing one
// project, and useless for any question asked of the instance — which is what
// the code search asks, since it has to know every recipe there is before it
// can read one.
//
// So this fetches every project's graph and joins them on the references DSS
// already spells. Nothing here is inferred: the link from SINISTRES.portefeuille
// into TARIFICATION exists because TARIFICATION's own graph reports it. What
// this adds is the rule for deciding which of the several copies of an object
// is the real one: the copy its owner reported, because that is the only one
// carrying a build state and a true type.
//
// The merged graph is laid out as a flow in its own right — one band per
// project — and was drawn that way for a while. The view is gone; the reading
// stayed, because the search needs it and because a graph that knows what the
// instance holds is worth more than the picture was.

// DefaultMaxProjects caps how many projects one instance view reads.
//
// Each project is one flow-graph round trip, and an instance with three hundred
// of them would spend a minute fetching a picture nobody can read anyway. The
// cap is not silent: whatever it leaves out is named in Lost.
const DefaultMaxProjects = 80

// InstanceOptions selects what the instance view covers.
type InstanceOptions struct {
	// Only restricts the view to these project keys. Empty means every project
	// the API key can read, up to Max.
	Only []string

	// Max overrides DefaultMaxProjects. Zero means the default.
	Max int
}

// InstanceFlow is one instance's projects merged into a single graph.
type InstanceFlow struct {
	Instance string `json:"instance"`

	// Projects are the ones actually read, in key order. They are the graph's
	// zones as well: at instance scale the grouping people need is the project,
	// and a project's own flow zones are a second level of grouping that would
	// only be legible once you are inside one.
	Projects []InstanceProject `json:"projects"`

	// Lost is every project this view does not hold, and why. A project missing
	// because the key cannot read it and a project missing because the cap was
	// reached are different facts, and both change what the picture means.
	Lost []LostProject `json:"lost,omitempty"`

	Graph *model.Graph `json:"-"`
}

// InstanceProject is one project in the view, with what it contributed.
type InstanceProject struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Datasets int    `json:"datasets"`
	Recipes  int    `json:"recipes"`

	// Others counts the objects that are neither: folders, saved models and the
	// rest, which have to be counted somewhere or the totals stop adding up.
	Others int `json:"others"`
}

// LostProject is a project the view could not include.
type LostProject struct {
	Key    string `json:"key"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`

	// Referenced is true when some project in the view depends on an object of
	// this one. Those are the losses that matter: a project left out that
	// nothing points at costs the picture nothing, while one that is pointed at
	// leaves dead ends on screen.
	Referenced bool `json:"referenced,omitempty"`
}

// InstanceFlow reads every project's graph and merges them.
//
// The graphs are independent reads, so they go together and the client's own
// concurrency limit is what keeps them from becoming a burst. A project whose
// graph cannot be read is recorded and skipped: an instance view missing one
// project out of forty is an answer, and refusing to draw anything because a
// project the user may not even care about is locked is not.
//
// Flow zones are deliberately not fetched. They would be a second round trip per
// project for a level of grouping this view replaces with the project itself.
func (c *Client) InstanceFlow(ctx context.Context, opts InstanceOptions) (*InstanceFlow, error) {
	all, err := c.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	wanted, out := selectProjects(all, opts)
	out.Instance = c.Instance().Name
	if len(wanted) == 0 {
		out.Graph = model.NewGraph("", nil, nil)
		return out, nil
	}

	graphs := make([]*model.Graph, len(wanted))
	errs := make([]error, len(wanted))
	var wg sync.WaitGroup
	for i, p := range wanted {
		wg.Add(1)
		go func(i int, key string) {
			defer wg.Done()
			graphs[i], errs[i] = c.FlowGraph(ctx, key)
		}(i, p.Key)
	}
	wg.Wait()

	read := make([]Project, 0, len(wanted))
	kept := make([]*model.Graph, 0, len(wanted))
	for i, p := range wanted {
		if errs[i] != nil {
			out.Lost = append(out.Lost, LostProject{
				Key: p.Key, Name: p.Name, Reason: readFailure(errs[i]),
			})
			continue
		}
		read = append(read, p)
		kept = append(kept, graphs[i])
	}

	out.Graph, out.Projects = MergeProjects(read, kept, all...)
	out.Lost = append(out.Lost, outsiders(out.Graph, read, out.Lost)...)
	markReferenced(out.Graph, out.Lost)
	sort.Slice(out.Lost, func(i, j int) bool { return out.Lost[i].Key < out.Lost[j].Key })
	return out, nil
}

// selectProjects applies Only and the cap, and reports what either left out.
func selectProjects(all []Project, opts InstanceOptions) ([]Project, *InstanceFlow) {
	out := &InstanceFlow{}
	byKey := make(map[string]Project, len(all))
	for _, p := range all {
		byKey[p.Key] = p
	}

	var wanted []Project
	if len(opts.Only) > 0 {
		seen := map[string]bool{}
		for _, key := range opts.Only {
			key = strings.TrimSpace(key)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			p, ok := byKey[key]
			if !ok {
				// Asked for by name and not in the listing: either it does not
				// exist or this key cannot see it, and from here those look the
				// same. Saying which would be guessing.
				out.Lost = append(out.Lost, LostProject{
					Key:    key,
					Reason: "absent de la liste des projets lisibles avec cette clé",
				})
				continue
			}
			wanted = append(wanted, p)
		}
		return wanted, out
	}

	max := opts.Max
	if max <= 0 {
		max = DefaultMaxProjects
	}
	if len(all) <= max {
		return all, out
	}
	// The listing is alphabetical, so the cut is alphabetical too — which is
	// arbitrary, and therefore said rather than quietly applied.
	for _, p := range all[max:] {
		out.Lost = append(out.Lost, LostProject{
			Key:  p.Key,
			Name: p.Name,
			Reason: fmt.Sprintf("au-delà du plafond de %d projets : cette instance en a %d, choisissez ceux à lire",
				max, len(all)),
		})
	}
	return all[:max], out
}

// readFailure turns a fetch error into something worth showing, keeping the two
// cases a reader acts on differently apart.
func readFailure(err error) string {
	switch {
	case IsForbidden(err):
		return "cette clé d'API n'a pas le droit de lire ce projet"
	case IsNotFound(err):
		return "projet listé mais sans flow lisible"
	}
	return "flow illisible : " + err.Error()
}

// MergeProjects stitches per-project graphs into one.
//
// It is separate from the fetching so it can be tested on hand-built graphs,
// which is where the rules that matter live: what an object's identity is across
// projects, and which copy of it wins.
func MergeProjects(projects []Project, graphs []*model.Graph, known ...Project) (*model.Graph, []InstanceProject) {
	names := make(map[string]string, len(projects))
	inView := make(map[string]bool, len(projects))
	for _, p := range projects {
		names[p.Key] = p.Name
		inView[p.Key] = true
	}
	// known is every project the instance has, read or not: a project left out
	// of the view is still a project, and an object of its is still its own.
	// Without it — in a test, or when the listing could not be read — any
	// uppercase prefix is taken at face value, which is what this used to do
	// everywhere.
	// knowsProjects is what makes it possible to tell a project key from a name
	// that merely looks like one. Without the listing — in a test, or when it
	// could not be read — any uppercase prefix is taken at face value, which is
	// all a single project's graph ever has to go on.
	knowsProjects := len(known) > 0
	referenced := make(map[string]bool, len(known))
	for _, p := range known {
		referenced[p.Key] = true
		if names[p.Key] == "" {
			names[p.Key] = p.Name
		}
	}

	// A node is identified instance-wide by its owner and its bare name, which
	// is exactly the PROJECTKEY.name spelling DSS already uses for the copies it
	// hands to other projects. Locally, the same object has no prefix, so the
	// two spellings have to be brought together before anything can be merged.
	type slot struct {
		node  model.Node
		owned bool // reported by the project that owns it, not by a consumer
	}
	slots := map[string]*slot{}
	var order []string

	// canon translates a graph's own node IDs into instance-wide ones, one map
	// per project, because the same bare name means different objects in two
	// projects.
	canon := make([]map[string]string, len(graphs))

	for gi, g := range graphs {
		if g == nil {
			continue
		}
		key := projects[gi].Key
		canon[gi] = make(map[string]string, len(g.Nodes))
		for _, n := range g.Nodes {
			owner, name := splitRef(n.ID)
			// splitRef accepts any uppercase prefix before the first dot,
			// because from one project's graph that is all there is to go on.
			// Here there is more: a prefix that names no project of this
			// instance is part of the object's own name, and attributing it
			// would mint a project — a band, a row, and a line in the panel
			// whose whole job is saying what is missing, all naming something
			// that does not exist.
			if owner == "" || (knowsProjects && !inView[owner] && !referenced[owner]) {
				owner, name = key, n.ID
			}
			ref := owner + "." + name
			canon[gi][n.ID] = ref

			n.ID = ref
			n.Project = owner
			n.Zone = owner
			// Nothing is foreign in a graph that holds every project — except an
			// object whose owner is not in the view, which is the one case where
			// "it lives elsewhere, and elsewhere is not on screen" is true.
			n.ForeignProject = ""
			if !inView[owner] {
				n.ForeignProject = owner
			}

			cur, seen := slots[ref]
			if !seen {
				slots[ref] = &slot{node: n, owned: owner == key}
				order = append(order, ref)
				continue
			}
			// The owner's copy replaces a consumer's placeholder: only the owner
			// reports the build state, the recipe type and the last build time.
			// The placeholder keeps its place in the order so that the layout
			// does not depend on which project happened to be read first.
			if owner == key && !cur.owned {
				cur.node, cur.owned = n, true
			}
		}
	}

	nodes := make([]model.Node, 0, len(order))
	for _, ref := range order {
		nodes = append(nodes, slots[ref].node)
	}

	type pair struct{ from, to string }
	seen := map[pair]bool{}
	var edges []model.Edge
	for gi, g := range graphs {
		if g == nil {
			continue
		}
		for _, e := range g.Edges {
			from, okFrom := canon[gi][e.From]
			to, okTo := canon[gi][e.To]
			if !okFrom || !okTo || seen[pair{from, to}] {
				continue
			}
			seen[pair{from, to}] = true
			edges = append(edges, model.Edge{From: from, To: to})
		}
	}

	// The instance graph belongs to no single project, and saying it belongs to
	// one would make every caller that falls back on ProjectKey address the
	// wrong instance object. Each node carries its own owner instead.
	merged := model.NewGraph("", nodes, edges)

	// Seeded from what was read rather than from what has nodes: a project read
	// and found empty is a project of this view, and one that appeared in
	// neither list would be a project nobody can tell was looked at.
	counts := map[string]*InstanceProject{}
	for _, p := range projects {
		name := p.Name
		if name == "" {
			name = p.Key
		}
		counts[p.Key] = &InstanceProject{Key: p.Key, Name: name}
	}
	for _, n := range merged.Nodes {
		p := counts[n.Project]
		if p == nil {
			p = &InstanceProject{Key: n.Project, Name: names[n.Project]}
			if p.Name == "" {
				p.Name = n.Project
			}
			counts[n.Project] = p
		}
		switch n.Kind {
		case model.KindDataset:
			p.Datasets++
		case model.KindRecipe:
			p.Recipes++
		default:
			p.Others++
		}
	}

	// One zone per project, in key order, so that the picture is the same from
	// one refresh to the next whatever order the fetches came back in. Project
	// bands carry no colour: DSS gives a flow zone the colour its authors chose,
	// and a project has none — inventing one would be the only made-up thing on
	// screen.
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	summary := make([]InstanceProject, 0, len(keys))
	for _, key := range keys {
		// Every owner with something to show gets a band, including one whose
		// own graph was never read: its objects are on screen and a band is what
		// says whose they are. A project read and found empty gets none — there
		// would be nothing inside it — but it is still counted below.
		if counts[key].Datasets+counts[key].Recipes+counts[key].Others > 0 {
			merged.Zones = append(merged.Zones, model.Zone{ID: key, Name: counts[key].Name})
		}
		// Only the ones actually read are projects *in* the view. The others
		// are dead ends, and they are reported as losses rather than counted
		// here — "3 projets lus" over two graphs would be the one number in
		// this answer that is not true.
		if inView[key] {
			summary = append(summary, *counts[key])
		}
	}
	return merged, summary
}

// outsiders are the projects the view points at without holding: an object of
// theirs is on screen, reached from a project that was read, but their own graph
// never was. They are a loss like any other and are named as one.
func outsiders(g *model.Graph, read []Project, already []LostProject) []LostProject {
	inView := make(map[string]bool, len(read))
	for _, p := range read {
		inView[p.Key] = true
	}
	// A project refused by the instance is already named, with the reason that
	// actually explains it. Naming it a second time as merely "not in the view"
	// would bury the reason under a weaker restatement of it.
	seen := make(map[string]bool, len(already))
	for _, l := range already {
		seen[l.Key] = true
	}
	var out []LostProject
	for _, n := range g.Nodes {
		if n.ForeignProject == "" || inView[n.ForeignProject] || seen[n.ForeignProject] {
			continue
		}
		seen[n.ForeignProject] = true
		out = append(out, LostProject{
			Key:    n.ForeignProject,
			Reason: "objets lus depuis un autre projet, mais ce projet n'est pas dans la vue",
		})
	}
	return out
}

// markReferenced flags the losses that leave a dead end on screen.
func markReferenced(g *model.Graph, lost []LostProject) {
	if len(lost) == 0 {
		return
	}
	referenced := map[string]bool{}
	for _, n := range g.Nodes {
		if n.ForeignProject != "" {
			referenced[n.ForeignProject] = true
		}
	}
	for i := range lost {
		lost[i].Referenced = referenced[lost[i].Key]
	}
}
