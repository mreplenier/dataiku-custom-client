package ui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The point of keeping preferences on the server: a second launch is a new
// server on a new port, and must still find what the first one was given.
func TestPreferencesSurviveANewServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")

	first := newTestServer(t, "http://unused")
	first.KeepPrefsIn(path)
	ts := httptest.NewServer(first.Handler())
	defer ts.Close()

	put := func(body string) {
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/prefs", strings.NewReader(body))
		req.Header.Set("X-DKU-Token", first.Token())
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: %v %v", body, resp, err)
		}
		resp.Body.Close()
	}
	put(`{"key":"dku.slot","value":"720"}`)
	put(`{"key":"dku.recent.dev","value":"[\"RISQUE\"]"}`)
	put(`{"key":"dku.slot","value":null}`)

	second := newTestServer(t, "http://unused")
	second.KeepPrefsIn(path)
	got := second.prefs.snapshot()
	if _, ok := got["dku.slot"]; ok {
		t.Errorf("a forgotten key came back: %v", got)
	}
	if got["dku.recent.dev"] != `["RISQUE"]` {
		t.Errorf("recents lost across servers: %v", got)
	}
}
