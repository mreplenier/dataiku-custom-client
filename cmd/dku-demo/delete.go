package main

// Deleting objects and moving them between zones, demo side.
//
// Both change the *shape* of the flow rather than the contents of one object,
// which is exactly why the demo has to do them for real: an OK answered over a
// graph that did not change would show nothing of what either action is about —
// a hole where a chain was, or a card that has crossed into another band and
// been laid out with different neighbours.

import "strings"

// removeObject takes an object out of the flow, along with every reference to
// it. Anything less would leave the graph describing edges to something that is
// not there, which is the one state a flow payload must never be in.
func (p *project) removeObject(ref string) bool {
	if _, ok := p.nodes[ref]; !ok {
		return false
	}
	for _, other := range p.order {
		n := p.nodes[other]
		n.Predecessors = without(n.Predecessors, ref)
		n.Successors = without(n.Successors, ref)
		p.nodes[other] = n
	}
	delete(p.nodes, ref)
	delete(p.zoneOf, ref)
	delete(p.recipeTypes, ref)
	delete(p.recipeKinds, ref)
	delete(p.schemaOverride, ref)
	delete(p.tables, ref)
	delete(p.datasetParams, ref)
	delete(p.datasetDesc, ref)
	delete(p.datasetTags, ref)

	p.order = without(p.order, ref)
	// datasetIdx keeps the position the dataset had when it was first recorded,
	// and that is what its columns are derived from — so the entry is dropped
	// rather than the list renumbered, which would silently rewrite the schema
	// of every dataset after this one.
	delete(p.datasetIdx, ref)
	p.datasets = without(p.datasets, ref)
	return true
}

// moveToZone is the whole of a zone change: DSS holds an object in exactly one
// zone, so putting it in a zone is what takes it out of the last one.
func (p *project) moveToZone(ref, zoneID string) bool {
	if _, ok := p.nodes[ref]; !ok {
		return false
	}
	for _, z := range p.zones {
		if z.id == zoneID {
			p.zoneOf[ref] = zoneID
			return true
		}
	}
	return false
}

// createZone adds one, with an id derived from its name the way a real instance
// derives one from what was typed.
func (p *project) createZone(name, color string) (string, string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", false
	}
	id := "z-" + strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	for _, z := range p.zones {
		if z.id == id {
			return "", "", false
		}
	}
	p.zone(id, name, color)
	return id, name, true
}

func without(list []string, ref string) []string {
	out := list[:0:0]
	for _, item := range list {
		if item != ref {
			out = append(out, item)
		}
	}
	return out
}

func (p *project) zoneByID(id string) (zoneDef, bool) {
	for _, z := range p.zones {
		if z.id == id {
			return z, true
		}
	}
	return zoneDef{}, false
}

func (p *project) editZone(id, name, color string) bool {
	for i := range p.zones {
		if p.zones[i].id == id {
			if name != "" {
				p.zones[i].name = name
			}
			if color != "" {
				p.zones[i].color = color
			}
			return true
		}
	}
	return false
}

// deleteZone removes a zone and puts what it held back in no zone, which is
// what a real instance does with them: the objects stay, the partition goes.
func (p *project) deleteZone(id string) bool {
	for i, z := range p.zones {
		if z.id != id {
			continue
		}
		p.zones = append(p.zones[:i], p.zones[i+1:]...)
		for ref, zone := range p.zoneOf {
			if zone == id {
				p.zoneOf[ref] = ""
			}
		}
		return true
	}
	return false
}
