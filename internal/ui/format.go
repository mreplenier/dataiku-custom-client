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

// lintOf is the remarks on a recipe's code, for the SQL ones.
func lintOf(recipeType, code string) []dss.LintNote {
	if !isSQLType(recipeType) {
		return nil
	}
	return dss.LintSQL(code)
}

type formatRequest struct {
	Type string `json:"type"`
	Code string `json:"code"`
}

// FormatResponse is the code tidied, and how much changed.
type FormatResponse struct {
	Code    string         `json:"code"`
	Changes int            `json:"changes"`
	Lint    []dss.LintNote `json:"lint,omitempty"`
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
	s.mu.Lock()
	words := dss.KeywordCase(s.cfg.SQLKeywords)
	s.mu.Unlock()
	code, n := dss.FormatSQL(body.Code, words)
	writeJSON(w, http.StatusOK, &FormatResponse{Code: code, Changes: n, Lint: dss.LintSQL(code)})
}
