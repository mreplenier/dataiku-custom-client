package dss

// Deleting objects.
//
// This is the one action in this client that cannot be undone, and the only one
// whose consequences reach objects nobody named. So it is split in two, and the
// split is the point: a plan, which reads and writes nothing, and an execution,
// which is handed exactly what the plan described.
//
// The plan exists because "delete this dataset" is never the whole of what was
// meant, and never the whole of what happens:
//
//   The recipe that writes it has to go too. A recipe with no output is not a
//   recipe DSS can open, so deleting a dataset without it leaves a broken object
//   in the flow — and it is the one object nobody thinks to look for.
//
//   The recipes that *read* it break, and they are not deleted. That is the
//   right behaviour, and it is also the thing worth knowing before rather than
//   after, because it is how a deletion in one corner of a project stops a build
//   in another.
//
//   The data is a separate question from the definition. A managed dataset owns
//   its table; deleting the definition alone leaves a table nobody can see from
//   DSS, and dropping the table of a dataset that merely *reads* someone else's
//   table would destroy data this project does not own. So the option is offered
//   for the first case and withheld for the second.

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"dku/internal/model"
)

// Removal is what deleting a set of objects would actually do.
type Removal struct {
	// Objects is what goes, in the order it has to go in.
	Objects []RemovalItem `json:"objects"`

	// Breaks is what survives and stops working: recipes that read something
	// being deleted. They are listed, never deleted — a recipe is somebody's
	// code, and the reach of a deletion should stop where someone's work starts.
	Breaks []Broken `json:"breaks,omitempty"`

	// Orphans are datasets that would be left with nothing writing them, because
	// a recipe was named for deletion and its output was not. Not an error: an
	// orphaned dataset still holds its data, which is sometimes exactly the
	// point of deleting the recipe.
	Orphans []string `json:"orphans,omitempty"`

	// Data says whether anything here owns data that could be dropped with it,
	// which is what decides whether the question is worth asking at all.
	Data []string `json:"data,omitempty"`
}

// RemovalItem is one object about to be deleted.
type RemovalItem struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
	Kind string `json:"kind"` // dataset, recipe

	// Managed and Address describe the data behind a dataset: whether DSS owns
	// it, and where it is. Both are shown, because "supprimer aussi la table"
	// should name the table.
	Managed bool   `json:"managed,omitempty"`
	Address string `json:"address,omitempty"`

	// Why is empty for an object that was asked for, and says why for one the
	// plan added.
	Why string `json:"why,omitempty"`
}

// Broken is a recipe left reading something that will not be there.
type Broken struct {
	Ref   string   `json:"ref"`
	Name  string   `json:"name"`
	Reads []string `json:"reads"`
}

// PlanRemoval works out the whole of what deleting these objects means.
//
// It reads the flow and the dataset listing, and writes nothing.
func (c *Client) PlanRemoval(ctx context.Context, projectKey string, refs []string) (*Removal, error) {
	refs = uniqueNames(refs)
	if len(refs) == 0 {
		return nil, fmt.Errorf("aucun objet à supprimer")
	}
	graph, err := c.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	byRef := map[string]*model.Node{}
	for i := range graph.Nodes {
		byRef[graph.Nodes[i].ID] = &graph.Nodes[i]
	}
	up, down := adjacency(graph)

	set := map[string]bool{}
	asked := map[string]bool{}
	for _, ref := range refs {
		node := byRef[ref]
		if node == nil {
			return nil, fmt.Errorf("%s n'est pas dans le flow de ce projet", ref)
		}
		if node.ForeignProject != "" {
			return nil, fmt.Errorf("%s appartient au projet %s : il se supprime depuis là-bas", node.Name, node.ForeignProject)
		}
		if kindOf(node.Kind) == "" {
			return nil, fmt.Errorf("ce client ne sait supprimer que des datasets et des recipes ; %s est un %s", node.Name, node.Kind)
		}
		set[ref] = true
		asked[ref] = true
	}

	// The recipes that would be left writing nothing. Pulled in rather than
	// merely reported: DSS cannot open a recipe with no output, so leaving one
	// behind is leaving something broken that is also invisible.
	for ref := range asked {
		if byRef[ref].Kind != model.KindDataset {
			continue
		}
		for _, writer := range up[ref] {
			if byRef[writer] == nil || byRef[writer].Kind != model.KindRecipe || set[writer] {
				continue
			}
			if allIn(down[writer], set) {
				set[writer] = true
			}
		}
	}

	out := &Removal{}
	settings := c.datasetsByName(ctx, projectKey)

	// Recipes first, then datasets: deleting a dataset a recipe still writes
	// leaves that recipe pointing at nothing for as long as the loop runs, and
	// an interrupted deletion should leave the flow in the better of the two
	// states rather than the worse one.
	for _, pass := range []model.NodeKind{model.KindRecipe, model.KindDataset} {
		for _, node := range graph.Nodes {
			if !set[node.ID] || node.Kind != pass {
				continue
			}
			item := RemovalItem{Ref: node.ID, Name: node.Name, Kind: kindOf(node.Kind)}
			if !asked[node.ID] {
				item.Why = "sans lui, plus rien n'écrirait ce qui est supprimé"
			}
			if s := settings[node.Name]; s != nil && node.Kind == model.KindDataset {
				item.Managed = s.Managed
				item.Address = address(s)
				if s.Managed && item.Address != "" {
					out.Data = append(out.Data, item.Address)
				}
			}
			out.Objects = append(out.Objects, item)
		}
	}

	// What survives, and stops working.
	broken := map[string]*Broken{}
	for ref := range set {
		if byRef[ref].Kind != model.KindDataset {
			continue
		}
		for _, reader := range down[ref] {
			if set[reader] || byRef[reader] == nil {
				continue
			}
			b := broken[reader]
			if b == nil {
				b = &Broken{Ref: reader, Name: byRef[reader].Name}
				broken[reader] = b
			}
			b.Reads = append(b.Reads, byRef[ref].Name)
		}
	}
	// Walked in graph order so the list reads the same way twice.
	for _, node := range graph.Nodes {
		if b := broken[node.ID]; b != nil {
			out.Breaks = append(out.Breaks, *b)
		}
	}

	// And what is left with nothing writing it.
	for _, node := range graph.Nodes {
		if set[node.ID] || node.Kind != model.KindDataset {
			continue
		}
		writers := up[node.ID]
		if len(writers) > 0 && allIn(writers, set) {
			out.Orphans = append(out.Orphans, node.Name)
		}
	}
	return out, nil
}

// Remove deletes what a plan described, and returns what it got through before
// any failure.
//
// dropData only ever reaches a managed dataset. A caller asking to drop the data
// of a dataset that reads a table this project does not own is asking for
// something this client will not do, and the check is here rather than in the
// panel because the panel is not the only way in.
func (c *Client) Remove(ctx context.Context, projectKey string, items []RemovalItem, dropData bool) ([]string, error) {
	done := make([]string, 0, len(items))
	for _, item := range items {
		var err error
		switch item.Kind {
		case "recipe":
			err = c.DeleteRecipe(ctx, projectKey, item.Name)
		case "dataset":
			err = c.DeleteDataset(ctx, projectKey, item.Name, dropData && item.Managed)
		default:
			err = fmt.Errorf("%s : ce client ne sait supprimer que des datasets et des recipes", item.Name)
		}
		if err != nil {
			// Not found is the state that was being asked for. Someone else
			// deleting it first is not a failure of this deletion.
			if IsNotFound(err) {
				done = append(done, item.Name)
				continue
			}
			return done, fmt.Errorf("suppression de %s: %w", item.Name, err)
		}
		done = append(done, item.Name)
	}
	return done, nil
}

// DeleteDataset removes a dataset's definition, and optionally its data.
func (c *Client) DeleteDataset(ctx context.Context, projectKey, name string, dropData bool) error {
	q := url.Values{}
	if dropData {
		q.Set("dropData", "true")
	}
	return c.del(ctx, "/projects/"+escape(projectKey)+"/datasets/"+escape(name), q)
}

// DeleteRecipe removes a recipe. Its outputs are left alone — deleting them is
// a separate decision, and one this client makes explicit rather than implied.
func (c *Client) DeleteRecipe(ctx context.Context, projectKey, name string) error {
	return c.del(ctx, "/projects/"+escape(projectKey)+"/recipes/"+escape(name), nil)
}

// datasetsByName reads the project's datasets for the two things the plan needs
// of them: whether DSS owns the data, and where it is. A listing that cannot be
// read costs the address and the data question, not the plan.
func (c *Client) datasetsByName(ctx context.Context, projectKey string) map[string]*DatasetSettings {
	out := map[string]*DatasetSettings{}
	defs, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return out
	}
	for _, def := range defs {
		if name := firstString(def, "name"); name != "" {
			out[name] = readDatasetSettings(name, def)
		}
	}
	return out
}

// address is the dataset's location, written the way someone would read it out:
// the container path, then the object.
func address(s *DatasetSettings) string {
	parts := make([]string, 0, 4)
	for _, key := range []string{"catalog", "database", "project", "bucket", "container", "schema", "keyspace"} {
		if v := fieldValue(s.Storage, key); v != "" {
			parts = append(parts, v)
		}
	}
	for _, key := range []string{"table", "collection", "index", "topic", "path", "prefix"} {
		if v := fieldValue(s.Storage, key); v != "" {
			parts = append(parts, v)
			break
		}
	}
	return strings.Join(parts, ".")
}

func kindOf(k model.NodeKind) string {
	switch k {
	case model.KindDataset:
		return "dataset"
	case model.KindRecipe:
		return "recipe"
	}
	return ""
}

// adjacency is the graph both ways, keyed by ref. The layout's index-keyed
// version is built for hot passes; this one is read once per plan and is easier
// to be right about.
func adjacency(g *model.Graph) (up, down map[string][]string) {
	up, down = map[string][]string{}, map[string][]string{}
	for _, e := range g.Edges {
		down[e.From] = append(down[e.From], e.To)
		up[e.To] = append(up[e.To], e.From)
	}
	return up, down
}

func allIn(refs []string, set map[string]bool) bool {
	for _, ref := range refs {
		if !set[ref] {
			return false
		}
	}
	return len(refs) > 0
}
