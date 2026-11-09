package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
)

// The console: SQL typed by hand, sent to Snowflake directly.
//
// It is the recipe run without the recipe. The text goes through the same
// path — variables replaced, the last statement limited, what writes named and
// asked about before it is sent — and the same answer comes back, so the page
// draws it with the same code. What differs is only where the text comes from
// and where it runs: there is no recipe whose inputs say which connection, so
// the connection is chosen, among the ones the settings read directly.
//
// Snowflake only. A query through DSS runs one statement on a connection of its
// own choosing, with no session to speak of; a console that behaved like that
// for some connections and like a session for others would be two tools under
// one name.

// ConsoleResponse is what the console can do, and with what to complete.
type ConsoleResponse struct {
	// Ready says there is a Snowflake to send to; Why says what is missing
	// when there is not, in words the button's tooltip can carry.
	Ready bool   `json:"ready"`
	Why   string `json:"why,omitempty"`

	// Who the text runs as. The rows come with the token's rights and not the
	// connection's, which is worth having on screen next to a Run button.
	Account   string `json:"account,omitempty"`
	Role      string `json:"role,omitempty"`
	Warehouse string `json:"warehouse,omitempty"`
	Database  string `json:"database,omitempty"`
	Schema    string `json:"schema,omitempty"`

	// Connections are the DSS connections read directly, and Connection the
	// one in use. It scopes the completion — whose tables are offered — and
	// nothing else: the account is the same for all of them.
	Connections []string `json:"connections,omitempty"`
	Connection  string   `json:"connection,omitempty"`

	// Inputs and Known are what the completion offers, only when a project was
	// asked for: the tables of the project's datasets on the connection, with
	// the columns they declare, and the variables a `${` can name.
	Inputs []dss.InputSchema `json:"inputs,omitempty"`
	Known  []dss.VarRow      `json:"known,omitempty"`

	// Notes say what could not be read, beside what was.
	Notes []string `json:"notes,omitempty"`
}

// consoleConfig is the Snowflake the settings describe, or why there is none.
func (s *Server) consoleConfig() (config.Snowflake, string) {
	s.mu.Lock()
	cfg := s.cfg.Snowflake
	s.mu.Unlock()
	switch {
	case strings.TrimSpace(cfg.Account) == "":
		return cfg, "Aucun compte Snowflake : renseignez-le dans les réglages."
	case len(cfg.Connections) == 0:
		return cfg, "Aucune connexion DSS n'est lue en direct dans Snowflake : nommez-en une dans les réglages."
	}
	if _, _, err := cfg.ResolveToken(s.secrets()); err != nil {
		return cfg, err.Error()
	}
	return cfg, ""
}

// handleConsole answers whether the console can run, and with a project, what
// it can complete. Without one it reads nothing from DSS: the button asks it on
// every project and has to be cheap.
func (s *Server) handleConsole(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	cfg, why := s.consoleConfig()
	resp := &ConsoleResponse{Why: why}
	if why != "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Ready = true
	resp.Account, resp.Role, resp.Warehouse = cfg.Account, cfg.Role, cfg.Warehouse
	resp.Database, resp.Schema = cfg.Database, cfg.Schema
	for _, c := range cfg.Connections {
		if c = strings.TrimSpace(c); c != "" {
			resp.Connections = append(resp.Connections, c)
		}
	}
	resp.Connection = resp.Connections[0]
	if want := strings.TrimSpace(q.Get("connection")); want != "" {
		if i := slices.IndexFunc(resp.Connections, func(c string) bool { return strings.EqualFold(c, want) }); i >= 0 {
			resp.Connection = resp.Connections[i]
		}
	}

	project := strings.TrimSpace(q.Get("project"))
	if project == "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// A failure here costs the completion, never the console: it is said, and
	// the text can still be typed and run.
	vars, verr := s.variableSources(ctx, client, project, false)
	if verr != nil {
		resp.Notes = append(resp.Notes, "Les variables du projet n'ont pas pu être lues : "+dssMessage(verr))
	} else {
		resp.Known = dss.ResolvedRows(vars.src)
	}
	listing, lerr := client.ListDatasets(ctx, project)
	if lerr != nil {
		resp.Notes = append(resp.Notes, "Les datasets du projet n'ont pas pu être lus : la complétion ne connaît pas leurs tables ("+dssMessage(lerr)+").")
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Inputs = consoleInputs(listing, resp.Connection, vars.src)
	if len(resp.Inputs) == 0 {
		resp.Notes = append(resp.Notes, "Aucun dataset de ce projet n'est une table de "+resp.Connection+" : la complétion n'offre que les mots du SQL.")
	}
	writeJSON(w, http.StatusOK, resp)
}

// consoleInputs are the datasets that are a table on the connection, as
// completion reads them. A dataset defined by a query has no table to name, and
// one whose table needs a variable this window cannot resolve has no name to
// offer — neither is listed rather than listed with a name that is not one.
func consoleInputs(listing []map[string]any, connection string, src dss.VarSources) []dss.InputSchema {
	var names []string
	defs := map[string]map[string]any{}
	for _, def := range listing {
		name, _ := def["name"].(string)
		if name == "" {
			continue
		}
		plan, _ := dss.PlanTable(def, src)
		if plan == nil || !strings.EqualFold(plan.Target.Connection, connection) {
			continue
		}
		names = append(names, name)
		defs[name] = def
	}
	slices.Sort(names)
	return dss.InputSchemas(names, defs, src)
}

// consoleRunRequest is a text to run on one of the connections read directly.
type consoleRunRequest struct {
	Instance   string `json:"instance"`
	Project    string `json:"project"`
	Connection string `json:"connection"`
	SQL        string `json:"sql"`
	Unbounded  bool   `json:"unbounded"`
	Writes     bool   `json:"writes"`
}

// handleConsoleRun runs what was typed. The answer is a recipe run's — see
// runText — including the two questions it can ask instead of running.
func (s *Server) handleConsoleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body consoleRunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Connection = strings.TrimSpace(body.Connection)
	if body.Project == "" || body.Connection == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et connection requis"})
		return
	}
	if strings.TrimSpace(body.SQL) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "Rien à exécuter : le texte est vide."})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if _, why := s.consoleConfig(); why != "" {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: why})
		return
	}
	// Asked of the client rather than of the settings: it is the client's
	// routing that decides where a query goes, and a console that read the
	// settings could name a connection the routing does not send to Snowflake.
	target := dss.QueryTarget{Connection: body.Connection, Type: "Snowflake"}
	if client.DirectName(target) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: fmt.Sprintf(
			"La connexion %s n'est pas lue en direct dans Snowflake (réglages) : la console ne s'adresse qu'à celles-là.", body.Connection)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	vars, err := s.variableSources(ctx, client, body.Project, false)
	if err != nil {
		writeError(w, err)
		return
	}
	text, refs, missing := dss.Substitute(body.SQL, vars.src)
	if len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Error: fmt.Sprintf("Sans valeur pour ${%s}, le texte n'est pas celui que DSS enverrait : il n'est pas envoyé.", strings.Join(missing, "}, ${")),
		})
		return
	}
	s.runText(ctx, w, client, body.Project, "console", target, typedText{body.SQL, vars.src, text}, refs,
		runRequest{Unbounded: body.Unbounded, Writes: body.Writes}, true)
}

// ConsoleTable is a dataset's table, as a first line of SQL.
type ConsoleTable struct {
	Connection string `json:"connection"`
	SQL        string `json:"sql"`
}

// handleConsoleTable answers what to type to look at a dataset: its table as
// the connection names it, variables replaced. It refuses, with the reason,
// rather than writing a name that is not one — a dataset defined by a query, a
// table that needs a variable this window cannot read, a connection that is
// not read directly.
func (s *Server) handleConsoleTable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project, name := strings.TrimSpace(q.Get("project")), strings.TrimSpace(q.Get("name"))
	if project == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et name requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	cfg, why := s.consoleConfig()
	if why != "" {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: why})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	defs, err := s.definitionsOf(ctx, client, project, []string{name})
	if err != nil {
		writeError(w, err)
		return
	}
	def := defs[name]
	if def == nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "La définition de " + name + " n'a pas pu être lue."})
		return
	}
	vars, err := s.variableSources(ctx, client, project, false)
	if err != nil {
		writeError(w, err)
		return
	}
	plan, reason := dss.PlanTable(def, vars.src)
	if plan == nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: name + " n'a pas de table à interroger : " + reason + "."})
		return
	}
	if !strings.EqualFold(plan.Target.Type, "Snowflake") || !slices.ContainsFunc(cfg.Connections, func(c string) bool {
		return strings.EqualFold(strings.TrimSpace(c), plan.Target.Connection)
	}) {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: fmt.Sprintf(
			"%s est sur la connexion %s (%s), qui n'est pas lue en direct dans Snowflake : la console ne s'y adresse pas.",
			name, plan.Target.Connection, plan.Target.Type)})
		return
	}
	writeJSON(w, http.StatusOK, &ConsoleTable{Connection: plan.Target.Connection, SQL: "SELECT *\nFROM " + plan.Table})
}
