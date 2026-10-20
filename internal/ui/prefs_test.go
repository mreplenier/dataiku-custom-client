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

// The layout is given the names a project's lanes were renamed to, under the
// keys flow.js writes them with, and no other project's.
func TestLaneNamesComeFromThePrefsOfTheProject(t *testing.T) {
	s := &Server{}
	s.KeepPrefsIn(filepath.Join(t.TempDir(), "prefs.json"))
	for k, v := range map[string]string{
		"lane:dev/RISQUE/#EECC00": "Rolling history",
		"lane:dev/OTHER/#eecc00":  "Not this one",
		"lane:dev/RISQUE/#00aa00": "",
	} {
		if err := s.prefs.set(k, &v); err != nil {
			t.Fatal(err)
		}
	}
	got := s.laneNames("dev", "RISQUE")
	if len(got) != 1 || got["#eecc00"] != "Rolling history" {
		t.Errorf("got %v, want the one name of RISQUE under its lower-cased colour", got)
	}
}
