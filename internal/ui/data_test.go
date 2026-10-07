package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// queryDSS serves one SQL recipe reading one table, the project's variables,
// and the three calls of the query API. sent collects what was run.
func queryDSS(t *testing.T, payload, dbType string, sent *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		p := r.URL.Path
		switch {
		case p == "/public/api/admin/variables/":
			http.Error(w, `{"message":"admin only"}`, http.StatusForbidden)
		case strings.HasSuffix(p, "/variables/"):
			fmt.Fprint(w, `{"standard":{"d":"2026-06-30"},"local":{}}`)
		case strings.HasSuffix(p, "/recipes/r"):
			json.NewEncoder(w).Encode(map[string]any{
				"recipe": map[string]any{
					"name": "r", "type": "sql_query",
					"inputs":  map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": "src"}}}},
					"outputs": map[string]any{"main": map[string]any{"items": []any{map[string]any{"ref": "out"}}}},
				},
				"payload": payload,
			})
		case strings.HasSuffix(p, "/datasets/"):
			fmt.Fprintf(w, `[{"name":"src","type":%q,"params":{"connection":"wh","table":"SRC"}},
			                {"name":"out","type":%q,"params":{"connection":"wh","table":"OUT"}}]`, dbType, dbType)
		case p == "/public/api/sql/queries/":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			*sent = append(*sent, in["query"].(string))
			fmt.Fprint(w, `{"queryId":"q","schema":[{"name":"n","type":"bigint"}]}`)
		case strings.HasSuffix(p, "/stream"):
			fmt.Fprint(w, "n\n1\n2\n")
		case strings.HasSuffix(p, "/finish-streaming"):
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestARecipeRunsWithItsVariablesSubstitutedAndBounded(t *testing.T) {
	var sent []string
	srv := queryDSS(t, "SELECT n FROM SRC WHERE d <= '${d}'", "Snowflake", &sent)
	s := newTestServer(t, srv.URL)
	rec := post(t, s, "/api/recipe/run", `{"project":"P","name":"r"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.QueryResult == nil || len(resp.Rows) != 2 || resp.Target.Connection != "wh" {
		t.Fatalf("resp = %s", rec.Body)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "'2026-06-30'") || !strings.Contains(sent[0], "LIMIT") {
		t.Fatalf("sent = %q", sent)
	}
}

func TestARecipeWithAnUnknownVariableIsNotRun(t *testing.T) {
	var sent []string
	srv := queryDSS(t, "SELECT n FROM SRC WHERE d <= '${inconnue}'", "Snowflake", &sent)
	s := newTestServer(t, srv.URL)
	rec := post(t, s, "/api/recipe/run", `{"project":"P","name":"r"}`)
	if rec.Code != http.StatusUnprocessableEntity || len(sent) != 0 || !strings.Contains(rec.Body.String(), "inconnue") {
		t.Fatalf("status %d, sent %v: %s", rec.Code, sent, rec.Body)
	}
}

func TestAQueryThatWouldRunWholeIsAskedAboutFirst(t *testing.T) {
	var sent []string
	srv := queryDSS(t, "SELECT n FROM SRC", "SomeWarehouse", &sent)
	s := newTestServer(t, srv.URL)
	rec := post(t, s, "/api/recipe/run", `{"project":"P","name":"r"}`)
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if !resp.NeedsConfirm || len(sent) != 0 || resp.Why == "" {
		t.Fatalf("first press ran something: %s", rec.Body)
	}
	rec = post(t, s, "/api/recipe/run", `{"project":"P","name":"r","unbounded":true}`)
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(sent) != 1 || resp.Sent.Bounded {
		t.Fatalf("second press: status %d sent %v", rec.Code, sent)
	}
}

func TestSeveralStatementsAreListedAndTheChosenOneRuns(t *testing.T) {
	var sent []string
	srv := queryDSS(t, "SET x = 1;\nSELECT n FROM SRC;\nSELECT m FROM SRC;", "Snowflake", &sent)
	s := newTestServer(t, srv.URL)
	rec := post(t, s, "/api/recipe/run", `{"project":"P","name":"r"}`)
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Statements) != 3 || resp.Statements[0].Read || !resp.Statements[2].Read || len(sent) != 0 {
		t.Fatalf("nothing should run before the choice: %s", rec.Body)
	}
	rec = post(t, s, "/api/recipe/run", `{"project":"P","name":"r","statement":3}`)
	if rec.Code != http.StatusOK || len(sent) != 1 || !strings.Contains(sent[0], "SELECT m FROM SRC") {
		t.Fatalf("status %d sent %q", rec.Code, sent)
	}
	rec = post(t, s, "/api/recipe/run", `{"project":"P","name":"r","statement":1}`)
	if rec.Code != http.StatusUnprocessableEntity || len(sent) != 1 {
		t.Fatalf("a SET must not run: %d %s", rec.Code, rec.Body)
	}
}
