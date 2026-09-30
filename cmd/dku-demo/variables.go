package main

// Project variables, demo side.
//
// Two scopes per project, the way DSS keeps them, plus a field beside them that
// a client writing from a struct of two scopes would drop — the demo keeps
// whatever it is sent, so that loss would show. The automation node holds
// locals of its own: a date that lags the design node's, which is exactly the
// case the variables panel is there to make visible.

import (
	"encoding/json"
	"net/http"
)

func defaultVariables() map[string]any {
	return map[string]any{
		"standard": map[string]any{
			"date_arrete":   "2026-06-30",
			"schema_cible":  "DKU_DEV",
			"seuil_montant": 1500,
		},
		"local": map[string]any{
			"date_arrete": "2026-09-30",
		},
		// Not a scope: a field of the object that a round trip must carry back.
		"versionTag": map[string]any{"versionNumber": 3},
	}
}

// serveVariables answers GET and PUT on a project's variables. A PUT that does
// not carry both scopes back is refused, the way a write built from part of a
// read should be.
func (p *project) serveVariables(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var in map[string]any
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, `{"message":"variables illisibles"}`, http.StatusBadRequest)
			return
		}
		if _, ok := in["standard"].(map[string]any); !ok {
			http.Error(w, `{"message":"standard manquant"}`, http.StatusBadRequest)
			return
		}
		if _, ok := in["local"].(map[string]any); !ok {
			http.Error(w, `{"message":"local manquant"}`, http.StatusBadRequest)
			return
		}
		p.variables = in
		p.record("PROJECT", "variables", "EDIT")
		w.Write([]byte(`{}`))
		return
	}
	json.NewEncoder(w).Encode(p.variables)
}
