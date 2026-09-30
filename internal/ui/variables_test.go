package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"dku/internal/config"
)

// variablesDSS holds one project's variables object, with a field beside the
// two scopes that a write built from a struct would drop.
func variablesDSS(t *testing.T, puts *[]map[string]any) (*httptest.Server, *map[string]any) {
	t.Helper()
	var mu sync.Mutex
	state := map[string]any{
		"standard":    map[string]any{"date_arrete": "2026-06-30"},
		"local":       map[string]any{"date_arrete": "2026-09-30"},
		"futureField": "kept",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/public/api/admin/variables/":
			http.Error(w, `{"message":"admin only"}`, http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/variables/") && r.Method == http.MethodPut:
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			*puts = append(*puts, in)
			state = in
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/variables/"):
			json.NewEncoder(w).Encode(state)
		case strings.Contains(r.URL.Path, "/recipes/"):
			w.Write([]byte(`{"recipe":{"name":"r","type":"sql_query"},"payload":"SELECT * FROM t WHERE d = '${date_arrete}' AND x = ${inconnue}"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &state
}

func putJSON(t *testing.T, s *Server, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(string(b)))
	req.Header.Set("X-DKU-Token", s.Token())
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestVariablesSayWhatWinsAndWhyTheInstanceIsMissing(t *testing.T) {
	var puts []map[string]any
	srv, _ := variablesDSS(t, &puts)
	s := newTestServer(t, srv.URL)
	rec := request(t, s, "/api/variables?project=P")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp VariablesResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Rows) != 1 || resp.Rows[0].Scope != "local" || len(resp.Rows[0].Shadows) != 1 {
		t.Fatalf("rows = %+v", resp.Rows)
	}
	if resp.InstanceUnread == "" {
		t.Fatal("a 403 on the instance's variables must be said, not read as none")
	}
	if !resp.StandardEditable || !resp.LocalEditable {
		t.Fatal("a design node edits both scopes")
	}
}

func TestAVariablesSaveReplacesOnlyTheEditedScope(t *testing.T) {
	var puts []map[string]any
	srv, _ := variablesDSS(t, &puts)
	s := newTestServer(t, srv.URL)
	var read VariablesResponse
	json.Unmarshal(request(t, s, "/api/variables?project=P").Body.Bytes(), &read)

	local := `{"date_arrete": "2026-10-31"}`
	rec := putJSON(t, s, "/api/variables", map[string]any{
		"project": "P", "local": local, "base": map[string]string{"local": read.Local},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(puts) != 1 {
		t.Fatalf("%d writes, want 1", len(puts))
	}
	got := puts[0]
	if got["futureField"] != "kept" {
		t.Fatal("a field beside the scopes was dropped by the write")
	}
	if got["standard"].(map[string]any)["date_arrete"] != "2026-06-30" {
		t.Fatal("the standard scope was touched")
	}
	if got["local"].(map[string]any)["date_arrete"] != "2026-10-31" {
		t.Fatal("the local scope was not written")
	}
}

func TestAVariablesSaveOnAScopeChangedSinceIsRefused(t *testing.T) {
	var puts []map[string]any
	srv, state := variablesDSS(t, &puts)
	s := newTestServer(t, srv.URL)
	var read VariablesResponse
	json.Unmarshal(request(t, s, "/api/variables?project=P").Body.Bytes(), &read)

	(*state)["local"] = map[string]any{"date_arrete": "changée ailleurs"}
	rec := putJSON(t, s, "/api/variables", map[string]any{
		"project": "P", "local": `{"date_arrete": "x"}`, "base": map[string]string{"local": read.Local},
	})
	if rec.Code != http.StatusConflict || len(puts) != 0 {
		t.Fatalf("status %d with %d writes, want a refusal and nothing written", rec.Code, len(puts))
	}
}

func TestAVariablesSaveWithBrokenJSONNamesTheLine(t *testing.T) {
	var puts []map[string]any
	srv, _ := variablesDSS(t, &puts)
	s := newTestServer(t, srv.URL)
	rec := putJSON(t, s, "/api/variables", map[string]any{
		"project": "P", "local": "{\n \"a\": ,\n}", "base": map[string]string{"local": "{}"},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "ligne 2") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}

func TestAnAutomationNodeEditsItsLocalsOnly(t *testing.T) {
	std, local, reason := variablesEditability(config.Instance{Name: "prod", Role: config.RoleAutomation})
	if std || !local || reason == "" {
		t.Fatalf("std=%v local=%v reason=%q", std, local, reason)
	}
}

func TestARecipeSaysWhatItsVariablesResolveTo(t *testing.T) {
	var puts []map[string]any
	srv, _ := variablesDSS(t, &puts)
	s := newTestServer(t, srv.URL)
	rec := request(t, s, "/api/recipe?project=P&name=r")
	var resp RecipeResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Variables) != 2 {
		t.Fatalf("variables = %+v", resp.Variables)
	}
	if resp.Variables[0].Value != "2026-09-30" || !resp.Variables[1].Unknown {
		t.Fatalf("variables = %+v", resp.Variables)
	}
}
