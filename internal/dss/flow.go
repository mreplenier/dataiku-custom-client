package dss

import (
	"context"
	"sort"
	"strings"

	"dku/internal/model"
)

// flowGraphResponse is the payload of the flow graph endpoint.
//
// Nodes is a map keyed by object ref, and edges are implicit in each node's
// predecessors and successors rather than being listed separately. The map keys
// are what predecessors and successors refer to, so they — not the ref field —
// are the identity used when wiring edges.
type flowGraphResponse struct {
	Nodes map[string]flowNode `json:"nodes"`
}

type flowNode struct {
	Ref          string   `json:"ref"`
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	Predecessors []string `json:"predecessors"`
	Successors   []string `json:"successors"`

	// RecipeType is present on recipe nodes ("python", "sql_query", "sync"…)
	// and drives the node's colour and icon.
	RecipeType string `json:"recipeType"`

	// DatasetType is the connection or format type on dataset nodes.
	DatasetType string `json:"datasetType"`

	// How up to date the object is, and when it was last written.
	//
	// Read defensively, and not because the spelling is merely uncertain: this
	// is the same client-only endpoint as the rest of the payload, the field has
	// carried more than one name across DSS versions, and an object wrongly
	// marked up to date is worse than one left unmarked. Anything unrecognised
	// falls through to StateUnknown and the object is drawn as it was before the
	// state existed.
	BuildState     string `json:"buildState"`
	LastBuildState string `json:"lastBuildState"`
	State          string `json:"state"`
	LastBuiltOn    int64  `json:"lastBuiltOn"`
	LastBuildTime  int64  `json:"lastBuildTime"`
}

// buildState maps what the instance said onto what this client knows.
//
// Matched on substrings rather than against a fixed list, for the same reason
// nodeKindFromType is: DSS adds and renames states between versions, and a
// state spelled OUT_OF_DATE, OUTOFDATE or NEEDS_REBUILD all mean the one thing
// a person wants to know.
func buildState(values ...string) model.BuildState {
	for _, v := range values {
		u := strings.ToUpper(strings.ReplaceAll(v, "_", ""))
		switch {
		case u == "":
			continue
		case strings.Contains(u, "FAIL"), strings.Contains(u, "ERROR"), strings.Contains(u, "ABORT"):
			return model.StateFailed
		case strings.Contains(u, "OUTOFDATE"), strings.Contains(u, "NEEDSREBUILD"), strings.Contains(u, "NEEDSBUILD"):
			return model.StateOutOfDate
		case strings.Contains(u, "EMPTY"), strings.Contains(u, "NOTBUILT"), strings.Contains(u, "NEVERBUILT"):
			return model.StateEmpty
		case strings.Contains(u, "BUILT"), strings.Contains(u, "OK"), strings.Contains(u, "DONE"), strings.Contains(u, "UPTODATE"):
			return model.StateBuilt
		}
	}
	return model.StateUnknown
}

// nodeKindFromType maps a DSS graph node type onto the internal kind.
//
// The COMPUTABLE_ prefix marks data objects and RUNNABLE_ marks recipes and
// tasks. Unrecognised types are mapped by prefix rather than rejected: Dataiku
// adds node types between minor versions, and a new object type should render
// as a generic node instead of vanishing from the flow.
func nodeKindFromType(t string) model.NodeKind {
	switch t {
	case "COMPUTABLE_DATASET":
		return model.KindDataset
	case "COMPUTABLE_FOLDER":
		return model.KindManagedFolder
	case "COMPUTABLE_SAVED_MODEL":
		return model.KindSavedModel
	case "COMPUTABLE_STREAMING_ENDPOINT":
		return model.KindStreamingEndpoint
	case "COMPUTABLE_MODEL_EVALUATION_STORE":
		return model.KindModelEvaluationStore
	case "RUNNABLE_RECIPE", "RUNNABLE_IMPLICIT_RECIPE", "RUNNABLE_LABELING_TASK":
		return model.KindRecipe
	}
	switch {
	case strings.HasPrefix(t, "RUNNABLE_"):
		return model.KindRecipe
	case strings.HasPrefix(t, "COMPUTABLE_"):
		return model.KindDataset
	}
	return model.KindUnknown
}

// splitRef separates a foreign object reference into its project key and name.
// DSS writes cross-project references as PROJECTKEY.objectName; local ones
// carry no prefix. Project keys are uppercase alphanumeric with underscores,
// which is what makes the prefix safe to detect.
func splitRef(ref string) (projectKey, name string) {
	i := strings.Index(ref, ".")
	if i <= 0 {
		return "", ref
	}
	prefix := ref[:i]
	for _, r := range prefix {
		isUpper := r >= 'A' && r <= 'Z'
		isDigit := r >= '0' && r <= '9'
		if !isUpper && !isDigit && r != '_' {
			return "", ref
		}
	}
	return prefix, ref[i+1:]
}

// FlowGraph fetches a project's flow and converts it into the internal model.
//
// This endpoint is called by Dataiku's supported Python client but is absent
// from the published DSS 12 REST reference, so its response shape carries no
// stability contract across upgrades.
func (c *Client) FlowGraph(ctx context.Context, projectKey string) (*model.Graph, error) {
	var resp flowGraphResponse
	// The trailing slash is required; without it DSS answers 404.
	path := "/projects/" + escape(projectKey) + "/flow/graph/"
	if err := c.get(ctx, path, nil, &resp); err != nil {
		return nil, err
	}
	return buildGraph(projectKey, resp), nil
}

// buildGraph converts the API payload into a model graph. It is separated from
// the request so it can be tested against recorded payloads.
func buildGraph(projectKey string, resp flowGraphResponse) *model.Graph {
	// Deterministic node order: the layout breaks ties by index, so iterating
	// a map directly would make the layout differ between refreshes.
	keys := make([]string, 0, len(resp.Nodes))
	for k := range resp.Nodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	nodes := make([]model.Node, 0, len(keys))
	for _, k := range keys {
		n := resp.Nodes[k]
		foreignProject, name := splitRef(k)
		if n.Name != "" {
			name = n.Name
		}
		sub := n.RecipeType
		if sub == "" {
			sub = n.DatasetType
		}
		node := model.Node{
			ID:        k,
			Name:      name,
			Kind:      nodeKindFromType(n.Type),
			SubType:   sub,
			State:     buildState(n.BuildState, n.LastBuildState, n.State),
			LastBuilt: firstNonZero(n.LastBuiltOn, n.LastBuildTime),
		}
		// Only a reference to a *different* project makes the node foreign;
		// DSS sometimes prefixes local objects with their own project key.
		if foreignProject != "" && foreignProject != projectKey {
			node.ForeignProject = foreignProject
		}
		nodes = append(nodes, node)
	}

	// Build edges from successors, then add any predecessor relation that was
	// not already covered. DSS reports both directions and they should agree,
	// but deriving from one side only would silently drop an edge whenever they
	// do not, and a missing edge in a flow view is worse than a duplicate.
	type pair struct{ from, to string }
	seen := make(map[pair]bool)
	edges := make([]model.Edge, 0, len(keys)*2)
	add := func(from, to string) {
		p := pair{from, to}
		if seen[p] {
			return
		}
		seen[p] = true
		edges = append(edges, model.Edge{From: from, To: to})
	}
	for _, k := range keys {
		n := resp.Nodes[k]
		for _, s := range n.Successors {
			add(k, s)
		}
	}
	for _, k := range keys {
		n := resp.Nodes[k]
		for _, p := range n.Predecessors {
			add(p, k)
		}
	}

	return model.NewGraph(projectKey, nodes, edges)
}

// zoneResponse is one entry of the flow zones payload.
//
// Client-only endpoint: Dataiku's Python client reads it, the published REST
// reference does not describe it, and the field names have moved between
// versions. The alternate spellings below are read defensively for that reason —
// a zone this client cannot name is worse than no zones at all, because the
// graph would keep a band with no label on it.
type zoneResponse struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Color string     `json:"color"`
	Items []zoneItem `json:"items"`
}

// zoneItem is one object in a zone. objectId/objectType is the spelling the
// probe found; ref/id/name and type are accepted as fallbacks.
type zoneItem struct {
	ObjectID   string `json:"objectId"`
	ObjectType string `json:"objectType"`
	ProjectKey string `json:"projectKey"`

	Ref  string `json:"ref"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// ref rebuilds the key this item has in the flow graph, which is what the zone
// has to be matched against. A cross-project item carries its own project key
// and is referenced as PROJECTKEY.name, exactly as the graph spells it.
func (i zoneItem) ref(projectKey string) string {
	name := firstNonEmpty(i.ObjectID, i.Ref, i.ID, i.Name)
	if name == "" {
		return ""
	}
	if i.ProjectKey != "" && i.ProjectKey != projectKey {
		return i.ProjectKey + "." + name
	}
	return name
}

func firstNonZero(values ...int64) int64 {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// FlowZones returns a project's flow zones and the zone each object belongs to,
// keyed by the reference the flow graph uses.
//
// Client-only endpoint, with no stability contract; see the package comment.
func (c *Client) FlowZones(ctx context.Context, projectKey string) ([]model.Zone, map[string]string, error) {
	var resp []zoneResponse
	// As with the graph, the trailing slash is required.
	path := "/projects/" + escape(projectKey) + "/flow/zones/"
	if err := c.get(ctx, path, nil, &resp); err != nil {
		return nil, nil, err
	}
	zones, byRef := buildZones(projectKey, resp)
	return zones, byRef, nil
}

// buildZones converts the payload, and is separated from the request so it can
// be tested against recorded responses.
func buildZones(projectKey string, resp []zoneResponse) ([]model.Zone, map[string]string) {
	zones := make([]model.Zone, 0, len(resp))
	byRef := make(map[string]string)
	for _, z := range resp {
		id := firstNonEmpty(z.ID, z.Name)
		if id == "" {
			continue
		}
		name := firstNonEmpty(z.Name, z.ID)
		zones = append(zones, model.Zone{ID: id, Name: name, Color: z.Color})
		for _, item := range z.Items {
			if ref := item.ref(projectKey); ref != "" {
				// First zone wins. DSS holds an object in exactly one zone, so a
				// duplicate means the payload disagrees with itself, and picking
				// deterministically beats picking by map order.
				if _, seen := byRef[ref]; !seen {
					byRef[ref] = id
				}
			}
		}
	}
	return zones, byRef
}
