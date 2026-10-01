package main

import (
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
