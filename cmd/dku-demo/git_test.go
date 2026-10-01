package main

import (
	"context"
	"strings"
	"testing"

	"dku/internal/dss"
)

// The demo's patch has to read back, through the client's own reader, into
// the version it was made from.
func TestTheDemoPatchReadsBackThroughTheClient(t *testing.T) {
	before := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk"
	after := "a\nb\nC\nd\ne\nf\ng\nh\ni\nj\nk\nl"
	patch, added, removed := unifiedPatch(before, after)
	if added != 2 || removed != 1 {
		t.Fatalf("added=%d removed=%d patch=%q", added, removed, patch)
	}
	raw := `{"entries":[{"changeType":"MODIFY","newPath":"recipes/x.sql","fileChange":{"patch":` +
		jsonList(patch) + `}}]}`
	p, err := dss.ReadGitPatch("P", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var newer []string
	for _, l := range p.Files[0].Lines {
		if l.Kind == "+" && l.Here == 3 {
			newer = append(newer, l.Text)
		}
		if l.Kind == "-" && l.There != 3 {
			t.Fatalf("removed line numbered %d, want 3", l.There)
		}
	}
	if strings.Join(newer, "") != "C" {
		t.Fatalf("lines = %+v", p.Files[0].Lines)
	}
}

func jsonList(lines []string) string {
	q := make([]string, len(lines))
	for i, l := range lines {
		q[i] = `"` + strings.ReplaceAll(l, `"`, `\"`) + `"`
	}
	return "[" + strings.Join(q, ",") + "]"
}

// A scenario's history reads like a recipe's: its creation and the
// colleague's edit seeded, and a save made through the client one commit more,
// whose patch is the field that changed.
func TestAScenarioHasAHistoryAndASaveAddsToIt(t *testing.T) {
	projects := designProjects()
	for key, p := range projects {
		p.seedTimeline(key)
		p.seedGit(key)
	}
	c := demoClient(t, projects)
	ctx := context.Background()
	id := projects["SINISTRES"].scenarioOrder[0]
	files, _ := dss.ObjectFiles("scenario", id, "")
	before, _, err := c.ObjectHistory(ctx, "SINISTRES", files, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) < 2 {
		t.Fatalf("seeded history = %+v, want a creation and an edit", before)
	}
	if before[len(before)-1].Summary != "création" || before[0].Summary != "enregistrement" {
		t.Fatalf("summaries = %q … %q", before[0].Summary, before[len(before)-1].Summary)
	}

	def, err := c.ScenarioDef(ctx, "SINISTRES", id)
	if err != nil {
		t.Fatal(err)
	}
	settings := def.Settings
	settings["active"] = settings["active"] != true
	if err := c.SaveScenario(ctx, "SINISTRES", id, settings); err != nil {
		t.Fatal(err)
	}
	after, _, err := c.ObjectHistory(ctx, "SINISTRES", files, 30)
	if err != nil || len(after) != len(before)+1 {
		t.Fatalf("after a save: %d commits (%v), want %d", len(after), err, len(before)+1)
	}
	patch, err := c.GitDiff(ctx, "SINISTRES", after[0].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := patch.OnlyFiles(files)
	if len(kept) != 1 || kept[0].Added != 1 || kept[0].Removed != 1 {
		t.Fatalf("patch of the save = %+v", kept)
	}
}
