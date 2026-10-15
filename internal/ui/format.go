package ui

import (
	"encoding/json"
	"net/http"
	"strings"

	"dku/internal/dss"
)

// isSQLType says whether a recipe's code is SQL, by the name of its type as
// the editor's colouring does.
func isSQLType(recipeType string) bool {
	t := strings.ToLower(recipeType)
	return strings.Contains(t, "sql") || t == "hive" || t == "impala"
}

type formatRequest struct {
	Type string `json:"type"`
	Code string `json:"code"`
}

// FormatResponse is the code tidied, and how much changed.
type FormatResponse struct {
	Code    string `json:"code"`
	Changes int    `json:"changes"`
}

// handleFormat tidies SQL as the settings say. Nothing is read from or written
// to DSS: the editor puts the answer in the field, where it is saved like
// typing and undone like typing.
func (s *Server) handleFormat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body formatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	if !isSQLType(body.Type) {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "Seul le SQL se formate ici."})
		return
	}
	code, n := dss.FormatSQL(body.Code, s.formatOptions())
	writeJSON(w, http.StatusOK, &FormatResponse{Code: code, Changes: n})
}

type lintRequest struct {
	Type    string `json:"type"`
	Context string `json:"context"`
	Code    string `json:"code"`
	// Inputs are the tables the query can read, as the editor holds them: the
	// column names are checked against them.
	Inputs []dss.InputSchema `json:"inputs"`
}

// LintResponse is what a reading of the SQL found worth a look, each remark
// with the words it is about.
type LintResponse struct {
	Notes []dss.LintNote `json:"notes"`
}

// handleLint reads the text in the field, not the text DSS holds: the marks
// follow the typing, and nothing is read from or written to DSS. The console
// has no recipe type, so it says where the text will run instead.
func (s *Server) handleLint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body lintRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	ctx := dss.LintRecipe
	if body.Context == string(dss.LintConsole) {
		ctx = dss.LintConsole
	} else if !isSQLType(body.Type) {
		writeJSON(w, http.StatusOK, &LintResponse{Notes: []dss.LintNote{}})
		return
	}
	writeJSON(w, http.StatusOK, &LintResponse{Notes: dss.LintSQL(body.Code, ctx, body.Inputs, s.lintOptions())})
}

// formatOptions and lintOptions are the settings as the readers take them. Read
// at each request, so that a save is in force for the next keystroke.
func (s *Server) formatOptions() dss.FormatOptions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dss.FormatOptions{Keywords: dss.KeywordCase(s.cfg.SQLKeywords), Off: idSet(s.cfg.SQLFormatOff)}
}

func (s *Server) lintOptions() dss.LintOptions {
	f := s.formatOptions()
	s.mu.Lock()
	defer s.mu.Unlock()
	return dss.LintOptions{Off: idSet(s.cfg.SQLLintOff), Format: f}
}

func idSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
