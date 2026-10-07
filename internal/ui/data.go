package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"dku/internal/dss"
)

// Looking at rows: a dataset's first lines, and what a recipe's query returns.
//
// Both answers are bounded reads, computed and annotated here — which columns
// are numbers, whether there were more rows, what an empty cell can mean — so
// that the page draws a table and nothing else.

// runRequest asks for a recipe's query to be run. Unbounded is the second
// press: the answer to "this query cannot be limited on the database side,
// run it whole anyway?".
type runRequest struct {
	Instance  string `json:"instance"`
	Project   string `json:"project"`
	Name      string `json:"name"`
	Unbounded bool   `json:"unbounded"`
	// Writes says the statements that change more than the session were seen
	// and are wanted: the second press of a button that asked first.
	Writes bool `json:"writes"`
	// Statement picks one (1-based) when the recipe's text holds several.
	Statement int `json:"statement"`
}

// RunResponse is a query run, or the question asked before running it.
type RunResponse struct {
	*dss.QueryResult

	// NeedsConfirm is set, and nothing has run, when the query would run
	// whole on the database; Why says why it cannot be limited.
	NeedsConfirm bool              `json:"needsConfirm,omitempty"`
	Why          string            `json:"why,omitempty"`
	Pending      dss.PreparedQuery `json:"pending,omitempty"`

	// Statements is set, and nothing has run, when the text holds several:
	// which one is the result is the caller's to say, not a guess.
	Statements []dss.Statement `json:"statements,omitempty"`

	// WillWrite is set, and nothing has run, when the script holds statements
	// that can change data beyond its session: they are named, and run only
	// when asked again with the request's Writes.
	WillWrite []dss.Statement `json:"willWrite,omitempty"`

	// Wrote says the script ran with statements that change more than its
	// session, which the caller had been told of and asked for.
	Wrote bool `json:"wrote,omitempty"`

	// Steps is set when a script ran: every statement, in the order they ran
	// in one session, the last being the one whose rows these are.
	Steps []dss.Statement `json:"steps,omitempty"`

	// Variables are what was substituted into the text before it was sent.
	Variables []dss.VarRef `json:"variables,omitempty"`
}

// handleRecipeRun runs a SQL recipe's query, as DSS holds it, on the
// connection its inputs share, and returns the first rows.
func (s *Server) handleRecipeRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body runRequest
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
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	recipe, err := client.Recipe(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	if ok, reason := runnable(recipe.Type()); !ok {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: reason})
		return
	}

	inputs, outputs := dss.RecipeInputs(recipe.Recipe), dss.RecipeOutputs(recipe.Recipe)
	defs, err := s.definitionsOf(ctx, client, body.Project, append(append([]string{}, inputs...), outputs...))
	if err != nil {
		writeError(w, err)
		return
	}
	target, err := dss.QueryTargetOf(inputs, outputs, defs)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}

	vars, err := s.variableSources(ctx, client, body.Project, false)
	if err != nil {
		writeError(w, err)
		return
	}
	text, refs, missing := dss.Substitute(recipe.Payload, vars.src)
	if len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Error: fmt.Sprintf("Sans valeur pour ${%s}, la requête n'est pas celle que DSS exécuterait : elle n'est pas envoyée.", strings.Join(missing, "}, ${")),
		})
		return
	}
	// Several statements are one script, and a script runs in one session —
	// but only where this client can send it as one: Snowflake's SQL API takes
	// the whole text in a single request, while DSS's query API runs one query
	// on a connection of its own choosing and says nothing of which statement
	// the rows are from. There the statements are listed and one is chosen.
	var (
		prepared dss.PreparedQuery
		steps    []dss.Statement
		wrote    bool
	)
	stmts := dss.SplitStatements(text)
	direct := client.DirectName(target) != ""
	if len(stmts) > 1 || (direct && len(stmts) == 1 && !stmts[0].Read) {
		if direct {
			steps = stmts
			var writes []dss.Statement
			if prepared, writes, err = dss.PrepareScript(stmts, target.Type, dss.SampleLimit); err != nil {
				writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
				return
			}
			wrote = len(writes) > 0
			if wrote && !body.Writes {
				writeJSON(w, http.StatusOK, &RunResponse{WillWrite: writes, Pending: prepared, Variables: refs})
				return
			}
		} else {
			if body.Statement < 1 || body.Statement > len(stmts) {
				writeJSON(w, http.StatusOK, &RunResponse{Statements: stmts, Variables: refs,
					Why: "Par DSS, une requête s'exécute seule, sur une connexion qu'on ne choisit pas : les instructions ne peuvent pas partager une session. La lecture directe de Snowflake (Réglages) les exécute à la suite, dans la même."})
				return
			}
			text = stmts[body.Statement-1].SQL
		}
	}
	if steps == nil {
		if prepared, err = dss.PrepareQuery(text, target.Type, dss.SampleLimit); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
			return
		}
	}
	if !prepared.Bounded && !body.Unbounded {
		writeJSON(w, http.StatusOK, &RunResponse{NeedsConfirm: true, Why: prepared.Why, Pending: prepared, Variables: refs})
		return
	}

	res, err := client.RunQuery(ctx, body.Project, target, prepared, dss.SampleLimit)
	if err != nil {
		log.Printf("ui: requête de %s/%s refusée sur %s: %v", body.Project, body.Name, target.Connection, err)
		if dss.IsForbidden(err) {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "La requête a échoué : " + dssMessage(err)})
		return
	}
	writeJSON(w, http.StatusOK, &RunResponse{QueryResult: res, Variables: refs, Steps: steps, Wrote: wrote})
}

// runnable says which recipes have a query to run: a sql_query is one
// SELECT. A script is statements, and a Spark or Hive query does not run on
// a connection.
func runnable(recipeType string) (bool, string) {
	if recipeType == "sql_query" {
		return true, ""
	}
	return false, fmt.Sprintf("Une recipe %s ne s'exécute pas ici : seules les recipes sql_query, qui sont une seule lecture, ont un résultat à montrer.", recipeType)
}

// definitionsOf reads the definitions of a recipe's datasets: from the
// project's listing, which is shared and usually already read, and one by one
// for a dataset of another project.
func (s *Server) definitionsOf(ctx context.Context, client *dss.Client, project string, refs []string) (map[string]map[string]any, error) {
	listing, err := client.ListDatasets(ctx, project)
	if err != nil {
		return nil, err
	}
	byName := map[string]map[string]any{}
	for _, def := range listing {
		if n, _ := def["name"].(string); n != "" {
			byName[n] = def
		}
	}
	out := map[string]map[string]any{}
	for _, ref := range refs {
		if def, ok := byName[ref]; ok {
			out[ref] = def
			continue
		}
		if at := strings.Index(ref, "."); at > 0 {
			if def, err := client.Dataset(ctx, ref[:at], ref[at+1:]); err == nil {
				out[ref] = def
			}
		}
	}
	return out, nil
}

// dssMessage is DSS's own words for a failure, without the method and path
// this client puts in front of them for its log.
func dssMessage(err error) string {
	var ae *dss.APIError
	if errors.As(err, &ae) {
		return ae.Message
	}
	return err.Error()
}
