package dss

import (
	"encoding/json"
	"testing"

	"dku/internal/model"
)

// graphOf builds a project graph from a flow-graph payload, as the fetch would.
func graphOf(t *testing.T, key, payload string) *model.Graph {
	t.Helper()
	var resp flowGraphResponse
	if err := json.Unmarshal([]byte(payload), &resp); err != nil {
		t.Fatalf("unmarshal %s: %v", key, err)
	}
	return buildGraph(key, resp)
}

// SOURCE owns a table; CONSUMER reads it, and DSS reports it there as
// SOURCE.clients with no producer of its own. The two graphs only become one
// flow if the same object is recognised under both spellings.
const sourcePayload = `{"nodes":{
  "clients": {"ref":"clients","type":"COMPUTABLE_DATASET","datasetType":"PostgreSQL",
              "buildState":"BUILT","lastBuiltOn":1700000000000,"successors":[]}
}}`

const consumerPayload = `{"nodes":{
  "SOURCE.clients": {"ref":"SOURCE.clients","type":"COMPUTABLE_DATASET","name":"clients",
                     "successors":["compute_actifs"]},
  "compute_actifs": {"ref":"compute_actifs","type":"RUNNABLE_RECIPE","recipeType":"sql_query",
                     "predecessors":["SOURCE.clients"],"successors":["actifs"]},
  "actifs":         {"ref":"actifs","type":"COMPUTABLE_DATASET","predecessors":["compute_actifs"]}
}}`

func TestMergeJoinsProjectsOnTheirSharedObject(t *testing.T) {
	g, _ := MergeProjects(
		[]Project{{Key: "SOURCE", Name: "Source"}, {Key: "CONSUMER", Name: "Consumer"}},
		[]*model.Graph{
			graphOf(t, "SOURCE", sourcePayload),
			graphOf(t, "CONSUMER", consumerPayload),
		},
	)

	// Three objects, not four: the shared table is one node, though two graphs
	// reported it.
	if got := len(g.Nodes); got != 3 {
		t.Fatalf("node count = %d, want 3 (clients once, compute_actifs, actifs)", got)
	}
	shared, ok := g.Node("SOURCE.clients")
	if !ok {
		t.Fatal("the shared table is not in the merged graph under its instance-wide ref")
	}
	// The owner's copy is the one kept: only it carries the build state.
	if shared.State != model.StateBuilt || shared.LastBuilt == 0 {
		t.Errorf("shared node = %+v, want the owner's copy with its build state", shared)
	}
	if shared.Project != "SOURCE" {
		t.Errorf("owner = %q, want SOURCE", shared.Project)
	}
	if shared.Foreign() {
		t.Error("an object whose project is in the view is not foreign")
	}

	// And the dependency now crosses the project border.
	var crossed bool
	for _, e := range g.Edges {
		if e.From == "SOURCE.clients" && e.To == "CONSUMER.compute_actifs" {
			crossed = true
		}
	}
	if !crossed {
		t.Errorf("no edge from SOURCE.clients into CONSUMER: edges = %+v", g.Edges)
	}
}

// Merging must not depend on which fetch came back first: the owner's copy wins
// whether it was read before or after the consumer's placeholder.
func TestOwnerCopyWinsWhicheverProjectIsReadFirst(t *testing.T) {
	for _, order := range []struct {
		name     string
		projects []Project
		graphs   []*model.Graph
	}{
		{"owner first",
			[]Project{{Key: "SOURCE"}, {Key: "CONSUMER"}},
			[]*model.Graph{graphOf(t, "SOURCE", sourcePayload), graphOf(t, "CONSUMER", consumerPayload)}},
		{"consumer first",
			[]Project{{Key: "CONSUMER"}, {Key: "SOURCE"}},
			[]*model.Graph{graphOf(t, "CONSUMER", consumerPayload), graphOf(t, "SOURCE", sourcePayload)}},
	} {
		t.Run(order.name, func(t *testing.T) {
			g, _ := MergeProjects(order.projects, order.graphs)
			n, ok := g.Node("SOURCE.clients")
			if !ok {
				t.Fatal("shared table missing")
			}
			if n.State != model.StateBuilt {
				t.Errorf("state = %v, want the owner's BUILT", n.State)
			}
			if n.SubType != "PostgreSQL" {
				t.Errorf("subType = %q, want the owner's PostgreSQL", n.SubType)
			}
		})
	}
}

// A project nobody read still leaves its objects on screen, and they have to say
// so rather than passing for ordinary nodes.
func TestObjectOfAProjectOutsideTheViewStaysForeign(t *testing.T) {
	g, projects := MergeProjects(
		[]Project{{Key: "CONSUMER", Name: "Consumer"}},
		[]*model.Graph{graphOf(t, "CONSUMER", consumerPayload)},
	)
	n, ok := g.Node("SOURCE.clients")
	if !ok {
		t.Fatal("the referenced object should still be drawn")
	}
	if n.ForeignProject != "SOURCE" {
		t.Errorf("foreign = %q, want SOURCE — its project is not in the view", n.ForeignProject)
	}

	lost := outsiders(g, []Project{{Key: "CONSUMER"}}, nil)
	if len(lost) != 1 || lost[0].Key != "SOURCE" {
		t.Fatalf("lost = %+v, want SOURCE named as pointed at but not held", lost)
	}
	markReferenced(g, lost)
	if !lost[0].Referenced {
		t.Error("a loss the view points at must be marked as such")
	}

	// And a project that was never read is not one of the view's projects,
	// however many of its objects are on screen.
	if len(projects) != 1 || projects[0].Key != "CONSUMER" {
		t.Fatalf("projects = %+v, want only the one that was read", projects)
	}
	if projects[0].Datasets != 1 || projects[0].Recipes != 1 {
		t.Errorf("CONSUMER = %+v, want 1 dataset and 1 recipe", projects[0])
	}
	// It still gets a band, because its objects need one to say whose they are.
	if len(g.Zones) != 2 {
		t.Errorf("zones = %+v, want a band for SOURCE too", g.Zones)
	}
}

// Two projects may each hold a table of the same name; they are not the same
// table and must not be merged into one node.
func TestSameNameInTwoProjectsStaysTwoObjects(t *testing.T) {
	const payload = `{"nodes":{"clients":{"ref":"clients","type":"COMPUTABLE_DATASET"}}}`
	g, _ := MergeProjects(
		[]Project{{Key: "A"}, {Key: "B"}},
		[]*model.Graph{graphOf(t, "A", payload), graphOf(t, "B", payload)},
	)
	if len(g.Nodes) != 2 {
		t.Fatalf("node count = %d, want 2: A.clients and B.clients are different tables", len(g.Nodes))
	}
	if _, ok := g.Node("A.clients"); !ok {
		t.Error("A.clients missing")
	}
	if _, ok := g.Node("B.clients"); !ok {
		t.Error("B.clients missing")
	}
}

// The bands are the projects, in a fixed order, so the picture does not move
// between refreshes.
func TestProjectsBecomeZonesInKeyOrder(t *testing.T) {
	g, _ := MergeProjects(
		[]Project{{Key: "CONSUMER", Name: "Consumer"}, {Key: "SOURCE", Name: "Source"}},
		[]*model.Graph{graphOf(t, "CONSUMER", consumerPayload), graphOf(t, "SOURCE", sourcePayload)},
	)
	if len(g.Zones) != 2 || g.Zones[0].ID != "CONSUMER" || g.Zones[1].ID != "SOURCE" {
		t.Fatalf("zones = %+v, want one per project in key order", g.Zones)
	}
	if g.Zones[1].Name != "Source" {
		t.Errorf("zone name = %q, want the project's display name", g.Zones[1].Name)
	}
	if g.Zones[0].Color != "" {
		t.Error("a project band carries no colour: DSS gives projects none, and inventing one would be the only made-up thing on screen")
	}
	for _, n := range g.Nodes {
		if n.Zone != n.Project {
			t.Errorf("%s: zone = %q, want its project %q", n.ID, n.Zone, n.Project)
		}
	}
}

// Asking for a project the key cannot see is a fact worth returning, not an
// empty view.
func TestSelectionNamesWhatItCouldNotFind(t *testing.T) {
	all := []Project{{Key: "A"}, {Key: "B"}}
	wanted, out := selectProjects(all, InstanceOptions{Only: []string{"A", "GHOST", "A"}})
	if len(wanted) != 1 || wanted[0].Key != "A" {
		t.Fatalf("wanted = %+v, want A once", wanted)
	}
	if len(out.Lost) != 1 || out.Lost[0].Key != "GHOST" {
		t.Fatalf("lost = %+v, want GHOST named", out.Lost)
	}
}

func TestCapIsReportedRatherThanSilent(t *testing.T) {
	all := make([]Project, 5)
	for i := range all {
		all[i] = Project{Key: string(rune('A' + i))}
	}
	wanted, out := selectProjects(all, InstanceOptions{Max: 3})
	if len(wanted) != 3 {
		t.Fatalf("wanted %d projects, want 3", len(wanted))
	}
	if len(out.Lost) != 2 {
		t.Fatalf("lost = %+v, want the two left out named", out.Lost)
	}
}

// A project the instance refused is named once, with the reason that explains
// it — not twice, the second time with a weaker one.
func TestARefusedProjectIsNotAlsoReportedAsAbsent(t *testing.T) {
	g, _ := MergeProjects(
		[]Project{{Key: "CONSUMER"}},
		[]*model.Graph{graphOf(t, "CONSUMER", consumerPayload)},
	)
	already := []LostProject{{Key: "SOURCE", Reason: "cette clé d'API n'a pas le droit de lire ce projet"}}
	if extra := outsiders(g, []Project{{Key: "CONSUMER"}}, already); len(extra) != 0 {
		t.Errorf("outsiders = %+v, want nothing: SOURCE is already named", extra)
	}
}

// A prefix that looks like a project key but names no project of this instance
// is part of the object's own name. Taking it at face value used to mint a
// project: a band, a row, and a line in the panel whose whole job is saying
// what is missing — all naming something that does not exist.
func TestAnUnknownPrefixIsNotAProject(t *testing.T) {
	const payload = `{"nodes":{
      "ARCHIVE.clients": {"ref":"ARCHIVE.clients","type":"COMPUTABLE_DATASET"}
    }}`
	all := []Project{{Key: "A", Name: "A"}}
	g, projects := MergeProjects(all, []*model.Graph{graphOf(t, "A", payload)}, all...)

	n, ok := g.Node("A.ARCHIVE.clients")
	if !ok {
		t.Fatalf("nodes = %+v, want the object owned by A under its own name", g.Nodes)
	}
	if n.Project != "A" || n.Foreign() {
		t.Errorf("node = %+v, want A's own object", n)
	}
	if len(projects) != 1 || projects[0].Key != "A" {
		t.Fatalf("projects = %+v, want A alone", projects)
	}
	if lost := outsiders(g, all, nil); len(lost) != 0 {
		t.Errorf("lost = %+v, want nothing: ARCHIVE is not a project", lost)
	}
}

// Without the instance's project listing there is nothing to check a prefix
// against, and a cross-project reference has to be read as one — which is all a
// single project's graph ever has to go on.
func TestWithoutTheListingAPrefixIsStillTakenAsAProject(t *testing.T) {
	g, _ := MergeProjects(
		[]Project{{Key: "CONSUMER"}},
		[]*model.Graph{graphOf(t, "CONSUMER", consumerPayload)},
	)
	if _, ok := g.Node("SOURCE.clients"); !ok {
		t.Errorf("nodes = %+v, want the borrowed object under its own project", g.Nodes)
	}
}

// A project that was read and turned out to be empty is a project of this view.
// Counted nowhere, it would be a project nobody can tell was looked at.
func TestAProjectReadAndFoundEmptyIsStillCounted(t *testing.T) {
	all := []Project{{Key: "A", Name: "A"}, {Key: "EMPTY", Name: "Vide"}}
	g, projects := MergeProjects(all, []*model.Graph{
		graphOf(t, "A", `{"nodes":{"clients":{"ref":"clients","type":"COMPUTABLE_DATASET"}}}`),
		model.NewGraph("EMPTY", nil, nil),
	}, all...)

	if len(projects) != 2 {
		t.Fatalf("projects = %+v, want both — one of them empty", projects)
	}
	var empty *InstanceProject
	for i := range projects {
		if projects[i].Key == "EMPTY" {
			empty = &projects[i]
		}
	}
	if empty == nil {
		t.Fatal("the empty project is missing from the summary")
	}
	if empty.Datasets+empty.Recipes+empty.Others != 0 {
		t.Errorf("EMPTY = %+v, want nothing counted in it", *empty)
	}
	// And no band, because there would be nothing inside it.
	if len(g.Zones) != 1 || g.Zones[0].ID != "A" {
		t.Errorf("zones = %+v, want a band only for the project that has objects", g.Zones)
	}
}
