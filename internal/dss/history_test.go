package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

// An old version is the current file with the patch undone, to the byte: the
// lines nobody touched, the ones a patch folds away, and the end of the file
// with or without its newline.
func TestAnOldVersionIsTheCurrentFileWithThePatchUndone(t *testing.T) {
	cases := []struct {
		name, before, after string
	}{
		{"middle", "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n", "a\nb\nC\nd\ne\nf\ng\nh\ni\nj\n"},
		{"two hunks", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n", "1\n2\nx\n4\n5\n6\n7\n8\n9\n10\n11\n12\ny\n14\n"},
		{"added at the end", "a\nb\n", "a\nb\nc\n"},
		{"removed at the end", "a\nb\nc\n", "a\nb\n"},
		{"newline lost", "a\nb\n", "a\nb"},
		{"newline gained", "a\nb", "a\nb\n"},
		{"last line changed, no newline", "a\nb", "a\nB"},
		{"from nothing", "", "a\nb\n"},
		{"to nothing", "a\nb\n", ""},
		{"everything", "a\nb\n", "x\ny\nz\n"},
	}
	for _, c := range cases {
		patch := goldenPatch(c.before, c.after)
		var raw []string
		for _, l := range patch {
			raw = append(raw, l)
		}
		f := FilePatch{ChangeType: "MODIFY", Lines: readPatch(raw)}
		got, err := ReverseFile(c.after, f)
		if err != nil {
			t.Errorf("%s : %v", c.name, err)
			continue
		}
		if got != c.before {
			t.Errorf("%s : %q, attendu %q", c.name, got, c.before)
		}
	}
}

// goldenPatch is git's unified diff, with one line of context so that the
// folded runs are exercised, from a plain longest common subsequence.
func goldenPatch(before, after string) []string {
	split := func(s string) ([]string, bool) {
		if s == "" {
			return nil, true
		}
		eol := s[len(s)-1] == '\n'
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n"), eol
	}
	a, aEOL := split(before)
	b, bEOL := split(after)
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	type op struct {
		kind byte
		text string
		a, b int // zero-based position in each file
	}
	var ops []op
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], i, j})
			i, j = i+1, j+1
		case j < len(b) && (i == len(a) || lcs[i][j+1] >= lcs[i+1][j]):
			ops = append(ops, op{'+', b[j], i, j})
			j++
		default:
			ops = append(ops, op{'-', a[i], i, j})
			i++
		}
	}
	// A line the two files share but one ends without a newline is a change.
	if len(a) > 0 && len(b) > 0 && aEOL != bEOL && ops[len(ops)-1].kind == ' ' {
		last := ops[len(ops)-1]
		ops = append(ops[:len(ops)-1], op{'-', last.text, last.a, last.b}, op{'+', last.text, last.a, last.b})
	}
	lastOld, lastNew := -1, -1
	for k, o := range ops {
		if o.kind != '+' {
			lastOld = k
		}
		if o.kind != '-' {
			lastNew = k
		}
	}
	const context = 1
	keep := make([]bool, len(ops))
	for k, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for d := -context; d <= context; d++ {
			if k+d >= 0 && k+d < len(ops) {
				keep[k+d] = true
			}
		}
	}
	var out []string
	for k := 0; k < len(ops); k++ {
		if !keep[k] {
			continue
		}
		end := k
		for end < len(ops) && keep[end] {
			end++
		}
		oldStart, newStart, oldN, newN := -1, -1, 0, 0
		for _, o := range ops[k:end] {
			if o.kind != '+' {
				if oldStart < 0 {
					oldStart = o.a
				}
				oldN++
			}
			if o.kind != '-' {
				if newStart < 0 {
					newStart = o.b
				}
				newN++
			}
		}
		if oldStart < 0 {
			oldStart = ops[k].a - 1
		}
		if newStart < 0 {
			newStart = ops[k].b - 1
		}
		out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", oldStart+1, oldN, newStart+1, newN))
		for n, o := range ops[k:end] {
			out = append(out, string(o.kind)+o.text)
			at := k + n
			endsOld := o.kind != '+' && at == lastOld && !aEOL
			endsNew := o.kind != '-' && at == lastNew && !bEOL
			if endsOld || endsNew {
				out = append(out, `\ No newline at end of file`)
			}
		}
		k = end - 1
	}
	return out
}

// A file that is not the one the patch was made on is refused, not read off at
// the wrong place.
func TestAnOldVersionIsNotReadOffAFileThatHasDrifted(t *testing.T) {
	patch := readPatch([]string{"@@ -1,3 +1,3 @@", " a", "-b", "+B", " c"})
	f := FilePatch{ChangeType: "MODIFY", Lines: patch}
	if _, err := ReverseFile("a\nB\nc\n", f); err != nil {
		t.Fatalf("le fichier du patch est refusé : %v", err)
	}
	for name, drifted := range map[string]string{
		"line changed": "a\nZ\nc\n", "line shifted": "x\na\nB\nc\n", "too short": "a\n",
	} {
		if got, err := ReverseFile(drifted, f); err == nil {
			t.Errorf("%s : accepté, donne %q", name, got)
		}
	}
	if _, err := ReverseFile("a\n", FilePatch{ChangeType: "ADD"}); err == nil {
		t.Error("un fichier ajouté depuis n'a pas de version antérieure")
	}
}
