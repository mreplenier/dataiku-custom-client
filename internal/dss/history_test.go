package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"dku/internal/config"
)

// What a DSS 12.6.6 design node answers for the patch of one commit, trimmed.
const realPatch = `{
  "addedLines": 1, "changedFiles": 2, "removedLines": 1,
  "commitFrom": {"author": "u04217", "commit": "e2c7522e", "message": "Saved recipe: P.compute_x",
                 "timestamp": "2026-10-01T07:30:06.000Z",
                 "tags": [{"name": "dss-bundle-P-gds_20261001_01", "timestamp": "2026-10-01T07:32:23.000Z"}]},
  "entries": [
    {"changeType": "MODIFY", "newPath": "recipes/compute_x.json", "oldPath": "recipes/compute_x.json",
     "fileChange": {"addedLines": 1, "removedLines": 1, "patch": [
       "@@ -4,7 +4,7 @@",
       "   \"optionalDependencies\": false,",
       "   \"params\": {",
       "     \"envSelection\": {",
       "-      \"envMode\": \"EXPLICIT_ENV\",",
       "+      \"envMode\": \"INHERIT\",",
       "       \"envName\": \"Python-3_7-pd135\"",
       "     },",
       "     \"containerSelection\": {"]}},
    {"changeType": "MODIFY", "newPath": "datasets/other.json", "oldPath": "datasets/other.json",
     "fileChange": {"addedLines": 0, "removedLines": 0, "patch": []}}
  ]
}`

func TestARealPatchIsReadIntoNumberedLines(t *testing.T) {
	p, err := ReadGitPatch("P", json.RawMessage(realPatch))
	if err != nil {
		t.Fatal(err)
	}
	if p.From == nil || len(p.From.Bundles) != 1 || p.From.Bundles[0].ID != "gds_20261001_01" {
		t.Fatalf("from = %+v", p.From)
	}
	kept, others := p.OnlyFiles([]string{"recipes/compute_x.json", "recipes/compute_x.py"})
	if len(kept) != 1 || others != 1 {
		t.Fatalf("kept=%d others=%d", len(kept), others)
	}
	lines := kept[0].Lines
	if lines[0].Kind != "@" || lines[0].Text != "… 3 lignes identiques" {
		t.Fatalf("first = %+v", lines[0])
	}
	var minus, plus DiffLine
	for _, l := range lines {
		switch l.Kind {
		case "-":
			minus = l
		case "+":
			plus = l
		}
	}
	if minus.There != 7 || minus.Here != 0 || plus.Here != 7 || plus.There != 0 {
		t.Fatalf("minus=%+v plus=%+v", minus, plus)
	}
}

func TestARecipeIsFollowedThroughItsSettingsAndItsCode(t *testing.T) {
	files, note := ObjectFiles("recipe", "compute_x", "python")
	if len(files) != 2 || files[1] != "recipes/compute_x.py" || note != "" {
		t.Fatalf("files=%v note=%q", files, note)
	}
	files, note = ObjectFiles("recipe", "compute_x", "some_plugin_sql")
	if len(files) != 1 || note == "" {
		t.Fatalf("an unknown code type is said, not guessed: files=%v note=%q", files, note)
	}
	if files, _ := ObjectFiles("dataset", "d", ""); files[0] != "datasets/d.json" {
		t.Fatalf("dataset files = %v", files)
	}
}

func TestTheMessagesDSSWritesAreSaidInWords(t *testing.T) {
	for msg, want := range map[string]string{
		"Saved recipe: P.compute_x":                       "enregistrement",
		"Created dataset P.t":                             "création",
		`Updated dataset "P.t" schema`:                    "schéma mis à jour",
		"Renamed dataset P.sf_t to P.t":                   "dataset renommé : sf_t → t",
		"Renamed recipe compute_sf_t to compute_t":        "recipe renommée : compute_sf_t → compute_t",
		"Updated recipe P.compute_t":                      "mise à jour par DSS",
		"Reverted project P to 807b7cedbda777882e8965cff": "projet restauré à 807b7ced",
		"Merge de la branche release/v1.1.1 (à la main)":  "Merge de la branche release/v1.1.1 (à la main)",
	} {
		if got := summary(msg); got != want {
			t.Errorf("summary(%q) = %q, want %q", msg, got, want)
		}
	}
}

func TestTheHistoryFollowsARename(t *testing.T) {
	logs := map[string]string{
		"datasets/t.json": `{"entries":[{"commit":"c3","author":"a","message":"Renamed dataset P.old_t to P.t","timestamp":"2026-03-01T10:00:00.000Z"}]}`,
		"datasets/old_t.json": `{"entries":[{"commit":"c3","author":"a","message":"Renamed dataset P.old_t to P.t","timestamp":"2026-03-01T10:00:00.000Z"},
		                                    {"commit":"c1","author":"a","message":"Created dataset P.old_t","timestamp":"2026-01-01T10:00:00.000Z"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, nonEmpty(logs[r.URL.Query().Get("path")], `{"entries":[]}`))
	}))
	defer srv.Close()
	c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
	commits, files, _, err := c.FollowRenames(context.Background(), "P", "dataset", "t", "", []string{"datasets/t.json"}, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[1].Summary != "création" || len(files) != 2 {
		t.Fatalf("commits=%+v files=%v", commits, files)
	}
}
