package ui

// Creating an object, from the flow it is going to be part of.
//
// Two endpoints, and the split between them is the whole idea: one that proposes
// and one that commits. The proposal is computed in Go from what the project
// already looks like — where it computes, how it spells its tables, what columns
// its inputs declare — so that the page never has to ask a second question to
// fill a field. The commit takes back whatever came of that proposal, edited or
// not, and writes it.
//
// Nothing here writes to a cache. Both a new dataset and a new recipe change the
// shape of the flow, so what is cached about the project is dropped and the next
// view fetches it: a graph with a hole where an object was just created would be
// a worse answer than a slower one.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"dku/internal/dss"
)

// DraftResponse is a creation proposed, with what the panel needs around it.
type DraftResponse struct {
	Project string     `json:"project"`
	Draft   *dss.Draft `json:"draft"`

	// Connections is what this project already reads and writes, most used
	// first — the suggestions behind the connection field.
	Connections []string `json:"connections,omitempty"`

	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// createRequest is a creation as the panel sends it back: a draft that has been
// looked at.
type createRequest struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	Kind     string `json:"kind"`

	Name    string             `json:"name"`
	Type    string             `json:"type"`
	Storage []dss.DatasetField `json:"storage"`

	Inputs     []string `json:"inputs"`
	RecipeName string   `json:"recipeName"`
	RecipeType string   `json:"recipeType"`
	Payload    string   `json:"payload"`

	// ReuseOutput says the named output already exists and is to be written by
	// this recipe rather than created.
	ReuseOutput bool `json:"reuseOutput"`

	// Zone is where the new objects belong: the zone the inputs are in, when
	// they agree on one. The page decides it because the page is where the
	// inputs are read from, and it is sent because the window draws the new
	// objects inside that zone before they exist — a picture it then has to
	// make true.
	Zone string `json:"zone,omitempty"`
}

// CreateResponse says what now exists.
type CreateResponse struct {
	Project string `json:"project"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Recipe  string `json:"recipe,omitempty"`

	// Reused says the output was written into rather than created, so that what
	// is reported back names the one thing that actually came into being.
	Reused bool `json:"reused,omitempty"`

	// Zone is the zone the new objects were filed into, and ZoneNote what
	// stopped that when something did. A creation that worked and a filing that
	// did not is still a creation: the object exists, it is simply in the
	// default zone, and saying so is better than either failing the lot or
	// letting the flow redraw somewhere the user did not expect.
	Zone     string `json:"zone,omitempty"`
	ZoneNote string `json:"zoneNote,omitempty"`

	// Columns is how many columns were read from the new table and declared as
	// its schema, and SchemaNote what stopped that. Same stance as the zone: the
	// dataset exists either way, and one without a schema says so instead of
	// failing the creation.
	Columns    int    `json:"columns,omitempty"`
	SchemaNote string `json:"schemaNote,omitempty"`
}

// handleDraft answers "what would this look like".
func (s *Server) handleDraft(w http.ResponseWriter, r *http.Request) {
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

	var draft *dss.Draft
	if q.Get("kind") == "dataset" {
		draft, err = client.DraftDataset(ctx, project, strings.TrimSpace(q.Get("connection")))
	} else {
		draft, err = client.DraftDerivation(ctx, project, splitList(q.Get("inputs")))
	}
	if err != nil {
		writeError(w, err)
		return
	}

	resp := &DraftResponse{Project: project, Draft: draft}
	resp.Editable, resp.Reason = datasetEditability(client.Instance())
	if conns, err := client.ProjectConnections(ctx, project); err == nil {
		resp.Connections = conns
	}
	// A project with no dataset has no connection of its own to offer; the
	// draft found the instance's.
	if len(resp.Connections) == 0 {
		resp.Connections = draft.Connections
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleCreate writes it.
func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body createRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// Same rule as a save and a rename: a design node is where a project is
	// edited. Checked here as well as in the panel, because a request can arrive
	// without one.
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	// Longer than a save deliberately: a creation is two or three calls to DSS,
	// and the last of them writes code.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	resp := &CreateResponse{Project: body.Project, Kind: body.Kind, Name: body.Name}
	switch body.Kind {
	case "dataset":
		settings, err := client.CreateDataset(ctx, body.Project, dss.NewDataset{
			Name:    body.Name,
			Type:    body.Type,
			Storage: body.Storage,
		})
		if err != nil {
			writeError(w, err)
			return
		}
		resp.Name = settings.Name
		s.inferSchema(ctx, client, body.Project, settings.Name, resp)

	case "recipe", "":
		resp.Kind = "recipe"
		inputs := uniqueNonEmpty(body.Inputs)
		if len(inputs) == 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "aucune entrée : une recipe se crée à partir de ce qu'elle lit"})
			return
		}
		out, recipe, err := client.CreateDerivation(ctx, body.Project, dss.NewDerivation{
			Inputs: inputs,
			Output: dss.NewDataset{
				Name:    body.Name,
				Type:    body.Type,
				Storage: body.Storage,
			},
			RecipeName:  strings.TrimSpace(body.RecipeName),
			RecipeType:  body.RecipeType,
			Payload:     body.Payload,
			ReuseOutput: body.ReuseOutput,
		})
		// The output can exist while the recipe failed — they are two calls, and
		// that is deliberate. Saying which half happened is the difference
		// between a flow someone can finish by hand and a flow they have to go
		// and inspect to find out what is in it. A reused output is not one of
		// those halves: nothing was created, so there is nothing to drop the
		// cache for until the recipe below succeeds.
		if out != "" {
			resp.Name = out
			if !body.ReuseOutput {
				s.invalidate(client.Instance().Name + "/" + body.Project)
			}
		}
		if err != nil {
			writeError(w, err)
			return
		}
		resp.Recipe = recipe
		resp.Reused = body.ReuseOutput

	default:
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "kind doit être dataset ou recipe"})
		return
	}

	// Into the zone its inputs are in. Best effort on purpose, and after the
	// fact: the object exists either way, and a zone is where it is filed, not
	// what it is.
	if zone := strings.TrimSpace(body.Zone); zone != "" {
		var refs []dss.ZoneRef
		if resp.Name != "" && !resp.Reused {
			refs = append(refs, dss.ZoneRef{ProjectKey: body.Project, ObjectID: resp.Name, ObjectType: "DATASET"})
		}
		if resp.Recipe != "" {
			refs = append(refs, dss.ZoneRef{ProjectKey: body.Project, ObjectID: resp.Recipe, ObjectType: "RECIPE"})
		}
		if len(refs) > 0 {
			if _, err := client.MoveToZone(ctx, body.Project, zone, refs); err != nil {
				resp.ZoneNote = "créé, mais pas rangé dans la zone : " + err.Error()
			} else {
				resp.Zone = zone
			}
		}
	}

	s.invalidate(client.Instance().Name + "/" + body.Project)
	if resp.Recipe != "" && body.ReuseOutput {
		log.Printf("ui: recipe %s créée sur %s/%s, écrivant %s qui existait déjà",
			resp.Recipe, client.Instance().Name, body.Project, resp.Name)
	} else {
		log.Printf("ui: %s %s créé sur %s/%s", resp.Kind, resp.Name, client.Instance().Name, body.Project)
	}
	writeJSON(w, http.StatusOK, resp)
}

// inferSchema declares a new dataset's columns from its table. A dataset
// imported from a table has no recipe upstream to compute them, and without
// them the next recipe is drafted blind and the editor has nothing to complete.
func (s *Server) inferSchema(ctx context.Context, client *dss.Client, project, name string, resp *CreateResponse) {
	cols, err := s.readTableSchema(ctx, client, project, name)
	if err != nil {
		resp.SchemaNote = "créé, mais sans schéma : " + dssMessage(err)
		log.Printf("ui: schéma de %s/%s non lu depuis sa table: %v", project, name, err)
		return
	}
	resp.Columns = len(cols)
}

// readTableSchema declares a dataset's columns from its table, with the
// variables its address may use.
func (s *Server) readTableSchema(ctx context.Context, client *dss.Client, project, name string) ([]dss.Column, error) {
	return client.InferSchema(ctx, project, name, s.tableVars(ctx, client, project))
}

// tableVars are the variables a table's address may use.
func (s *Server) tableVars(ctx context.Context, client *dss.Client, project string) dss.VarSources {
	vars, err := s.variableSources(ctx, client, project, false)
	if err != nil {
		// A table name with ${…} in it says so, and one without still reads.
		return dss.VarSources{Project: project}
	}
	return vars.src
}

// handleDatasetSchema reads a dataset's columns from its table. Three asks on
// one route, because they are one act at three stages: with neither preview nor
// token it declares the columns of a dataset that has none — the same act as on
// creation; with preview it compares a declared schema with the table and
// writes nothing; with the token that comparison answered, it replaces the
// schema, provided the comparison still holds.
func (s *Server) handleDatasetSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body struct {
		Instance string `json:"instance"`
		Project  string `json:"project"`
		Name     string `json:"name"`
		Preview  bool   `json:"preview"`
		Token    string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project, body.Name = strings.TrimSpace(body.Project), strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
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

	switch {
	case body.Preview:
		refresh, err := client.PreviewSchema(ctx, body.Project, body.Name, s.tableVars(ctx, client, body.Project))
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: dssMessage(err)})
			return
		}
		writeJSON(w, http.StatusOK, refresh)
		return
	case body.Token != "":
		refresh, err := client.ReplaceSchema(ctx, body.Project, body.Name, s.tableVars(ctx, client, body.Project), body.Token)
		if errors.Is(err, dss.ErrSchemaMoved) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: dssMessage(err)})
			return
		}
		if !refresh.Identical {
			s.invalidate(client.Instance().Name + "/" + body.Project)
		}
	default:
		if _, err := s.readTableSchema(ctx, client, body.Project, body.Name); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: dssMessage(err)})
			return
		}
		// The column index is built from declared schemas.
		s.invalidate(client.Instance().Name + "/" + body.Project)
	}

	settings, err := client.DatasetSettings(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	log.Printf("ui: schéma de %s/%s lu depuis sa table sur %s", body.Project, body.Name, client.Instance().Name)
	writeJSON(w, http.StatusOK, &DatasetResponse{
		Project:  body.Project,
		Settings: settings,
		Editable: true,
		SavedAt:  time.Now().Format(time.RFC3339),
	})
}

// invalidate drops everything remembered about a project. A creation changes
// both the graph and the column index, and there is no patching either of them
// from here: what was added has a position in a layout this process has not
// computed yet.
func (s *Server) invalidate(key string) {
	s.forget(key)
	s.cacheMu.Lock()
	delete(s.columns, key)
	s.cacheMu.Unlock()
}

func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
