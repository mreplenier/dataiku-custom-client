package ui

// Deleting, and moving between zones.
//
// Deleting is split the way it is in internal/dss, and for the same reason: the
// plan reads and writes nothing, so the panel can show the whole of what a
// deletion means — including the recipe it has to take with it and the recipes
// it will break — before anything irreversible is offered. The POST then deletes
// exactly what the plan named and nothing else.
//
// Moving is here rather than in its own file because it is the other half of the
// same idea: both change the shape of the flow rather than the contents of one
// object, and both therefore end in the same cache being dropped.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// RemovalResponse is what a deletion would do, with what the panel needs around it.
type RemovalResponse struct {
	Project string       `json:"project"`
	Plan    *dss.Removal `json:"plan"`

	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// removeRequest is a plan that has been looked at.
type removeRequest struct {
	Instance string            `json:"instance"`
	Project  string            `json:"project"`
	Objects  []dss.RemovalItem `json:"objects"`
	DropData bool              `json:"dropData"`
}

// RemoveResult says what is gone.
type RemoveResult struct {
	Project  string   `json:"project"`
	Deleted  []string `json:"deleted"`
	DropData bool     `json:"dropData"`
}

// handleRemovalPlan answers "what would this actually delete".
func (s *Server) handleRemovalPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	if project == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètre project requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	plan, err := client.PlanRemoval(ctx, project, splitList(q.Get("objects")))
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &RemovalResponse{Project: project, Plan: plan}
	resp.Editable, resp.Reason = datasetEditability(client.Instance())
	writeJSON(w, http.StatusOK, resp)
}

// handleRemove carries it out.
func (s *Server) handleRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body removeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	if body.Project == "" || len(body.Objects) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et objects requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	// Dropping a table is a warehouse operation, not an API call: on a large
	// managed dataset it can take a while, and timing out halfway would leave
	// the window reporting a failure for something that then succeeded.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	deleted, err := client.Remove(ctx, body.Project, body.Objects, body.DropData)
	// Whatever went is gone, failure or not, so the cached flow is wrong either
	// way — dropped before the error is reported rather than after.
	if len(deleted) > 0 {
		s.invalidate(client.Instance().Name + "/" + body.Project)
		log.Printf("ui: supprimé sur %s/%s: %s (données: %v)",
			client.Instance().Name, body.Project, strings.Join(deleted, ", "), body.DropData)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, &RemoveResult{Project: body.Project, Deleted: deleted, DropData: body.DropData})
}

// ---- zones ----

// zoneMoveRequest moves objects into a zone, naming it either by id or by a name
// to create.
type zoneMoveRequest struct {
	Instance string   `json:"instance"`
	Project  string   `json:"project"`
	Zone     string   `json:"zone"`
	NewZone  string   `json:"newZone"`
	Objects  []string `json:"objects"`
}

// ZoneMoveResult says what moved, and where to.
type ZoneMoveResult struct {
	Project string   `json:"project"`
	Zone    string   `json:"zone"`
	Name    string   `json:"name"`
	Moved   []string `json:"moved"`
}

// handleZoneMove puts objects in a zone, creating it first when asked to.
func (s *Server) handleZoneMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body zoneMoveRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Zone = strings.TrimSpace(body.Zone)
	body.NewZone = strings.TrimSpace(body.NewZone)
	objects := uniqueNonEmpty(body.Objects)
	if body.Project == "" || len(objects) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et objects requis"})
		return
	}
	if body.Zone == "" && body.NewZone == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "aucune zone cible"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	// The kinds come from the graph rather than from the request: what an object
	// *is* decides what DSS is told it is, and that is not something a caller
	// should be able to get wrong from the other side of an HTTP boundary.
	graph, err := s.graphFor(ctx, client, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	byRef := map[string]model.Node{}
	for _, n := range graph.Nodes {
		byRef[n.ID] = n
	}
	refs := make([]dss.ZoneRef, 0, len(objects))
	for _, id := range objects {
		node, ok := byRef[id]
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: id + " n'est pas dans le flow de ce projet"})
			return
		}
		ref, err := dss.ZoneRefFor(body.Project, node)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		refs = append(refs, ref)
	}

	result := &ZoneMoveResult{Project: body.Project, Zone: body.Zone}
	if body.NewZone != "" {
		zone, err := client.CreateZone(ctx, body.Project, body.NewZone, dss.ZoneColorFor(graph.Zones))
		if err != nil {
			writeError(w, err)
			return
		}
		result.Zone, result.Name = zone.ID, zone.Name
	}

	moved, err := client.MoveToZone(ctx, body.Project, result.Zone, refs)
	result.Moved = moved
	// A zone change moves every object in it, so the layout this window is
	// showing is not the project's shape any more — and a new zone changes it
	// even when nothing moved into it yet.
	s.forget(client.Instance().Name + "/" + body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	log.Printf("ui: %s déplacé(s) vers la zone %s de %s/%s",
		strings.Join(moved, ", "), result.Zone, client.Instance().Name, body.Project)
	writeJSON(w, http.StatusOK, result)
}

// handleZonePlan answers "what would moving these objects into this zone do",
// and moves nothing. The move itself is then asked with exactly the objects the
// plan says will move.
func (s *Server) handleZonePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	objects := splitList(q.Get("objects"))
	if project == "" || len(objects) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et objects requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	graph, err := s.graphFor(ctx, client, project)
	if err != nil {
		writeError(w, err)
		return
	}
	plan, err := dss.PlanZoneMove(graph, q.Get("zone"), q.Get("newZone"), objects)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// zoneEdit renames or recolours zones, or — on DELETE — removes them. Zone
// names one; Zones names several, which is what a selection of zones on the map
// sends. A name is only ever applied to one zone: two zones of the same name
// would be two boxes nobody can tell apart.
type zoneEdit struct {
	Instance string   `json:"instance"`
	Project  string   `json:"project"`
	Zone     string   `json:"zone"`
	Zones    []string `json:"zones"`
	Name     string   `json:"name"`
	Color    string   `json:"color"`
}

// ZoneEditResult says what was done, zone by zone, in the order asked.
type ZoneEditResult struct {
	Zone    string   `json:"zone"`
	Name    string   `json:"name,omitempty"`
	Color   string   `json:"color,omitempty"`
	Changed bool     `json:"changed"`
	Done    []string `json:"done"`
}

// handleZone edits zones. Each change is applied to what the instance returned
// for that zone, re-read here, and never to a body the page was holding: that
// is the round trip, and a zone saved from two fields would lose the rest.
//
// Several zones are handled one after the other, and a failure stops there and
// says so: DSS has nothing transactional to offer, and reporting the whole
// batch as failed while half of it went through would be the wrong answer.
func (s *Server) handleZone(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "PUT, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body zoneEdit
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	zones := uniqueNonEmpty(append([]string{strings.TrimSpace(body.Zone)}, body.Zones...))
	if body.Project == "" || len(zones) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et zone requis"})
		return
	}
	if len(zones) > 1 && strings.TrimSpace(body.Name) != "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "un nom ne se donne qu'à une zone à la fois"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	key := client.Instance().Name + "/" + body.Project
	result := &ZoneEditResult{Zone: zones[0], Done: []string{}}

	if r.Method == http.MethodDelete {
		for _, id := range zones {
			if id == dss.DefaultZoneID {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "la zone par défaut ne se supprime pas : ses objets n'auraient nulle part où aller"})
				return
			}
		}
		for _, id := range zones {
			if err := client.DeleteZone(ctx, body.Project, id); err != nil {
				s.forget(key)
				writeError(w, fmt.Errorf("zone %s : %w (%d supprimée(s) avant)", id, err, len(result.Done)))
				return
			}
			result.Done = append(result.Done, id)
		}
		s.forget(key)
		log.Printf("ui: zone(s) %s supprimée(s) de %s", strings.Join(result.Done, ", "), key)
		writeJSON(w, http.StatusOK, result)
		return
	}

	for _, id := range zones {
		settings, err := client.ZoneSettings(ctx, body.Project, id)
		if err == nil {
			var changed bool
			changed, err = dss.EditZone(settings, body.Name, body.Color)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
				return
			}
			if changed {
				err = client.SaveZone(ctx, body.Project, id, settings)
				result.Changed = result.Changed || err == nil
			}
			if len(zones) == 1 {
				result.Name, _ = settings["name"].(string)
				result.Color, _ = settings["color"].(string)
			}
		}
		if err != nil {
			s.forget(key)
			writeError(w, fmt.Errorf("zone %s : %w (%d enregistrée(s) avant)", id, err, len(result.Done)))
			return
		}
		result.Done = append(result.Done, id)
	}
	if result.Changed {
		s.forget(key)
		log.Printf("ui: zone(s) %s de %s enregistrée(s)", strings.Join(result.Done, ", "), key)
	}
	writeJSON(w, http.StatusOK, result)
}
