package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
)

// The scenario endpoints.
//
// Two shapes, because two questions are asked. The listing reads every
// scenario of a project and returns what each of them builds, which is what the
// flow is painted from — and the reading is parallel because it is one request
// per scenario and the answer is useless in pieces. Opening one returns its
// settings verbatim alongside that reading: the interpretation is for the eye,
// the settings are what gets written back.
//
// Writing is a re-read, a named change, and a save. The frontend never sends a
// settings blob it has been holding: the one place it does is the raw editor,
// where the blob *is* the user's edit.

// ScenarioListResponse is every scenario of a project, read.
type ScenarioListResponse struct {
	Project   string              `json:"project"`
	Instance  string              `json:"instance"`
	Scenarios []*dss.ScenarioView `json:"scenarios"`

	// Lost is the scenarios whose settings could not be read. They are the
	// reason a coverage map is not a proof: an object nothing appears to build
	// may be built by one of these.
	Lost []dss.Unread `json:"lost,omitempty"`

	// Coverage crosses what the scenarios build with what the flow says is
	// built at all. Computed here rather than in the browser for the usual
	// reason, and because it needs the graph, which the browser has only as
	// coordinates.
	Coverage *dss.Coverage `json:"coverage,omitempty"`
}

func (s *Server) handleScenarios(w http.ResponseWriter, r *http.Request) {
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

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	list, err := client.ListScenarios(ctx, project)
	if err != nil {
		writeError(w, err)
		return
	}

	// One request per scenario, run together: they are independent reads and
	// the client's own concurrency limit is what keeps them from becoming a
	// burst. A scenario that cannot be read costs that scenario, and is named.
	views := make([]*dss.ScenarioView, len(list))
	lost := make([]dss.Unread, len(list))
	var wg sync.WaitGroup
	for i, sc := range list {
		wg.Add(1)
		go func(i int, sc dss.Scenario) {
			defer wg.Done()
			def, err := client.ScenarioDef(ctx, project, sc.ID)
			if err != nil {
				lost[i] = dss.Unread{Ref: sc.ID, Reason: "définition illisible : " + err.Error()}
				return
			}
			views[i] = dss.ReadScenario(def.Settings)
		}(i, sc)
	}
	wg.Wait()

	resp := &ScenarioListResponse{
		Project:   project,
		Instance:  client.Instance().Name,
		Scenarios: []*dss.ScenarioView{},
	}
	for i := range list {
		if views[i] != nil {
			resp.Scenarios = append(resp.Scenarios, views[i])
			continue
		}
		resp.Lost = append(resp.Lost, lost[i])
	}

	// The graph, for the half of the coverage the scenarios cannot supply: what
	// is built at all. Its absence costs the orphans, not the listing — the
	// scenarios and what each of them builds are already the larger half.
	graph, err := s.graphFor(ctx, client, project)
	if err != nil {
		log.Printf("ui: flow de %s indisponible, couverture sans orphelins: %v", project, err)
	}
	resp.Coverage = dss.CoverageOf(graph, resp.Scenarios)
	writeJSON(w, http.StatusOK, resp)
}

// ScenarioResponse is one scenario open: what it does, and what it is.
type ScenarioResponse struct {
	Project string            `json:"project"`
	ID      string            `json:"id"`
	View    *dss.ScenarioView `json:"view"`

	// Settings is the definition exactly as DSS returned it. It is what the raw
	// editor shows and what a save is built from, and it is sent whole rather
	// than summarised for the same reason it is stored whole.
	Settings map[string]any `json:"settings"`

	// Text is the definition as a paragraph of configuration: the handful of
	// fields that matter, in the words the rest of the window uses. Rendered
	// here for the same reason everything else is — the page paints.
	Text string `json:"text"`

	Payload     string `json:"payload,omitempty"`
	PayloadRead bool   `json:"payloadRead"`

	Runs []dss.ScenarioRun `json:"runs,omitempty"`

	// RunsNote says why there is no history rather than leaving an empty list
	// to be read as "it has never run".
	RunsNote string `json:"runsNote,omitempty"`

	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

func (s *Server) handleScenario(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readScenario(w, r)
	case http.MethodPut:
		s.writeScenario(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
	}
}

func (s *Server) readScenario(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	id := strings.TrimSpace(q.Get("id"))
	if project == "" || id == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et id requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	def, err := client.ScenarioDef(ctx, project, id)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &ScenarioResponse{
		Project:     project,
		ID:          id,
		View:        dss.ReadScenario(def.Settings),
		Settings:    def.Settings,
		Text:        dss.RenderScenario(def.Settings),
		Payload:     def.Payload,
		PayloadRead: def.PayloadRead,
	}
	resp.Editable, resp.Reason = scenarioEditability(client.Instance())

	// The history is decoration over a definition that is already complete:
	// failing to read it costs the runs, not the scenario.
	if runs, err := client.ScenarioRuns(ctx, project, id, 10); err != nil {
		resp.RunsNote = "historique illisible : " + err.Error()
	} else {
		resp.Runs = runs
	}
	writeJSON(w, http.StatusOK, resp)
}

// scenarioEditability answers the same question editability does for recipes,
// and in the same terms: an automation node holds what was deployed, and
// editing it there is how the next deployment silently loses the change.
func scenarioEditability(inst interface{ Writable() bool }) (bool, string) {
	if !inst.Writable() {
		return false, "Cette instance est en lecture seule : un scénario s'y modifie par déploiement, pas à la main."
	}
	return true, ""
}

// scenarioUpdate is one named change to one scenario.
//
// Exactly one of the fields below is acted on, and the server re-reads the
// scenario before applying it. That is the round trip: what is written is what
// a read returned with only the named field replaced, and never a body the
// frontend has been holding — except for Settings, where the body *is* the
// user's edit of exactly such a read.
type scenarioUpdate struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	ID       string `json:"id"`

	Active   *bool          `json:"active,omitempty"`
	Step     *stepToggle    `json:"step,omitempty"`
	Trigger  *triggerTime   `json:"trigger,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	Payload  *string        `json:"payload,omitempty"`

	// Text is the configuration paragraph, edited. It is not written: it is
	// compared to the rendering of the definition the server re-reads, and each
	// difference becomes one of the named changes above.
	Text *string `json:"text,omitempty"`

	// The edits that spare the raw JSON. Each is one named change to one step,
	// applied to the definition the server has just re-read — the same contract
	// as the three above, over the part of a scenario people actually change.
	Mode    *stepMode    `json:"mode,omitempty"`
	Objects *stepObjects `json:"objects,omitempty"`
	Move    *stepMove    `json:"move,omitempty"`
	Remove  *stepRef     `json:"remove,omitempty"`
	Copy    *stepRef     `json:"copy,omitempty"`
	Raw     *stepRaw     `json:"raw,omitempty"`
}

// stepMode changes what a build step does to what it builds.
type stepMode struct {
	Index int    `json:"index"`
	Mode  string `json:"mode"`
}

// stepObjects adds or removes one object from a build step.
type stepObjects struct {
	Index int    `json:"index"`
	Add   string `json:"add,omitempty"`
	Drop  string `json:"drop,omitempty"`

	// Kind is what the flow says the added object is, so the item written
	// carries the type DSS expects rather than a guess at it.
	Kind string `json:"kind,omitempty"`
}

type stepMove struct {
	Index int `json:"index"`
	To    int `json:"to"`
}

type stepRef struct {
	Index int `json:"index"`
}

// stepRaw replaces one step whole, from its own JSON. The escape hatch, cut
// down from the whole scenario to the twenty lines of one step.
type stepRaw struct {
	Index int            `json:"index"`
	Step  map[string]any `json:"step"`
}

// buildModes are the modes this client offers, in DSS's spelling. Only the ones
// it can also name in French: a mode offered and then displayed as a raw
// constant is a control that asks the user to know DSS's vocabulary.
var buildModes = []string{
	"RECURSIVE_BUILD",
	"RECURSIVE_FORCED_BUILD",
	"NON_RECURSIVE_FORCED_BUILD",
}

type stepToggle struct {
	Index   int  `json:"index"` // 1-based, as the panel numbers them
	Enabled bool `json:"enabled"`
}

type triggerTime struct {
	Index  int `json:"index"` // 1-based
	Hour   int `json:"hour"`
	Minute int `json:"minute"`
}

func (s *Server) writeScenario(w http.ResponseWriter, r *http.Request) {
	var body scenarioUpdate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible : " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.ID = strings.TrimSpace(body.ID)
	if body.Project == "" || body.ID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et id requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := scenarioEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	current, err := client.ScenarioDef(ctx, body.Project, body.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	// The script is its own endpoint and its own save.
	if body.Payload != nil {
		if !current.PayloadRead {
			writeJSON(w, http.StatusConflict, errorResponse{
				Error: "le script de ce scénario n'a pas pu être relu : enregistrer écraserait quelque chose qui n'a pas été vu.",
			})
			return
		}
		if *body.Payload != current.Payload {
			if err := client.SaveScenarioPayload(ctx, body.Project, body.ID, *body.Payload); err != nil {
				writeError(w, err)
				return
			}
			current.Payload = *body.Payload
		}
	}

	settings := current.Settings
	changed := false
	switch {
	case body.Text != nil:
		plan, err := planScenarioText(settings, *body.Text)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		for _, step := range plan {
			did, err := applyScenarioChange(settings, step)
			if err != nil {
				// Half of a plan applied is worse than none: the refusal names
				// the step that could not be made, and the rest is not tried.
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
				return
			}
			changed = changed || did
		}
	case body.Settings != nil:
		settings, changed = body.Settings, true
	default:
		if changed, err = applyScenarioChange(settings, body); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
	}
	if changed {
		if err := client.SaveScenario(ctx, body.Project, body.ID, settings); err != nil {
			writeError(w, err)
			return
		}
	}

	writeJSON(w, http.StatusOK, &ScenarioResponse{
		Project:     body.Project,
		ID:          body.ID,
		View:        dss.ReadScenario(settings),
		Settings:    settings,
		Text:        dss.RenderScenario(settings),
		Payload:     current.Payload,
		PayloadRead: current.PayloadRead,
		Editable:    true,
	})
}

// applyScenarioChange replaces one field of a definition that was just read.
//
// It reaches into the map rather than rebuilding it, which is the whole point:
// everything it does not touch goes back exactly as DSS sent it, including the
// fields this client has never heard of.
func applyScenarioChange(settings map[string]any, body scenarioUpdate) (bool, error) {
	switch {
	case body.Active != nil:
		if cur, ok := settings["active"].(bool); ok && cur == *body.Active {
			return false, nil
		}
		settings["active"] = *body.Active
		return true, nil

	case body.Step != nil:
		steps, err := stepsOf(settings)
		if err != nil {
			return false, err
		}
		if body.Step.Index < 1 || body.Step.Index > len(steps) {
			return false, fmt.Errorf("étape %d : ce scénario en a %d", body.Step.Index, len(steps))
		}
		step := steps[body.Step.Index-1]
		_, hasEnabled := step["enabled"]
		_, hasDisabled := step["disabled"]
		if !hasEnabled && !hasDisabled {
			// The step has no on/off field of its own, and writing one in would
			// be writing a field this instance does not read: the switch would
			// appear to work and do nothing. Same refusal as a trigger whose
			// shape was never read.
			return false, fmt.Errorf("étape %d : cette instance ne porte pas d'état activé/désactivé sur ses étapes, il ne peut pas être écrit d'ici", body.Step.Index)
		}
		if hasEnabled {
			step["enabled"] = body.Step.Enabled
		}
		// Both are kept in step when both are there: a stale "disabled" beside
		// a fresh "enabled" would make the result depend on which one the
		// instance reads first.
		if hasDisabled {
			step["disabled"] = !body.Step.Enabled
		}
		return true, nil

	case body.Mode != nil:
		step, err := stepAt(settings, body.Mode.Index)
		if err != nil {
			return false, err
		}
		if !slices.Contains(buildModes, body.Mode.Mode) {
			return false, fmt.Errorf("mode de construction inconnu : %s", body.Mode.Mode)
		}
		params, err := stepParams(step, body.Mode.Index)
		if err != nil {
			return false, err
		}
		// jobType where the instance put it, and only there: writing both
		// spellings would leave a scenario carrying two modes, and which one
		// wins would be DSS's business rather than the user's.
		key := "jobType"
		if _, ok := params["buildMode"]; ok {
			key = "buildMode"
		}
		if cur, _ := params[key].(string); cur == body.Mode.Mode {
			return false, nil
		}
		params[key] = body.Mode.Mode
		return true, nil

	case body.Objects != nil:
		step, err := stepAt(settings, body.Objects.Index)
		if err != nil {
			return false, err
		}
		params, err := stepParams(step, body.Objects.Index)
		if err != nil {
			return false, err
		}
		return changeBuilds(params, *body.Objects)

	case body.Move != nil:
		steps, err := stepsOf(settings)
		if err != nil {
			return false, err
		}
		from, to := body.Move.Index-1, body.Move.To-1
		if from < 0 || from >= len(steps) || to < 0 || to >= len(steps) {
			return false, fmt.Errorf("étape %d → %d : ce scénario en a %d", body.Move.Index, body.Move.To, len(steps))
		}
		if from == to {
			return false, nil
		}
		order := make([]any, 0, len(steps))
		for i, st := range steps {
			if i != from {
				order = append(order, st)
			}
		}
		order = append(order[:to], append([]any{steps[from]}, order[to:]...)...)
		settings["params"].(map[string]any)["steps"] = order
		return true, nil

	case body.Remove != nil:
		steps, err := stepsOf(settings)
		if err != nil {
			return false, err
		}
		if body.Remove.Index < 1 || body.Remove.Index > len(steps) {
			return false, fmt.Errorf("étape %d : ce scénario en a %d", body.Remove.Index, len(steps))
		}
		order := make([]any, 0, len(steps)-1)
		for i, st := range steps {
			if i != body.Remove.Index-1 {
				order = append(order, st)
			}
		}
		settings["params"].(map[string]any)["steps"] = order
		return true, nil

	case body.Copy != nil:
		// Adding a step is copying one, for the same reason creating a scenario
		// is copying one: a step's shape carries a dozen fields this client does
		// not read, and one written here would be a payload nobody has seen DSS
		// accept. The copy keeps everything but the id, which has to be its own.
		steps, err := stepsOf(settings)
		if err != nil {
			return false, err
		}
		if body.Copy.Index < 1 || body.Copy.Index > len(steps) {
			return false, fmt.Errorf("étape %d : ce scénario en a %d", body.Copy.Index, len(steps))
		}
		clone := deepCopyMap(steps[body.Copy.Index-1])
		if id, _ := clone["id"].(string); id != "" {
			clone["id"] = id + "_copie"
		}
		if name, _ := clone["name"].(string); name != "" {
			clone["name"] = name + " (copie)"
		}
		order := make([]any, 0, len(steps)+1)
		for i, st := range steps {
			order = append(order, st)
			if i == body.Copy.Index-1 {
				order = append(order, clone)
			}
		}
		settings["params"].(map[string]any)["steps"] = order
		return true, nil

	case body.Raw != nil:
		steps, err := stepsOf(settings)
		if err != nil {
			return false, err
		}
		if body.Raw.Index < 1 || body.Raw.Index > len(steps) {
			return false, fmt.Errorf("étape %d : ce scénario en a %d", body.Raw.Index, len(steps))
		}
		if body.Raw.Step == nil {
			return false, fmt.Errorf("étape %d : définition vide", body.Raw.Index)
		}
		raw := settings["params"].(map[string]any)["steps"].([]any)
		raw[body.Raw.Index-1] = body.Raw.Step
		return true, nil

	case body.Trigger != nil:
		triggers, _ := settings["triggers"].([]any)
		if body.Trigger.Index < 1 || body.Trigger.Index > len(triggers) {
			return false, fmt.Errorf("déclencheur %d : ce scénario en a %d", body.Trigger.Index, len(triggers))
		}
		trigger, ok := triggers[body.Trigger.Index-1].(map[string]any)
		if !ok {
			return false, fmt.Errorf("déclencheur %d illisible", body.Trigger.Index)
		}
		params, ok := trigger["params"].(map[string]any)
		if !ok {
			// No params to reach into: the hour would have to be written into a
			// shape that was never read, which is how a trigger of a kind this
			// client does not know gets quietly rewritten.
			return false, fmt.Errorf("déclencheur %d : sa forme n'a pas été lue, son heure ne peut pas être changée d'ici", body.Trigger.Index)
		}
		params["hour"] = body.Trigger.Hour
		params["minute"] = body.Trigger.Minute
		return true, nil
	}
	return false, fmt.Errorf("aucune modification demandée")
}

func stepsOf(settings map[string]any) ([]map[string]any, error) {
	params, ok := settings["params"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ce scénario n'a pas d'étapes lisibles")
	}
	raw, ok := params["steps"].([]any)
	if !ok {
		return nil, fmt.Errorf("ce scénario n'a pas d'étapes lisibles")
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		step, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("une étape de ce scénario est illisible")
		}
		out = append(out, step)
	}
	return out, nil
}

// ScenarioRunResponse is what starting a scenario gives back.
type ScenarioRunResponse struct {
	Project string `json:"project"`
	ID      string `json:"id"`
	RunID   string `json:"runId,omitempty"`

	// Note says what could not be learned of the run that was just started. DSS
	// answers a trigger with a handle whose spelling varies, and a run that
	// started but cannot be named afterwards is worth saying out loud rather
	// than leaving as an empty id the panel would poll forever.
	Note string `json:"note,omitempty"`
}

func (s *Server) handleScenarioRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body struct {
		Instance string `json:"instance"`
		Project  string `json:"project"`
		ID       string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible : " + err.Error()})
		return
	}
	body.Project, body.ID = strings.TrimSpace(body.Project), strings.TrimSpace(body.ID)
	if body.Project == "" || body.ID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et id requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// Running a scenario is the one thing here that makes an instance do work
	// nobody asked it for at that moment, so the same rule as a build: an
	// automation node is where deployed things run on their own schedule, and
	// starting one by hand from this window is not what this client is for.
	if !client.Instance().Writable() {
		writeJSON(w, http.StatusForbidden, errorResponse{
			Error: "Cette instance est en lecture seule : ses scénarios s'y déclenchent seuls.",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	runID, err := client.RunScenario(ctx, body.Project, body.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &ScenarioRunResponse{Project: body.Project, ID: body.ID, RunID: runID}
	if runID == "" {
		resp.Note = "Scénario lancé, mais l'instance n'a pas nommé l'exécution : son avancement se lit dans l'historique."
	}
	log.Printf("ui: scénario %s/%s lancé sur %s (run %q)", body.Project, body.ID, client.Instance().Name, runID)
	writeJSON(w, http.StatusOK, resp)
}

// scenarioCreate is a new scenario, asked for as a copy of one that already
// works on this instance.
type scenarioCreate struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	From     string `json:"from"`
	ID       string `json:"id"`
	Name     string `json:"name"`
}

func (s *Server) handleScenarioCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body scenarioCreate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible : " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.ID = strings.TrimSpace(body.ID)
	body.From = strings.TrimSpace(body.From)
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		body.Name = body.ID
	}
	if body.Project == "" || body.ID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et id requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := scenarioEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if _, err := client.NewScenario(ctx, body.Project, body.From, body.ID, body.Name); err != nil {
		writeError(w, err)
		return
	}
	log.Printf("ui: scénario %s/%s créé sur %s, copié de %s",
		body.Project, body.ID, client.Instance().Name, body.From)

	// Re-read rather than echo what was posted: what the instance kept is the
	// only account of the new scenario worth showing, and it is what the panel
	// will be editing a second later.
	def, err := client.ScenarioDef(ctx, body.Project, body.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, &ScenarioResponse{
			Project: body.Project, ID: body.ID, Editable: true,
			Reason: "Scénario créé, mais sa relecture a échoué : rouvrez-le depuis la liste.",
		})
		return
	}
	writeJSON(w, http.StatusOK, &ScenarioResponse{
		Project:  body.Project,
		ID:       body.ID,
		View:     dss.ReadScenario(def.Settings),
		Settings: def.Settings,
		Text:     dss.RenderScenario(def.Settings),
		Payload:  def.Payload, PayloadRead: def.PayloadRead,
		Editable: true,
	})
}

// stepAt is one step of a definition, by the number the panel shows.
func stepAt(settings map[string]any, index int) (map[string]any, error) {
	steps, err := stepsOf(settings)
	if err != nil {
		return nil, err
	}
	if index < 1 || index > len(steps) {
		return nil, fmt.Errorf("étape %d : ce scénario en a %d", index, len(steps))
	}
	return steps[index-1], nil
}

// stepParams is a step's parameters, and refuses to make one up.
//
// A step whose params were never read is one whose shape this client does not
// hold. Creating the map to write into it would be inventing the half of the
// step that matters.
func stepParams(step map[string]any, index int) (map[string]any, error) {
	params, ok := step["params"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("étape %d : ses paramètres n'ont pas été lus, ils ne peuvent pas être modifiés d'ici", index)
	}
	return params, nil
}

// changeBuilds adds or drops one object from a build step.
//
// Adding copies the shape of an item already in the scenario rather than
// writing one: a build item carries fields beyond the name — the partition
// spec, and whatever this DSS version adds — and a copy keeps them. With
// nothing to copy anywhere in the scenario, this refuses, the same way creating
// a scenario refuses without a model.
func changeBuilds(params map[string]any, want stepObjects) (bool, error) {
	items, _ := params["builds"].([]any)

	if want.Drop != "" {
		kept := make([]any, 0, len(items))
		dropped := false
		for _, raw := range items {
			if item, ok := raw.(map[string]any); ok && buildItemRef(item) == want.Drop {
				dropped = true
				continue
			}
			kept = append(kept, raw)
		}
		if !dropped {
			return false, fmt.Errorf("%s n'est pas construit par cette étape", want.Drop)
		}
		params["builds"] = kept
		return true, nil
	}

	if want.Add == "" {
		return false, fmt.Errorf("aucun objet à ajouter ni à retirer")
	}
	for _, raw := range items {
		if item, ok := raw.(map[string]any); ok && buildItemRef(item) == want.Add {
			return false, nil
		}
	}
	model := firstBuildItem(items)
	if model == nil {
		return false, fmt.Errorf("cette étape ne construit encore rien : ajoutez le premier objet depuis DSS, les suivants s'en inspireront")
	}
	item := deepCopyMap(model)
	project, name, crossed := strings.Cut(want.Add, ".")
	if crossed {
		item["projectKey"], item["itemId"] = project, name
	} else {
		delete(item, "projectKey")
		item["itemId"] = want.Add
	}
	if want.Kind != "" {
		item["type"] = want.Kind
	}
	params["builds"] = append(items, item)
	return true, nil
}

// buildItemRef spells a build item the way the flow spells the object.
func buildItemRef(item map[string]any) string {
	name, _ := item["itemId"].(string)
	if name == "" {
		name, _ = item["id"].(string)
	}
	if project, _ := item["projectKey"].(string); project != "" {
		return project + "." + name
	}
	return name
}

func firstBuildItem(items []any) map[string]any {
	for _, raw := range items {
		if item, ok := raw.(map[string]any); ok {
			return item
		}
	}
	return nil
}

// deepCopyMap copies a payload so that an edit to the copy cannot reach the one
// that was read.
func deepCopyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = deepCopyValue(item)
		}
		return out
	}
	return v
}

func (s *Server) handleScenarioDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	id := strings.TrimSpace(q.Get("id"))
	against := strings.TrimSpace(q.Get("against"))
	if project == "" || id == "" || against == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project, id et against requis"})
		return
	}
	here, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	there, err := s.client(against)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	diff, err := dss.CompareScenario(ctx, here, there, project, id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// ---- enregistrer le texte ----
//
// Le texte n'est jamais écrit dans DSS. On rend la définition telle qu'elle
// vient d'être relue, on parse les deux, et chaque différence devient l'un des
// changements nommés que le chemin d'écriture possède déjà. Ce qui arrive à DSS
// reste donc la charge utile qui a été lue, avec des champs remplacés.
//
// Ce que le texte ne sait pas exprimer est refusé en disant où le faire. Il sert
// à changer le *contenu* — quels objets, quel mode, actif ou non ; l'ordre, les
// ajouts et les suppressions d'étapes sont à un clic dans le panneau, et les
// exprimer ici demanderait de deviner quelle étape est devenue quelle autre.

// planScenarioEdits turns two parses into the changes that take one to the
// other, or says why it cannot.
func planScenarioEdits(before, after *dss.ScenarioText) ([]scenarioUpdate, error) {
	var plan []scenarioUpdate

	if after.ID != before.ID {
		return nil, fmt.Errorf("le scénario ne peut pas être renommé d'ici : %q est devenu %q", before.ID, after.ID)
	}
	if after.Name != before.Name {
		return nil, fmt.Errorf("le nom d'un scénario ne se change pas depuis ce texte")
	}
	if !slices.Equal(after.Triggers, before.Triggers) {
		return nil, fmt.Errorf("les déclencheurs se changent dans le panneau : leur période a une grammaire que ce texte ne sait pas écrire")
	}
	if after.Active != before.Active {
		active := after.Active
		plan = append(plan, scenarioUpdate{Active: &active})
	}

	if len(after.Steps) != len(before.Steps) {
		return nil, fmt.Errorf("ce texte a %d étapes et le scénario en a %d : ajouter, dupliquer ou supprimer une étape se fait dans le panneau",
			len(after.Steps), len(before.Steps))
	}

	for i := range before.Steps {
		was, now := before.Steps[i], after.Steps[i]
		index := i + 1

		if (len(was.Builds) > 0) != (len(now.Builds) > 0) {
			return nil, fmt.Errorf("étape %d : ce texte en change la nature, ce qui ne se fait pas d'ici", index)
		}
		if len(was.Builds) == 0 && was.Line != now.Line {
			return nil, fmt.Errorf("étape %d : cette étape se lit ici et se modifie dans sa définition (⋯)", index)
		}
		if was.Enabled != now.Enabled {
			plan = append(plan, scenarioUpdate{Step: &stepToggle{Index: index, Enabled: now.Enabled}})
		}
		if now.Mode != "" && now.Mode != was.Mode {
			mode := dss.ModeConstant(now.Mode)
			if mode == "" {
				return nil, fmt.Errorf("étape %d : mode inconnu %q", index, now.Mode)
			}
			plan = append(plan, scenarioUpdate{Mode: &stepMode{Index: index, Mode: mode}})
		}
		// Les retraits d'abord : ajouter puis retirer laisserait passer un texte
		// qui remplace tous les objets par un seul, en refusant sur l'étape
		// « ne construit plus rien » alors qu'elle en aura un à la fin.
		for _, ref := range was.Builds {
			if !slices.Contains(now.Builds, ref) {
				plan = append(plan, scenarioUpdate{Objects: &stepObjects{Index: index, Drop: ref}})
			}
		}
		for _, ref := range now.Builds {
			if !slices.Contains(was.Builds, ref) {
				plan = append(plan, scenarioUpdate{Objects: &stepObjects{Index: index, Add: ref}})
			}
		}
	}
	return plan, nil
}

// planScenarioText renders the definition as it stands, parses both sides, and
// returns the changes that take one to the other.
func planScenarioText(settings map[string]any, text string) ([]scenarioUpdate, error) {
	before, err := dss.ParseScenario(dss.RenderScenario(settings))
	if err != nil {
		// The rendering is this client's own and should always parse. That it
		// did not is a bug here, and saying so beats blaming what was typed.
		return nil, fmt.Errorf("la définition actuelle n'a pas pu être relue : %w", err)
	}
	after, err := dss.ParseScenario(text)
	if err != nil {
		return nil, err
	}
	return planScenarioEdits(before, after)
}
