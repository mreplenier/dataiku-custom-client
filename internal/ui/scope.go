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
	writeJSON(w, http.StatusOK, dss.ScopeAt(dss.ScopeAsk{
		Text: body.Text, Caret: body.Caret, Ask: body.Ask,
		SQL: isSQLType(body.Type), Inputs: body.Inputs,
	}))
}

type columnAtRequest struct {
	Type  string `json:"type"`
	Code  string `json:"code"`
	Caret int    `json:"caret"`
}

// ColumnAtResponse says which output column of the query the caret is in, and
// where the code writes it. Name is empty when the caret is not in one.
type ColumnAtResponse struct {
	Name string          `json:"name"`
	Site *dss.ColumnSite `json:"site,omitempty"`
}

// handleColumnAt answers which output column the caret is in. Like the scope it
// reads the text as typed, so the trail can be asked about a column that has not
// been saved yet — the column then has to exist in DSS to be followed, and the
// page says so when it does not.
func (s *Server) handleColumnAt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body columnAtRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	if !isSQLType(body.Type) {
		writeJSON(w, http.StatusOK, &ColumnAtResponse{})
		return
	}
	name, site := dss.ColumnAt(body.Code, body.Caret)
	writeJSON(w, http.StatusOK, &ColumnAtResponse{Name: name, Site: site})
}
