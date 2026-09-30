package dss

// Moving objects between flow zones.
//
// A zone is not a hint about where to draw something: it is a partition the
// authors of the project made on purpose, and this client's whole layout follows
// it to the letter. Which makes putting an object in the wrong zone an expensive
// mistake — the object is laid out with work it has nothing to do with, and the
// dependency that matters is demoted to one thin line between two boxes — and
// makes fixing it something that should take one gesture.
//
// DSS holds an object in exactly one zone, so a move is an add: posting an item
// into a zone is what takes it out of the one it was in. There is a DELETE on
// the same collection, and it is deliberately not used here — removing an item
// from its zone without giving it another one puts it in the default zone, which
// is a different act from moving it and the one nobody asks for by mistake.
//
// Client-only endpoints, like everything else about zones: the Python client
// reaches them, the published REST reference does not describe them, and the
// field names have moved between versions. The item posted is spelt the way the
// item that was *read* is spelt, which is the same round-trip rule as everywhere
// else here.

import (
	"context"
	"fmt"
	"strings"

	"dku/internal/model"
)

// ZoneRef names one object to move, in the vocabulary the zone endpoints use.
type ZoneRef struct {
	ProjectKey string `json:"projectKey"`
	ObjectID   string `json:"objectId"`
	ObjectType string `json:"objectType"`
}

// zoneObjectType is what DSS calls a kind of object inside a zone. It is not the
// build vocabulary — a recipe is not buildable but it very much lives in a zone,
// which is exactly the difference that makes this its own mapping.
func zoneObjectType(kind model.NodeKind) (string, bool) {
	switch kind {
	case model.KindDataset:
		return "DATASET", true
	case model.KindRecipe:
		return "RECIPE", true
	case model.KindManagedFolder:
		return "MANAGED_FOLDER", true
	case model.KindSavedModel:
		return "SAVED_MODEL", true
	case model.KindModelEvaluationStore:
		return "MODEL_EVALUATION_STORE", true
	case model.KindStreamingEndpoint:
		return "STREAMING_ENDPOINT", true
	}
	return "", false
}

// ZoneRefFor builds the reference for one node of the flow.
func ZoneRefFor(projectKey string, node model.Node) (ZoneRef, error) {
	if node.ForeignProject != "" {
		return ZoneRef{}, fmt.Errorf("%s appartient au projet %s : ses zones se règlent depuis là-bas", node.Name, node.ForeignProject)
	}
	objectType, ok := zoneObjectType(node.Kind)
	if !ok {
		return ZoneRef{}, fmt.Errorf("%s n'est pas un objet qu'une zone peut contenir", node.Name)
	}
	return ZoneRef{ProjectKey: projectKey, ObjectID: node.ID, ObjectType: objectType}, nil
}

// MoveToZone puts objects into a zone, and returns how many landed.
//
// One call per object, because that is the shape of the endpoint. They are not
// wrapped in anything transactional: DSS offers nothing of the kind here, and
// pretending otherwise would mean reporting a failure as if nothing had moved
// while half the selection already had.
func (c *Client) MoveToZone(ctx context.Context, projectKey, zoneID string, refs []ZoneRef) ([]string, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return nil, fmt.Errorf("aucune zone indiquée")
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf("aucun objet à déplacer")
	}
	path := "/projects/" + escape(projectKey) + "/flow/zones/" + escape(zoneID) + "/items"
	moved := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.ObjectID == "" || ref.ObjectType == "" {
			return moved, fmt.Errorf("objet incomplet dans la demande de déplacement")
		}
		if ref.ProjectKey == "" {
			ref.ProjectKey = projectKey
		}
		if err := c.post(ctx, path, nil, ref, nil); err != nil {
			return moved, fmt.Errorf("déplacement de %s: %w", ref.ObjectID, err)
		}
		moved = append(moved, ref.ObjectID)
	}
	return moved, nil
}

// zonePalette is what a new zone is coloured from. DSS refuses a zone without a
// colour ("Required field 'color' is missing", from a real instance), and the
// first entry is the one the Python client sends when its caller gives none.
// The rest are the flow's own kind colours, so a new zone sits among the others
// rather than in a colour nothing else on screen uses.
var zonePalette = []string{"#2ab1ac", "#4c8dff", "#9b7fe8", "#e5a83b", "#e86a8c", "#46c0a0", "#8a8f98"}

// ZonePalette is the palette a zone's colour is offered from, for the page that
// edits one: the same list new zones are coloured from, so the two agree.
func ZonePalette() []string { return append([]string(nil), zonePalette...) }

// ZoneColorFor picks the colour of a new zone: the first of the palette that no
// zone of the project already wears, so two neighbouring boxes are told apart;
// past the palette's length, the palette again.
func ZoneColorFor(existing []model.Zone) string {
	used := map[string]bool{}
	for _, z := range existing {
		used[strings.ToLower(z.Color)] = true
	}
	for _, c := range zonePalette {
		if !used[c] {
			return c
		}
	}
	return zonePalette[len(existing)%len(zonePalette)]
}

// CreateZone adds a zone to a project and returns it.
//
// Here because moving an object somewhere it does not exist yet is the ordinary
// reason to want a new zone: the moment someone decides two halves of a flow are
// two things is the moment they want to drag one of them out.
func (c *Client) CreateZone(ctx context.Context, projectKey, name, color string) (*model.Zone, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("nom de zone vide")
	}
	if color == "" {
		color = zonePalette[0]
	}
	body := map[string]any{"name": name, "color": color}
	var resp zoneResponse
	path := "/projects/" + escape(projectKey) + "/flow/zones/"
	if err := c.post(ctx, path, nil, body, &resp); err != nil {
		return nil, err
	}
	id := firstNonEmpty(resp.ID, resp.Name, name)
	return &model.Zone{ID: id, Name: firstNonEmpty(resp.Name, name), Color: firstNonEmpty(resp.Color, color)}, nil
}

// ZonePlan is what moving a set of objects into a zone would do, said before
// anything moves. A move of one object needs no plan — the object on screen is
// the plan — but a move of forty does: some are already there, some belong to
// another project, and the zones they leave are part of what is being decided.
type ZonePlan struct {
	// Zone is the target's id, empty when it is to be created; ZoneName is what
	// it is called either way.
	Zone     string `json:"zone"`
	ZoneName string `json:"zoneName"`
	Create   bool   `json:"create"`

	Moving  []ZoneMove    `json:"moving"`
	Already []ZoneMove    `json:"already"`
	Refused []ZoneRefusal `json:"refused"`

	// Note is what the plan decided on the reader's behalf, said: a "new" zone
	// whose name is already taken is the existing one, not a second of the same
	// name.
	Note string `json:"note,omitempty"`
}

// ZoneMove is one object and the zone it is in now.
type ZoneMove struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	From     string `json:"from,omitempty"`
	FromName string `json:"fromName"`
}

// ZoneRefusal is one object the move leaves where it is, and why.
type ZoneRefusal struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// PlanZoneMove works out what moving refs into a zone would do. Pure: the graph
// already knows every object's zone, so the plan costs no request, and it can be
// tested for what it decides.
//
// The target is either an existing zone's id or the name of one to create.
func PlanZoneMove(g *model.Graph, zoneID, newZone string, refs []string) (*ZonePlan, error) {
	zoneID, newZone = strings.TrimSpace(zoneID), strings.TrimSpace(newZone)
	names := map[string]string{}
	for _, z := range g.Zones {
		names[z.ID] = firstNonEmpty(z.Name, z.ID)
	}
	plan := &ZonePlan{Moving: []ZoneMove{}, Already: []ZoneMove{}, Refused: []ZoneRefusal{}}
	switch {
	case newZone != "":
		plan.ZoneName, plan.Create = newZone, true
		for _, z := range g.Zones {
			if strings.EqualFold(firstNonEmpty(z.Name, z.ID), newZone) {
				plan.Zone, plan.ZoneName, plan.Create = z.ID, names[z.ID], false
				plan.Note = "la zone " + plan.ZoneName + " existe déjà : les objets y vont, plutôt que dans une seconde zone du même nom."
				break
			}
		}
	case zoneID != "":
		name, ok := names[zoneID]
		if !ok {
			return nil, fmt.Errorf("la zone %s n'est pas dans ce projet", zoneID)
		}
		plan.Zone, plan.ZoneName = zoneID, name
	default:
		return nil, fmt.Errorf("aucune zone cible")
	}

	seen := map[string]bool{}
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		node, ok := g.Node(ref)
		if !ok {
			plan.Refused = append(plan.Refused, ZoneRefusal{Ref: ref, Name: ref, Reason: "n'est plus dans le flow"})
			continue
		}
		if _, err := ZoneRefFor(g.ProjectKey, node); err != nil {
			plan.Refused = append(plan.Refused, ZoneRefusal{Ref: ref, Name: node.Name, Reason: err.Error()})
			continue
		}
		move := ZoneMove{Ref: ref, Name: node.Name, Kind: node.Kind.String(), From: node.Zone, FromName: "Zone par défaut"}
		if node.Zone != "" {
			move.FromName = firstNonEmpty(names[node.Zone], node.Zone)
		}
		if !plan.Create && node.Zone == plan.Zone {
			plan.Already = append(plan.Already, move)
			continue
		}
		plan.Moving = append(plan.Moving, move)
	}
	return plan, nil
}

// ZoneSettings reads one zone whole, as the instance holds it. Kept as the map
// it arrived as: a zone carries more than a name and a colour on some versions,
// and a save built from those two would drop the rest.
func (c *Client) ZoneSettings(ctx context.Context, projectKey, zoneID string) (map[string]any, error) {
	var out map[string]any
	if err := c.get(ctx, zonePath(projectKey, zoneID), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SaveZone writes a zone back. What is written must be what ZoneSettings
// returned with only the changed fields replaced.
func (c *Client) SaveZone(ctx context.Context, projectKey, zoneID string, settings map[string]any) error {
	return c.put(ctx, zonePath(projectKey, zoneID), nil, settings, nil)
}

// DeleteZone removes a zone. DSS puts what it held back in the default zone:
// the objects stay, only the partition goes.
func (c *Client) DeleteZone(ctx context.Context, projectKey, zoneID string) error {
	return c.del(ctx, zonePath(projectKey, zoneID), nil)
}

func zonePath(projectKey, zoneID string) string {
	return "/projects/" + escape(projectKey) + "/flow/zones/" + escape(zoneID)
}

// DefaultZoneID is how DSS names the zone every object without one is in. It
// can be renamed and recoloured like any other, and not deleted: there would be
// nowhere for its objects to go.
const DefaultZoneID = "default"

// EditZone applies a rename and a recolour to a zone as it was read, and says
// whether anything changed. Pure, so the round trip can be tested: the fields
// not named here are left exactly as they were.
func EditZone(settings map[string]any, name, color string) (bool, error) {
	name, color = strings.TrimSpace(name), strings.TrimSpace(color)
	changed := false
	if name != "" && firstString(settings, "name") != name {
		settings["name"] = name
		changed = true
	}
	if color != "" {
		if !validColor(color) {
			return false, fmt.Errorf("couleur %q : attendu #rrggbb", color)
		}
		if !strings.EqualFold(firstString(settings, "color"), color) {
			settings["color"] = strings.ToLower(color)
			changed = true
		}
	}
	return changed, nil
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range strings.ToLower(c[1:]) {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
