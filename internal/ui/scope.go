package ui

import (
	"encoding/json"
	"net/http"

	"dku/internal/dss"
)

type scopeRequest struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Caret int    `json:"caret"`
	// Ask is "columns" or "tables" when the person said which.
	Ask    string            `json:"ask"`
	Inputs []dss.InputSchema `json:"inputs"`
}

// handleScope answers what the editor's completion can offer at the caret. The
// text is the buffer as typed and the inputs are what the editor was opened
// with, so nothing is read from DSS and the answer follows the keystrokes.
func (s *Server) handleScope(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body scopeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	scope := dss.ScopeAt(dss.ScopeAsk{
		Text: body.Text, Caret: body.Caret, Ask: body.Ask,
		SQL: isSQLType(body.Type), Inputs: body.Inputs,
	})
	// Read at each request, like the formatter's: a save is in force for the next keystroke.
	s.mu.Lock()
	names := dss.KeywordCase(s.cfg.SQLNames)
	s.mu.Unlock()
	scope.Recase(names)
	writeJSON(w, http.StatusOK, scope)
}
