package dss

// An object's history, from the project's own Git repository.
//
// DSS commits every save of a project into a repository of its own — one file
// per object, `recipes/compute_x.json` for the settings and
// `recipes/compute_x.py` for the code — and exposes it under /git/actions/: a
// log that can be filtered by path, and the patch of any commit. A bundle is a
// tag on the commit it was built from, so the deployments are in the same
// history as the saves.
//
// There is no "file at revision" call, so a version is never shown whole: what
// is shown is a patch — what one save changed, or everything that changed
// between two commits — read back into the same lines the instance comparison
// draws, with a line number on each side.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Commit is one entry of the log.
type Commit struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Message string `json:"message"`
	Time    int64  `json:"time"` // ms since the epoch

	// Summary is the message as a line of a list says it. DSS writes
	// "Saved recipe: PROJECT.name" on every save of the object the list is
	// already about, and the name said again is noise; anything else — a
	// commit message someone typed, a revert — is kept as written.
	Summary string `json:"summary"`

	// Bundles are the bundles built from this commit: the deployments.
	Bundles []BundleTag `json:"bundles,omitempty"`
}

// BundleTag is a bundle as the log tags it.
type BundleTag struct {
	ID   string `json:"id"`
	Time int64  `json:"time,omitempty"`
}

type rawCommit struct {
	Commit    string `json:"commit"`
	Author    string `json:"author"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
	Tags      []struct {
		Name      string `json:"name"`
		Message   string `json:"message"`
		Timestamp string `json:"timestamp"`
	} `json:"tags"`
}

// bundleTag is how DSS names the tag of a bundle: dss-bundle-PROJECT-id.
func bundleID(project, tag string) (string, bool) {
	prefix := "dss-bundle-" + project + "-"
	if !strings.HasPrefix(tag, prefix) {
		return "", false
	}
	return strings.TrimPrefix(tag, prefix), true
}

func (r rawCommit) commit(project string) Commit {
	c := Commit{ID: r.Commit, Author: r.Author, Message: r.Message, Time: parseTime(r.Timestamp), Summary: summary(r.Message)}
	for _, t := range r.Tags {
		if id, ok := bundleID(project, t.Name); ok {
			c.Bundles = append(c.Bundles, BundleTag{ID: id, Time: parseTime(t.Timestamp)})
		}
	}
	return c
}

// summary words the messages DSS writes itself, as seen on a 12.6 design
// node; one it does not recognise is kept as written.
func summary(message string) string {
	switch {
	case strings.HasPrefix(message, "Saved "):
		return "enregistrement"
	case strings.HasPrefix(message, "Created "):
		return "création"
	case strings.HasPrefix(message, "Deleted "):
		return "suppression"
	case strings.HasPrefix(message, "Updated dataset ") && strings.HasSuffix(message, " schema"):
		return "schéma mis à jour"
	// Written by DSS when the recipe is changed for it rather than saved by
	// someone — an output's schema propagated, a reference renamed.
	case strings.HasPrefix(message, "Updated recipe "):
		return "mise à jour par DSS"
	}
	if m := reverted.FindStringSubmatch(message); m != nil {
		return "projet restauré à " + m[1][:min(8, len(m[1]))]
	}
	// Which object was renamed is said: a recipe's file changes when the
	// dataset it writes is renamed, and its list shows that commit too.
	if m := renamed.FindStringSubmatch(message); m != nil {
		word := "dataset renommé"
		if m[1] == "recipe" {
			word = "recipe renommée"
		}
		return word + " : " + m[2] + " → " + m[3]
	}
	return strings.TrimSpace(message)
}

func parseTime(s string) int64 {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// GitLog reads the project's history, newest first, filtered to one path when
// one is given. next is where the following page starts; empty at the end.
func (c *Client) GitLog(ctx context.Context, projectKey, path, start string, count int) ([]Commit, string, error) {
	q := url.Values{"count": {strconv.Itoa(count)}}
	if path != "" {
		q.Set("path", path)
	}
	if start != "" {
		q.Set("startCommit", start)
	}
	var out struct {
		Entries    []rawCommit `json:"entries"`
		NextCommit string      `json:"nextCommit"`
	}
	if err := c.get(ctx, "/projects/"+escape(projectKey)+"/git/actions/log", q, &out); err != nil {
		return nil, "", err
	}
	commits := make([]Commit, 0, len(out.Entries))
	for _, e := range out.Entries {
		commits = append(commits, e.commit(projectKey))
	}
	return commits, out.NextCommit, nil
}

// FilePatch is one file of a commit's patch.
type FilePatch struct {
	Path string `json:"path"`
	// OldPath is where a renamed file was before; empty otherwise.
	OldPath    string `json:"oldPath,omitempty"`
	ChangeType string `json:"changeType"` // ADD, MODIFY, DELETE, RENAME…
	Added      int    `json:"added"`
	Removed    int    `json:"removed"`

	// Lines are the patch, in the instance comparison's own shape: Here is the
	// line in the newer version, There in the older, and a hunk header becomes
	// a folded run.
	Lines []DiffLine `json:"lines"`
}

// GitPatch is what changed between two commits, or in one.
type GitPatch struct {
	From  *Commit     `json:"from,omitempty"`
	To    *Commit     `json:"to,omitempty"`
	Files []FilePatch `json:"files"`
}

// GitDiff reads the patch of one commit (to empty), or between two.
func (c *Client) GitDiff(ctx context.Context, projectKey, from, to string) (*GitPatch, error) {
	q := url.Values{"commitFrom": {from}}
	if to != "" {
		q.Set("commitTo", to)
	}
	var raw json.RawMessage
	if err := c.get(ctx, "/projects/"+escape(projectKey)+"/git/actions/diff", q, &raw); err != nil {
		return nil, err
	}
	return ReadGitPatch(projectKey, raw)
}

// ReadGitPatch reads a diff answer. Separate from the request so the shape a
// real instance sends can be fed to it directly.
func ReadGitPatch(projectKey string, raw json.RawMessage) (*GitPatch, error) {
	var in struct {
		CommitFrom *rawCommit `json:"commitFrom"`
		CommitTo   *rawCommit `json:"commitTo"`
		Entries    []struct {
			ChangeType string `json:"changeType"`
			OldPath    string `json:"oldPath"`
			NewPath    string `json:"newPath"`
			FileChange struct {
				Added   int      `json:"addedLines"`
				Removed int      `json:"removedLines"`
				Patch   []string `json:"patch"`
			} `json:"fileChange"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("diff illisible : %w", err)
	}
	out := &GitPatch{Files: []FilePatch{}}
	if in.CommitFrom != nil {
		c := in.CommitFrom.commit(projectKey)
		out.From = &c
	}
	if in.CommitTo != nil {
		c := in.CommitTo.commit(projectKey)
		out.To = &c
	}
	for _, e := range in.Entries {
		path := e.NewPath
		// A deleted file's new path is /dev/null in git's own spelling.
		if path == "" || path == "/dev/null" {
			path = e.OldPath
		}
		old := ""
		if e.OldPath != "" && e.OldPath != path && e.OldPath != "/dev/null" {
			old = e.OldPath
		}
		out.Files = append(out.Files, FilePatch{
			Path: path, OldPath: old, ChangeType: e.ChangeType,
			Added: e.FileChange.Added, Removed: e.FileChange.Removed,
			Lines: readPatch(e.FileChange.Patch),
		})
	}
	return out, nil
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// readPatch turns a unified patch into numbered lines. Between two hunks, and
// before the first, the lines nobody touched are a folded run, as in the
// instance comparison: it says how many when the numbers allow it.
func readPatch(patch []string) []DiffLine {
	var out []DiffLine
	oldNo, newNo := 0, 0
	for _, line := range patch {
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			oldStart, _ := strconv.Atoi(m[1])
			newStart, _ := strconv.Atoi(m[3])
			if skipped := newStart - 1 - newNo; skipped > 0 {
				out = append(out, DiffLine{Kind: "@", Text: foldText(skipped)})
			} else if len(out) > 0 {
				out = append(out, DiffLine{Kind: "@", Text: "…"})
			}
			oldNo, newNo = oldStart-1, newStart-1
			continue
		}
		if line == "" {
			continue
		}
		switch line[0] {
		case '+':
			newNo++
			out = append(out, DiffLine{Kind: "+", Text: line[1:], Here: newNo})
		case '-':
			oldNo++
			out = append(out, DiffLine{Kind: "-", Text: line[1:], There: oldNo})
		case ' ':
			oldNo++
			newNo++
			out = append(out, DiffLine{Kind: " ", Text: line[1:], Here: newNo, There: oldNo})
		case '\\':
			// "\ No newline at end of file": about the file, not a line of it —
			// but ReverseFile has to know it.
			if n := len(out); n > 0 && out[n-1].Kind != "@" {
				out[n-1].NoEOL = true
			}
		}
	}
	return out
}

// ReverseFile is a file as it was before a patch, from the file as it is after
// it: the patch undone. Every line the patch names is checked against the file
// first, and a file that is not the one the patch was made on is refused —
// reading an old version off a file that has drifted would give a text nobody
// ever saved.
func ReverseFile(current string, f FilePatch) (string, error) {
	if f.ChangeType == "ADD" {
		return "", fmt.Errorf("ce fichier n'existait pas encore dans cette version")
	}
	endsWithEOL := strings.HasSuffix(current, "\n")
	cur := strings.Split(strings.TrimSuffix(current, "\n"), "\n")
	if current == "" {
		cur = nil
	}
	var old []string
	at := 0 // the next line of cur not copied yet, from zero
	oldNoEOL, sawOld := false, false
	for _, l := range f.Lines {
		switch l.Kind {
		case "@":
			continue
		case "-":
			old = append(old, l.Text)
			oldNoEOL, sawOld = l.NoEOL, true
			continue
		}
		if l.Here < 1 || l.Here-1 < at || l.Here > len(cur) {
			return "", fmt.Errorf("la ligne %d du patch n'existe pas dans le fichier lu", l.Here)
		}
		old = append(old, cur[at:l.Here-1]...)
		at = l.Here - 1
		if cur[at] != l.Text {
			return "", fmt.Errorf("la ligne %d n'est pas celle que le dépôt Git a gardée", l.Here)
		}
		at++
		if l.Kind == " " {
			old = append(old, l.Text)
			oldNoEOL, sawOld = l.NoEOL, true
		}
	}
	reachedEnd := at == len(cur)
	old = append(old, cur[at:]...)
	eol := endsWithEOL
	if reachedEnd && sawOld {
		eol = !oldNoEOL
	}
	out := strings.Join(old, "\n")
	if eol && len(old) > 0 {
		out += "\n"
	}
	return out, nil
}

func foldText(n int) string {
	if n == 1 {
		return "… 1 ligne identique"
	}
	return fmt.Sprintf("… %d lignes identiques", n)
}

// ObjectFiles are the files of the project's repository an object lives in.
// A recipe is two: its settings, and its code under an extension that follows
// its language. A type whose extension is not known here is followed through
// its settings alone, and HistoryNote says so.
func ObjectFiles(kind, name, recipeType string) ([]string, string) {
	switch kind {
	case "dataset":
		return []string{"datasets/" + name + ".json"}, ""
	case "scenario":
		return []string{"scenarios/" + name + ".json", "scenarios/" + name + ".py"}, ""
	case "recipe":
		files := []string{"recipes/" + name + ".json"}
		if ext, ok := codeExtensions[recipeType]; ok {
			return append(files, "recipes/"+name+"."+ext), ""
		}
		if IsCodeRecipe(recipeType) {
			return files, "l'extension du code d'une recipe " + recipeType + " n'est pas connue ici : seuls ses réglages sont suivis"
		}
		return files, ""
	}
	return nil, "cet objet n'a pas de fichier connu dans l'historique du projet"
}

// codeExtensions are the extensions DSS gives a recipe's code in the project's
// repository. Python is seen on a real instance; the others follow the
// language's own.
var codeExtensions = map[string]string{
	"python": "py", "cpython": "py", "pyspark": "py",
	"sql_query": "sql", "sql_script": "sql", "spark_sql_query": "sql", "impala": "sql",
	"hive": "hql", "r": "R", "sparkr": "R", "shell": "sh", "spark_scala": "scala", "julia": "jl",
}

// ObjectHistory is every commit that touched an object's files, newest first.
func (c *Client) ObjectHistory(ctx context.Context, projectKey string, files []string, count int) ([]Commit, bool, error) {
	byID := map[string]Commit{}
	more := false
	for _, f := range files {
		commits, next, err := c.GitLog(ctx, projectKey, f, "", count)
		if err != nil {
			return nil, false, err
		}
		if next != "" {
			more = true
		}
		for _, cm := range commits {
			byID[cm.ID] = cm
		}
	}
	out := make([]Commit, 0, len(byID))
	for _, cm := range byID {
		out = append(out, cm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	if len(out) > count {
		out, more = out[:count], true
	}
	return out, more, nil
}

// OnlyFiles keeps the patches of the given files, and counts the others: a
// commit that saved a recipe and a dataset together changed both, and the
// panel about the recipe should say there was more to it.
func (p *GitPatch) OnlyFiles(files []string) (kept []FilePatch, others int) {
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	kept = []FilePatch{}
	for _, f := range p.Files {
		if want[f.Path] {
			kept = append(kept, f)
		} else {
			others++
		}
	}
	return kept, others
}

// renamed reads DSS's commit message for a rename. A dataset's names carry
// their project ("Renamed dataset P.old to P.new"), a recipe's do not
// ("Renamed recipe old to new"), both seen on a real instance. The
// path-filtered log stops at it — before it the object's file had another
// name — so the old name is followed too.
var reverted = regexp.MustCompile(`^Reverted project \S+ to ([0-9a-f]+)`)

var renamed = regexp.MustCompile(`^Renamed (dataset|recipe) (?:\S+\.)?(\S+) to (?:\S+\.)?(\S+)`)

// FollowRenames reads an object's history across its renames: each commit
// that renamed it names the file it had before, whose commits are read too.
// files grows with the old paths, which is what a diff of the older commits
// has to be filtered on.
func (c *Client) FollowRenames(ctx context.Context, projectKey, kind, name, recipeType string, files []string, count int) ([]Commit, []string, bool, error) {
	commits, more, err := c.ObjectHistory(ctx, projectKey, files, count)
	if err != nil {
		return nil, files, false, err
	}
	seen := map[string]bool{name: true}
	for hop := 0; hop < 5; hop++ {
		var old string
		for _, cm := range commits {
			m := renamed.FindStringSubmatch(cm.Message)
			if m != nil && m[1] == kind && !seen[m[2]] && seen[m[3]] {
				old = m[2]
				break
			}
		}
		if old == "" {
			break
		}
		seen[old] = true
		// The recipe's type, so that its code under the old name is
		// followed with its settings.
		oldFiles, _ := ObjectFiles(kind, old, recipeType)
		files = append(files, oldFiles...)
		if commits, more, err = c.ObjectHistory(ctx, projectKey, files, count); err != nil {
			return nil, files, false, err
		}
	}
	return commits, files, more, nil
}
