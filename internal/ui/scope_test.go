package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/dss"
)

func TestScopeFollowsTheTextAsTyped(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	rec := postJSON(t, s, "/api/recipe/scope", map[string]any{
		"type":   "sql_query",
		"text":   "WITH base AS (SELECT client_id AS id FROM clients)\nSELECT  FROM base",
		"caret":  len("WITH base AS (SELECT client_id AS id FROM clients)\nSELECT "),
		"ask":    "columns",
		"inputs": []dss.InputSchema{{Dataset: "clients", Columns: []dss.Column{{Name: "client_id", Type: "bigint"}}}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body)
	}
	var got dss.Scope
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Relations) != 1 || got.Relations[0].Label != "CTE base" || got.Relations[0].Columns[0].Name != "id" {
		t.Errorf("got %+v", got)
	}
}

func TestScopeIsRefusedWithoutTheSessionToken(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	req := httptest.NewRequest(http.MethodPost, "/api/recipe/scope", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("answered without the session token")
	}
}

func TestColumnAtNamesTheOutputColumnUnderTheCaret(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	code := "SELECT a, SUM(b) AS total FROM t"
	rec := postJSON(t, s, "/api/recipe/column-at", map[string]any{
		"type": "sql_query", "code": code, "caret": strings.Index(code, "SUM") + 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body)
	}
	var got ColumnAtResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "total" || got.Site == nil || code[got.Site.From:got.Site.To] != "SUM(b) AS total" {
		t.Errorf("got %+v", got)
	}
}

func TestColumnAtSaysNothingOfCodeThatIsNotSQL(t *testing.T) {
	s := newTestServer(t, fakeDSS(t, 4, nil).URL)
	rec := postJSON(t, s, "/api/recipe/column-at", map[string]any{"type": "python", "code": "x = 1", "caret": 1})
	var got ColumnAtResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Name != "" {
		t.Errorf("got %+v (%v)", got, err)
	}
}
