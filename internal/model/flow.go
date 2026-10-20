// Package model holds the internal representation of Dataiku objects.
//
// These types are deliberately independent of the DSS REST payloads: the API
// shape varies between DSS versions and carries volatile fields we do not want
// leaking into layout, rendering or the git mirror. Adapters in internal/dss
// translate API responses into these types.
package model

// NodeKind distinguishes the two families of nodes a DSS flow contains.
// A flow alternates between them: datasets are produced and consumed by
// recipes, so any path through the graph visits the kinds in turn.
type NodeKind uint8

const (
	KindUnknown NodeKind = iota
	KindDataset
	KindRecipe
	KindManagedFolder
	KindSavedModel
	KindStreamingEndpoint
	KindModelEvaluationStore
)

func (k NodeKind) String() string {
	switch k {
	case KindDataset:
		return "dataset"
	case KindRecipe:
		return "recipe"
	case KindManagedFolder:
		return "managed_folder"
	case KindSavedModel:
		return "saved_model"
	case KindStreamingEndpoint:
		return "streaming_endpoint"
	case KindModelEvaluationStore:
		return "model_evaluation_store"
	}
	return "unknown"
}

// BuildState is how up to date an object is.
//
// It is the one thing a flow view can say that a diagram cannot: which of these
// tables actually holds what it claims to. DSS reports it per object, and
// anything it reports that this client does not recognise stays Unknown — an
// object left unmarked is honest, an object marked wrongly is not.
type BuildState uint8

const (
	StateUnknown   BuildState = iota
	StateEmpty                // never built, or built and then emptied
	StateBuilt                // built, and nothing upstream has changed since
	StateOutOfDate            // built, but something it depends on has moved on
	StateFailed               // the last build did not finish
)

func (s BuildState) String() string {
	switch s {
	case StateEmpty:
		return "empty"
	case StateBuilt:
		return "built"
	case StateOutOfDate:
		return "out_of_date"
	case StateFailed:
		return "failed"
	}
	return "unknown"
}

// Node is one vertex of the flow.
type Node struct {
	// ID is unique within a project and stable across fetches, so it is safe
	// to use as a selection anchor and as a cache key.
	ID   string
	Name string
	Kind NodeKind

	// SubType carries the specific flavour: for recipes the recipe type
	// ("python", "sql_query", "sync"...), for datasets the connection type
	// ("PostgreSQL", "Filesystem"...). Used for colour and icon choices.
	SubType string

	// Zone is the DSS flow zone this node belongs to, empty for the default
	// zone. Zones are rendered as background bands.
	Zone string

	// ForeignProject is set when the object lives in another project, which DSS
	// reports as a PROJECTKEY.name reference. Such nodes are read-only from
	// this project's point of view and are drawn differently, so that a flow
	// crossing a project boundary is obvious rather than surprising.
	ForeignProject string

	// State is how up to date the object is, and LastBuilt when it was last
	// written, in milliseconds since the epoch as DSS counts them — zero when
	// it never was, or when the instance did not say.
	State     BuildState
	LastBuilt int64

	// Details are the inspector's lines about this object, read with the flow
	// so that they are there the moment it is selected. Nil when the listing
	// that carries them was not read — for an object of another project, say.
	Details []Detail
}

// Detail is one line of what the inspector says about an object that the
// canvas cannot show — where a dataset lives, what it is for. Worked out in Go
// from the definition, so that the page prints lines rather than taking a
// definition apart.
type Detail struct {
	Label string `json:"label"`
	Value string `json:"value"`

	// Kind is "prose" for a sentence, which the page sets in the text font
	// rather than the one names are copied from. Empty otherwise.
	Kind string `json:"kind,omitempty"`
}

// Foreign reports whether the node belongs to another project.
func (n Node) Foreign() bool { return n.ForeignProject != "" }

// Zone is a DSS flow zone: a named grouping of objects that the project's
// authors made themselves, with a colour they chose. It is the one piece of
// structure in a flow that comes from people rather than from the dependency
// graph, which is why it is worth drawing even though it changes nothing about
// what depends on what.
type Zone struct {
	ID    string
	Name  string
	Color string // "#rrggbb" as DSS stores it; empty when the zone has none

	// Empty is a zone DSS holds nothing in at all — just created, or emptied.
	// Not the same as a zone with nothing in this graph: that one holds
	// objects the graph does not show, and is dropped.
	Empty bool
}

// Edge is a directed dependency: the object produced by From is consumed by To.
type Edge struct {
	From string // Node.ID
	To   string // Node.ID
}

// Graph is a whole project flow.
//
// Nodes is kept as a slice rather than a map so that iteration order is
// deterministic; that matters because layout ties are broken by index and we
// want the same flow to lay out identically between runs. index gives O(1)
// lookup by ID.
type Graph struct {
	ProjectKey string
	Nodes      []Node
	Edges      []Edge

	// Zones are the project's flow zones, in the order DSS reports them. It is
	// empty when the project has none, or when the zones could not be read —
	// they are decoration over a graph that is complete without them.
	Zones []Zone

	index map[string]int
}

// NewGraph builds a graph and its lookup index, dropping edges that reference
// unknown nodes. DSS occasionally reports edges to objects outside the project
// (cross-project flows); silently ignoring them keeps layout total rather than
// making every caller handle a partial graph.
func NewGraph(projectKey string, nodes []Node, edges []Edge) *Graph {
	g := &Graph{
		ProjectKey: projectKey,
		Nodes:      nodes,
		index:      make(map[string]int, len(nodes)),
	}
	for i, n := range nodes {
		g.index[n.ID] = i
	}
	g.Edges = make([]Edge, 0, len(edges))
	for _, e := range edges {
		_, okFrom := g.index[e.From]
		_, okTo := g.index[e.To]
		if okFrom && okTo {
			g.Edges = append(g.Edges, e)
		}
	}
	return g
}

// Node returns the node with the given ID.
func (g *Graph) Node(id string) (Node, bool) {
	i, ok := g.index[id]
	if !ok {
		return Node{}, false
	}
	return g.Nodes[i], true
}

// DefaultZoneID is how DSS names the zone every object without one is in.
const DefaultZoneID = "default"

// AttachZones records the project's zones and stamps each node with the zone it
// belongs to. byRef maps a node ID to a zone ID; anything it does not mention
// keeps an empty Zone, which is how DSS represents the default zone.
//
// Zones that end up with no node in this graph are dropped: DSS reports a
// project's zones whole, including ones holding only objects the flow graph does
// not show, and an empty band would be drawn over nothing. A zone that holds
// nothing at all is kept, marked Empty: it is a place someone made to put work
// in, and a flow that hid it gave no way to see it existed, let alone to move
// anything into it.
func (g *Graph) AttachZones(zones []Zone, byRef map[string]string) {
	used := make(map[string]bool, len(zones))
	// DSS lists objects of the default zone in no zone's items, so they would be
	// drawn in an anonymous box while the default zone itself — the one that
	// carries the name and colour someone gave it — sat apart as an empty one.
	// When the instance declares it, the unzoned objects are its members.
	defaultDeclared := false
	for _, z := range zones {
		if z.ID == DefaultZoneID {
			defaultDeclared = true
		}
	}
	for i := range g.Nodes {
		zoneID, ok := byRef[g.Nodes[i].ID]
		if !ok {
			if defaultDeclared && g.Nodes[i].ForeignProject == "" {
				g.Nodes[i].Zone = DefaultZoneID
				used[DefaultZoneID] = true
			}
			continue
		}
		g.Nodes[i].Zone = zoneID
		used[zoneID] = true
	}
	held := make(map[string]bool, len(zones))
	for _, zoneID := range byRef {
		held[zoneID] = true
	}
	g.Zones = g.Zones[:0]
	for _, z := range zones {
		switch {
		case used[z.ID]:
			z.Empty = false
			g.Zones = append(g.Zones, z)
		case !held[z.ID]:
			z.Empty = true
			g.Zones = append(g.Zones, z)
		}
	}
}

// Subset is the graph reduced to the given objects: the edges between them, and
// the zones that still hold something.
//
// What it is for is showing a lineage on its own. A lineage drawn in place
// answers where the path runs through the project; one laid out by itself
// answers what the path is, which on a real flow is unreadable otherwise —
// the lit objects are a hundred cards apart with everything between them
// greyed. The two are different questions and the second needs its own layout,
// not a filter over the first one's.
func (g *Graph) Subset(keep map[string]bool) *Graph {
	nodes := make([]Node, 0, len(keep))
	for _, n := range g.Nodes {
		if keep[n.ID] {
			nodes = append(nodes, n)
		}
	}
	sub := NewGraph(g.ProjectKey, nodes, g.Edges)
	used := make(map[string]bool, len(g.Zones))
	for _, n := range nodes {
		used[n.Zone] = true
	}
	for _, z := range g.Zones {
		if used[z.ID] {
			sub.Zones = append(sub.Zones, z)
		}
	}
	return sub
}

// Zone returns the zone with the given ID.
func (g *Graph) Zone(id string) (Zone, bool) {
	for _, z := range g.Zones {
		if z.ID == id {
			return z, true
		}
	}
	return Zone{}, false
}

// Index returns the position of a node in Nodes, or -1.
func (g *Graph) Index(id string) int {
	if i, ok := g.index[id]; ok {
		return i
	}
	return -1
}

// Successors returns the adjacency list keyed by node index, using indices
// rather than IDs because the layout passes are index-driven and hot.
func (g *Graph) Successors() [][]int {
	adj := make([][]int, len(g.Nodes))
	for _, e := range g.Edges {
		from, to := g.index[e.From], g.index[e.To]
		adj[from] = append(adj[from], to)
	}
	return adj
}

// Predecessors is the reverse adjacency list, keyed by node index.
func (g *Graph) Predecessors() [][]int {
	adj := make([][]int, len(g.Nodes))
	for _, e := range g.Edges {
		from, to := g.index[e.From], g.index[e.To]
		adj[to] = append(adj[to], from)
	}
	return adj
}
