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
	body := map[string]any{"name": name}
	if color != "" {
		body["color"] = color
	}
	var resp zoneResponse
	path := "/projects/" + escape(projectKey) + "/flow/zones/"
	if err := c.post(ctx, path, nil, body, &resp); err != nil {
		return nil, err
	}
	id := firstNonEmpty(resp.ID, resp.Name, name)
	return &model.Zone{ID: id, Name: firstNonEmpty(resp.Name, name), Color: firstNonEmpty(resp.Color, color)}, nil
}
