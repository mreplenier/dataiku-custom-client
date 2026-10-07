package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
)

// The variables endpoint, and the lookup the recipe editor uses.
//
// Reading is one request for the project's two scopes and one for the
// instance's, which most keys cannot read — that refusal is kept as a reason
// rather than turned into an empty map, because "no instance variable is called
// that" and "the instance's variables could not be looked at" lead to different
// conclusions about a `${…}` nobody defines.

// VariablesResponse is a project's variables, as edited and as resolved.
type VariablesResponse struct {
	Project string `json:"project"`

	// The two scopes as text, indented and sorted: what the panel edits, and
	// what it sends back as the base a save is checked against.
	Standard string `json:"standard"`
	Local    string `json:"local"`

	// Rows is every variable with the value a recipe sees.
	Rows []dss.VarRow `json:"rows"`

	// InstanceUnread says why the instance's variables are not among the rows.
	InstanceUnread string `json:"instanceUnread,omitempty"`

	// What may be written, scope by scope, and why not.
	StandardEditable bool   `json:"standardEditable"`
	LocalEditable    bool   `json:"localEditable"`
	Reason           string `json:"reason,omitempty"`

	SavedAt string `json:"savedAt,omitempty"`
}

// variablesUpdate is a save. Base is the text each scope had when the panel
// read it; a scope sent without its base is refused rather than written blind.
type variablesUpdate struct {
	Instance string            `json:"instance"`
	Project  string            `json:"project"`
	Standard *string           `json:"standard"`
	Local    *string           `json:"local"`
	Base     map[string]string `json:"base"`
}

// variablesEditability: a design node edits both scopes. An automation node
// edits its locals — they are what it holds of its own, the reason the scope
// exists — and not the standard ones, which the next bundle overwrites.
func variablesEditability(inst config.Instance) (standard, local bool, reason string) {
	if inst.Writable() {
		return true, true, ""
	}
	if inst.Role == config.RoleAutomation {
		return false, true, fmt.Sprintf("Sur %s (automation), les variables standard viennent du bundle et seront remplacées au prochain déploiement : seules les locales se modifient ici.", inst.Name)
	}
	return false, false, fmt.Sprintf("L'instance %s est en lecture seule (rôle %s).", inst.Name, inst.Role)
}

// varCache keeps what a lookup needs for a minute, so that a recipe saved ten
// times in a row does not read the variables ten times. A save of the
// variables drops it.
type varCache struct {
	mu      sync.Mutex
	entries map[string]cachedVars
}

type cachedVars struct {
	src     dss.VarSources
	raw     map[string]any
	fetched time.Time
}

func (v *varCache) get(key string) (cachedVars, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	e, ok := v.entries[key]
	if !ok || time.Since(e.fetched) > CacheTTL {
		return cachedVars{}, false
	}
	return e, true
}

func (v *varCache) put(key string, e cachedVars) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.entries == nil {
		v.entries = map[string]cachedVars{}
	}
	v.entries[key] = e
}

func (v *varCache) drop(key string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.entries, key)
}

// variableSources reads, or reuses, everything a lookup consults. The
// project's scopes failing is an error; the instance's failing is a reason.
func (s *Server) variableSources(ctx context.Context, client *dss.Client, project string, fresh bool) (cachedVars, error) {
	key := client.Instance().Name + "/" + project
	if !fresh {
		if e, ok := s.vars.get(key); ok {
			// Declared on every read: it is configuration, not something DSS
			// said, and a settings save must not wait out the cache.
			e.src.Declared = client.Instance().Variables
			return e, nil
		}
	}
	var instVars map[string]any
	var instErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		instVars, instErr = client.InstanceVariables(ctx)
	}()
	raw, err := client.ProjectVariables(ctx, project)
	<-done
	if err != nil {
		return cachedVars{}, err
	}
	src := dss.SourcesOf(project, raw)
	switch {
	case instErr == nil:
		src.Instance = instVars
	case dss.IsForbidden(instErr):
		src.InstanceUnread = "réservées aux administrateurs"
	default:
		src.InstanceUnread = instErr.Error()
	}
	e := cachedVars{src: src, raw: raw, fetched: time.Now()}
	s.vars.put(key, e)
	e.src.Declared = client.Instance().Variables
	return e, nil
}

func (s *Server) handleVariables(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readVariables(w, r)
	case http.MethodPut:
		s.writeVariables(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
	}
}

func (s *Server) readVariables(w http.ResponseWriter, r *http.Request) {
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
	// Always fresh: the panel is where someone looks at what is there now.
	e, err := s.variableSources(ctx, client, project, true)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, variablesResponse(client.Instance(), project, e))
}

func variablesResponse(inst config.Instance, project string, e cachedVars) *VariablesResponse {
	resp := &VariablesResponse{
		Project:        project,
		Standard:       dss.ScopeText(e.raw, dss.ScopeStandard),
		Local:          dss.ScopeText(e.raw, dss.ScopeLocal),
		Rows:           dss.ResolvedRows(e.src),
		InstanceUnread: e.src.InstanceUnread,
	}
	resp.StandardEditable, resp.LocalEditable, resp.Reason = variablesEditability(inst)
	return resp
}

// writeVariables saves one scope or both, on a fresh read, and refuses a scope
// that changed in DSS since the panel read it: overwriting it would revert a
// change nobody on this side has seen.
func (s *Server) writeVariables(w http.ResponseWriter, r *http.Request) {
	var body variablesUpdate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	if body.Project == "" || (body.Standard == nil && body.Local == nil) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et au moins une portée requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	canStandard, canLocal, reason := variablesEditability(client.Instance())
	if (body.Standard != nil && !canStandard) || (body.Local != nil && !canLocal) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	// Parsed before anything is read: a typo is the typist's to fix, and it
	// costs DSS nothing to say so.
	edits := map[string]map[string]any{}
	for scope, text := range map[string]*string{dss.ScopeStandard: body.Standard, dss.ScopeLocal: body.Local} {
		if text == nil {
			continue
		}
		parsed, err := dss.ParseScope(*text)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Variables " + strings.TrimPrefix(scopeWord(scope), "variables ") + " : " + err.Error()})
			return
		}
		if _, ok := body.Base[scope]; !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "portée " + scope + " envoyée sans la version lue"})
			return
		}
		edits[scope] = parsed
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	raw, err := client.ProjectVariables(ctx, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	for scope := range edits {
		if !dss.SameScope(dss.ScopeText(raw, scope), body.Base[scope]) {
			writeJSON(w, http.StatusConflict, errorResponse{
				Error: fmt.Sprintf("Les %s ont changé dans DSS depuis l'ouverture du panneau : rien n'a été écrit.", scopeWord(scope)),
				Hint:  "Rouvrez le panneau pour partir de la version actuelle.",
			})
			return
		}
	}
	changed := false
	for scope, parsed := range edits {
		if dss.SameScope(dss.ScopeText(raw, scope), dss.ScopeText(map[string]any{scope: parsed}, scope)) {
			continue
		}
		raw[scope] = parsed
		changed = true
	}
	key := client.Instance().Name + "/" + body.Project
	if changed {
		if err := client.SaveProjectVariables(ctx, body.Project, raw); err != nil {
			writeError(w, err)
			return
		}
		log.Printf("ui: variables de %s enregistrées sur %s", body.Project, client.Instance().Name)
	}
	s.vars.drop(key)
	e, err := s.variableSources(ctx, client, body.Project, true)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := variablesResponse(client.Instance(), body.Project, e)
	if changed {
		resp.SavedAt = time.Now().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, resp)
}

func scopeWord(scope string) string {
	if scope == dss.ScopeLocal {
		return "variables locales"
	}
	return "variables standard"
}

// recipeVariables is what the editor shows under a SQL recipe: each `${…}` it
// uses and what DSS will put there. Nil for a recipe whose language DSS does
// not substitute into, and nil — not an error — when the variables cannot be
// read: the recipe is open either way.
func (s *Server) recipeVariables(ctx context.Context, client *dss.Client, project, recipeType, payload string) []dss.VarRef {
	if !substitutes(recipeType) || !strings.Contains(payload, "${") {
		return nil
	}
	e, err := s.variableSources(ctx, client, project, false)
	if err != nil {
		log.Printf("ui: variables de %s illisibles: %v", project, err)
		return nil
	}
	return dss.UsedVariables(payload, e.src)
}

// substitutes reports whether DSS expands `${…}` in a recipe of this type
// before running it: the SQL flavours do. A Python recipe reads its variables
// through the API, and a `${` in it is text.
func substitutes(recipeType string) bool {
	t := strings.ToLower(recipeType)
	return strings.Contains(t, "sql") || t == "hive" || t == "impala"
}
