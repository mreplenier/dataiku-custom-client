package main

// Creating objects, demo side.
//
// The client creates a dataset and a recipe with two POSTs, in that order, and
// then writes the code with the ordinary save. The demo answers all three, and
// for one reason: a creation is the one action here whose result is a *shape* —
// a new card, a new chip, two new edges, a layout that has to make room for
// them. Faking it with an OK and a stale graph would show none of that, which is
// the whole of what there is to look at.
//
// So the flow really grows. The new objects land in the zone of what they read,
// the new dataset declares no columns until something writes it, and the next
// fetch of the graph has them in it.

import (
	"encoding/json"
	"sort"
	"strings"
)

// createDataset adds a dataset from the definition the client posted.
//
// Its address is kept as an override rather than derived, because a created
// dataset is the one case where the client chose the address and the demo did
// not: deriving it would answer the settings panel with something other than
// what was just typed into it.
func (p *project) createDataset(def map[string]any, zone string) (string, bool) {
	name, _ := def["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if _, taken := p.nodes[name]; taken {
		return "", false
	}
	datasetType, _ := def["type"].(string)
	if datasetType == "" {
		datasetType = "Snowflake"
	}
	if zone == "" {
		zone = p.defaultZone()
	}

	p.dataset(name)
	p.add(zone, node{
		Ref: name, Name: name, Type: "COMPUTABLE_DATASET", DatasetType: datasetType,
		Predecessors: []string{}, Successors: []string{},
	})

	if params, ok := def["params"].(map[string]any); ok {
		over := map[string]any{}
		for key, v := range params {
			if s, ok := v.(string); ok && s != "" {
				over[key] = s
			}
		}
		p.datasetParams[name] = over
	}
	// Declared empty, and declared rather than left to be derived: a dataset
	// that has never been written has no columns, and the schema question the
	// editor asks after the first save is only interesting because of that.
	p.schemaOverride[name] = []column{}
	// A table someone else fills already exists, with columns, in the database;
	// a table a recipe is going to write does not exist until it has.
	if managed, _ := def["managed"].(bool); !managed {
		if table, _ := p.datasetParams[name]["table"].(string); table != "" {
			p.tables[name] = columnsFor(table)
		}
	}
	return name, true
}

// createRecipe wires a recipe between datasets that already exist.
func (p *project) createRecipe(proto map[string]any) (string, bool) {
	name, _ := proto["name"].(string)
	name = strings.TrimSpace(name)
	recipeType, _ := proto["type"].(string)
	inputs := refsOf(proto["inputs"])
	outputs := refsOf(proto["outputs"])
	if name == "" || recipeType == "" || len(inputs) == 0 || len(outputs) == 0 {
		return "", false
	}
	if _, taken := p.nodes[name]; taken {
		return "", false
	}
	for _, ref := range append(append([]string{}, inputs...), outputs...) {
		if _, ok := p.nodes[ref]; !ok {
			return "", false
		}
	}

	// In the zone of what it reads. A recipe belongs with its inputs: dropping
	// it into the default zone would move the new step away from the work it is
	// part of, which on a zoned flow is the one thing a zone is for.
	zone := p.zoneOf[inputs[0]]
	if zone == "" {
		zone = p.defaultZone()
	}
	p.recipeTypes[name] = recipeType
	p.add(zone, node{
		Ref: name, Name: name, Type: "RUNNABLE_RECIPE", RecipeType: recipeType,
		Predecessors: []string{}, Successors: []string{},
	})
	for _, in := range inputs {
		p.link(in, name)
	}
	for _, out := range outputs {
		p.link(name, out)
		// The output moves in with the recipe, for the same reason — it was
		// created before the recipe existed, so nothing could place it then.
		p.zoneOf[out] = zone
	}
	return name, true
}

// renameRecipe moves a recipe to a new name and keeps everything else: its
// links, its zone, its kind. The code is the caller's to carry, since the
// server holds it — and must carry it, because a recipe nobody saved has its
// SQL written from its name.
func (p *project) renameRecipe(oldName, newName string) bool {
	n, ok := p.nodes[oldName]
	if !ok || n.Type != "RUNNABLE_RECIPE" || newName == "" || newName == oldName {
		return false
	}
	if _, taken := p.nodes[newName]; taken {
		return false
	}
	n.Ref, n.Name = newName, newName
	delete(p.nodes, oldName)
	p.nodes[newName] = n
	for ref, other := range p.nodes {
		for _, refs := range [][]string{other.Predecessors, other.Successors} {
			for i, r := range refs {
				if r == oldName {
					refs[i] = newName
				}
			}
		}
		p.nodes[ref] = other
	}
	for i, r := range p.order {
		if r == oldName {
			p.order[i] = newName
		}
	}
	for _, m := range []map[string]string{p.zoneOf, p.recipeTypes, p.recipeKinds, p.edited, p.recipeDesc} {
		if v, ok := m[oldName]; ok {
			m[newName] = v
			delete(m, oldName)
		}
	}
	if v, ok := p.recipeTags[oldName]; ok {
		p.recipeTags[newName] = v
		delete(p.recipeTags, oldName)
	}
	return true
}

// recipeLabelsJSON is the part of a recipe's settings file its labels write,
// for the commit a settings save makes.
func (p *project) recipeLabelsJSON(name string) string {
	b, _ := json.MarshalIndent(map[string]any{"shortDesc": p.recipeDesc[name], "tags": nonNil(p.recipeTags[name])}, "", "  ")
	return string(b)
}

func nonNil(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// stringList reads a JSON list of strings, dropping what is not one.
func stringList(v any) []string {
	items, _ := v.([]any)
	out := []string{}
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// defaultZone is where something lands when nothing says otherwise.
func (p *project) defaultZone() string {
	if len(p.zones) > 0 {
		return p.zones[0].id
	}
	return ""
}

// refsOf reads the refs out of a recipe prototype's inputs or outputs, which DSS
// groups by role.
func refsOf(role any) []string {
	m, _ := role.(map[string]any)
	roles := make([]string, 0, len(m))
	for name := range m {
		roles = append(roles, name)
	}
	// Sorted so that a recipe with several roles wires up the same way twice.
	sort.Strings(roles)

	var out []string
	for _, r := range roles {
		block, _ := m[r].(map[string]any)
		items, _ := block["items"].([]any)
		for _, item := range items {
			it, _ := item.(map[string]any)
			if ref, _ := it["ref"].(string); ref != "" {
				out = append(out, ref)
			}
		}
	}
	return out
}
