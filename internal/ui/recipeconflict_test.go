package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A colleague saved the recipe after the editor read it. The editor's save says
// what it read; DSS holds something else, so nothing is written until the save
// is asked again on the code it found.
func TestASaveOverAColleaguesCodeIsRefusedUntilForced(t *testing.T) {
	var writes int32
	code := "select 1\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/timeline"):
			fmt.Fprint(w, `{"items":[{"time":3000,"user":"bob","action":"EDIT","objectType":"RECIPE","objectId":"clean"}]}`)
		case r.Method == http.MethodPut:
			var in struct {
				Payload string `json:"payload"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			atomic.AddInt32(&writes, 1)
			code = in.Payload
			fmt.Fprint(w, `{}`)
		default:
			json.NewEncoder(w).Encode(map[string]any{
				"recipe":  map[string]any{"name": "clean", "type": "python"},
				"payload": code,
			})
		}
	}))
	defer srv.Close()
	s := newTestServer(t, srv.URL)

	// What the editor read, before the colleague saved.
	code = "select 2 -- bob\n"
	save := func(base string) *httptest.ResponseRecorder {
		return put(t, s, "/api/recipe", map[string]any{
			"project": "P", "name": "clean", "payload": "select 3\n", "base": base,
		})
	}

	rec := save("select 1\n")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var c RecipeConflict
	json.Unmarshal(rec.Body.Bytes(), &c)
	if !c.Conflict || c.By != "bob" || !strings.Contains(c.Error, "bob") || c.Payload != "select 2 -- bob\n" {
		t.Fatalf("conflict = %+v", c)
	}
	if writes != 0 {
		t.Fatalf("a refused save wrote %d times", writes)
	}

	// Nothing was read as the editor's base: the old behaviour, no check.
	rec = put(t, s, "/api/recipe", map[string]any{"project": "P", "name": "clean", "payload": "select 4\n"})
	if rec.Code != http.StatusOK || writes != 1 {
		t.Fatalf("without a base: status %d, writes %d", rec.Code, writes)
	}

	// Asked again on the code the refusal carried: that is the overwrite. A
	// third save that landed since is not covered by it.
	code = "select 5\n"
	if rec = save("select 4\n"); rec.Code != http.StatusConflict || writes != 1 {
		t.Fatalf("a newer change than the one seen: status %d, writes %d", rec.Code, writes)
	}
	if rec = save("select 5\n"); rec.Code != http.StatusOK || writes != 2 || code != "select 3\n" {
		t.Fatalf("on the code seen: status %d, writes %d, code %q", rec.Code, writes, code)
	}

	// The editor's base is what DSS holds: no conflict.
	if rec = save("select 3\n"); rec.Code != http.StatusOK || writes != 2 {
		t.Fatalf("same text as DSS holds is nothing to write: status %d, writes %d", rec.Code, writes)
	}
	code = "select 9\n"
	if rec = save("select 9\n"); rec.Code != http.StatusOK || writes != 3 {
		t.Fatalf("base equal to DSS: status %d, writes %d", rec.Code, writes)
	}
}
