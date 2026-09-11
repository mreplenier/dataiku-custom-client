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
			ID:      k,
			Name:    name,
			Kind:    nodeKindFromType(n.Type),
			SubType: sub,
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
