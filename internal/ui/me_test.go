package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The landing page greets the key by the name DSS shows for it as an owner,
// by its login when it owns nothing, and not at all when /auth/info is silent
// — without the listing failing in any of the three.
func TestTheProjectListingSaysWhoTheKeyIs(t *testing.T) {
	authOK := true
	owner := "me"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/info"):
			if !authOK {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `{"authIdentifier":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			fmt.Fprintf(w, `[{"projectKey":"P","name":"P","ownerLogin":%q,"ownerDisplayName":"SILVA Jessica"}]`, owner)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	read := func() (out struct {
		Projects []map[string]any `json:"projects"`
		Me       *Me              `json:"me"`
	}) {
		rec := request(t, newTestServer(t, srv.URL), "/api/projects")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if got := read(); got.Me == nil || got.Me.Name != "SILVA Jessica" || len(got.Projects) != 1 {
		t.Fatalf("got %+v", got)
	}
	owner = "bob"
	if got := read(); got.Me == nil || got.Me.Login != "me" || got.Me.Name != "" {
		t.Fatalf("a name was given to a key that owns nothing: %+v", got.Me)
	}
	authOK = false
	if got := read(); got.Me != nil || len(got.Projects) != 1 {
		t.Fatalf("got %+v", got)
	}
}
