package dss

// Comparing one scenario across two instances.
//
// The flow comparison says *that* a scenario differs, in a line: "étape 4 :
// « Exécute du SQL » ici, « Exécute du SQL » sur prod" is what it could say
// about two purges with different retention periods, because a step reduced to
// words keeps its verb and loses its body. This is the other half, the one the
// recipe editor has for code and the dataset panel for columns: the scenario
// itself, side by side, down to the field that moved.
//
// Two readings are layered on purpose. Steps and triggers are *aligned* — by
// type and name, as ordered lists, so a step inserted third is one step added
// and not every step after it changed — and each pair is then compared field by
// field on the raw settings, not on the view. The view is what makes the
// difference readable; the raw settings are what makes it complete. A field this
// client has never heard of still differs, and says so under its own path.
//
// What is left out is named, never silently dropped: the history each instance
// keeps of its own copy — its version number, its last run — differs between
// two instances by construction and says nothing about what the scenario does.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ScenarioDiff is one scenario, on two instances.
type ScenarioDiff struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	// Identical covers everything compared here. False, and never true, when a
	// script could not be read on one side: "we could not look" is not "it
	// matches".
	Identical bool `json:"identical"`

	HereActive  bool   `json:"hereActive"`
	ThereActive bool   `json:"thereActive"`
	HereType    string `json:"hereType,omitempty"`
	ThereType   string `json:"thereType,omitempty"`

	// Triggers and Steps are both sides aligned, in order. Empty rather than
	// absent, for the same reason ScenarioView's lists are.
	Triggers []PartDiff[TriggerView] `json:"triggers"`
	Steps    []PartDiff[StepView]    `json:"steps"`

	// Settings is every other field of the definition that differs — the
	// reporters, who it runs as, its name — by path.
	Settings []FieldDiff `json:"settings"`

	// Script is the body of a script-bodied scenario, compared line by line.
	// Nil when neither side is one.
	Script *ScriptDiff `json:"script,omitempty"`

	// Ignored names what was deliberately not compared, so that the panel can
	// say it rather than let "identique" claim more than it checked.
	Ignored []string `json:"ignored,omitempty"`

	// Waived is what the user asked not to compare, kept apart from Ignored
	// because the reason is not the same: Ignored differs by construction,
	// Waived differs for real and was set aside by a setting. Named on screen
	// for the same reason — a verdict of "identiques" that leaves out a field
	// has to say which.
	Waived []string `json:"waived,omitempty"`
}

// DiffOptions are the comparison's settings.
type DiffOptions struct {
	// IgnoreRunAs leaves out the user a scenario runs as. It is the field that
	// differs most between a design node and an automation node, and by
	// policy rather than by drift: automation runs everything as a service
	// account. Left in, it turns every scenario of a project into a difference
	// and buries the ones that matter.
	IgnoreRunAs bool `json:"ignoreRunAs"`
}

// isRunAsKey reports whether a top-level key of a scenario is who it runs as.
//
// Two spellings and not a prefix match: `runAsync`, which a run_scenario step
// carries, starts with the same five letters and is not who a scenario runs as.
func isRunAsKey(key string) bool {
	k := strings.ToLower(key)
	return k == "runas" || strings.HasPrefix(k, "runasuser")
}

// PartDiff is one trigger or one step of either side.
//
// Kind is " " for a part both sides carry the same way, "+" for one only here,
// "-" for one only there, and "~" for one both carry with different fields.
type PartDiff[T any] struct {
	Kind  string `json:"kind"`
	Here  *T     `json:"here,omitempty"`
	There *T     `json:"there,omitempty"`

	// Fields is what differs between the two, when both sides have the part.
	Fields []FieldDiff `json:"fields,omitempty"`
}

// FieldDiff is one leaf of a definition that differs.
//
// Kind is "+" for a field only here, "-" for one only there, and "~" for one
// both carry with different values. Path is where it lives, spelled the way the
// JSON is — `params.sql`, `params.builds[0].itemId` — because that is the one
// name for it that is not a guess.
type FieldDiff struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Here  string `json:"here,omitempty"`
	There string `json:"there,omitempty"`

	// Lines is the value compared line by line, when it is text of several
	// lines on both sides — a query, a script. Two versions of a forty-line
	// SQL step shown as two forty-line strings would hide the one line that
	// moved.
	Lines []DiffLine `json:"lines,omitempty"`
}

// ScriptDiff is the body of a script-bodied scenario on both sides.
type ScriptDiff struct {
	Identical bool       `json:"identical"`
	Lines     []DiffLine `json:"lines,omitempty"`
	TooLong   bool       `json:"tooLong,omitempty"`

	// Note is what stopped the comparison: a script that could not be read on
	// one side. Identical is then false, whatever the other side says.
	Note string `json:"note,omitempty"`
}

// scenarioHistory are the top-level fields that record an instance's own copy
// rather than the scenario: two instances disagree on them by construction.
var scenarioHistory = []string{
	"versionTag", "creationTag", "lastRun", "nextRun", "lastRunOn", "lastSuccessfulRun",
}

// CompareScenario reads one scenario on both instances and compares them.
//
// Read in parallel, like every comparison here: two machines, and nothing gained
// by waiting for the first before asking the second.
func CompareScenario(ctx context.Context, here, there *Client, projectKey, id string, opts DiffOptions) (*ScenarioDiff, error) {
	type read struct {
		def *ScenarioDefinition
		err error
	}
	left, right := make(chan read, 1), make(chan read, 1)
	go func() {
		d, err := here.ScenarioDef(ctx, projectKey, id)
		left <- read{d, err}
	}()
	go func() {
		d, err := there.ScenarioDef(ctx, projectKey, id)
		right <- read{d, err}
	}()
	a, b := <-left, <-right
	if a.err != nil {
		return nil, a.err
	}
	if b.err != nil {
		return nil, b.err
	}
	return DiffScenarios(id, a.def, b.def, there.Instance().Name, opts), nil
}

// DiffScenarios compares two definitions of the same scenario. Pure, so that
// what counts as a difference can be tested without an instance.
func DiffScenarios(id string, a, b *ScenarioDefinition, there string, opts DiffOptions) *ScenarioDiff {
	var sa, sb map[string]any
	if a != nil {
		sa = a.Settings
	}
	if b != nil {
		sb = b.Settings
	}
	va, vb := ReadScenario(sa), ReadScenario(sb)
	out := &ScenarioDiff{
		ID:          id,
		Name:        va.Name,
		HereActive:  va.Active,
		ThereActive: vb.Active,
		HereType:    va.Type,
		ThereType:   vb.Type,
		Triggers:    []PartDiff[TriggerView]{},
		Steps:       []PartDiff[StepView]{},
		Settings:    []FieldDiff{},
	}
	if out.Name == "" {
		out.Name = id
	}

	triggersA, triggersB := mapsAt(sa, "triggers"), mapsAt(sb, "triggers")
	out.Triggers = diffParts(triggersA, triggersB, va.Triggers, vb.Triggers)

	paramsA, _ := sa["params"].(map[string]any)
	paramsB, _ := sb["params"].(map[string]any)
	out.Steps = diffParts(mapsAt(paramsA, "steps"), mapsAt(paramsB, "steps"), va.Steps, vb.Steps)

	skip := map[string]bool{"triggers": true, "params.steps": true, "active": true, "type": true}
	for _, key := range scenarioHistory {
		if hasKey(sa, key) || hasKey(sb, key) {
			skip[key] = true
			out.Ignored = append(out.Ignored, key)
		}
	}
	// A script the settings carry is compared as a script, line by line, below;
	// left in here it would be reported twice, once as one long string.
	if (a != nil && a.PayloadFrom == ScriptInSettings) || (b != nil && b.PayloadFrom == ScriptInSettings) {
		skip["params.customScript.script"] = true
	}
	if opts.IgnoreRunAs {
		for _, key := range topKeys(sa, sb) {
			if isRunAsKey(key) {
				skip[key] = true
				out.Waived = append(out.Waived, key)
			}
		}
	}
	out.Settings = diffFields(sa, sb, skip)

	if scenarioHasScript(sa) || scenarioHasScript(sb) {
		out.Script = diffScript(a, b, there)
	}

	out.Identical = out.HereActive == out.ThereActive && out.HereType == out.ThereType &&
		len(out.Settings) == 0 && (out.Script == nil || out.Script.Identical)
	for _, p := range out.Triggers {
		if p.Kind != " " {
			out.Identical = false
		}
	}
	for _, p := range out.Steps {
		if p.Kind != " " {
			out.Identical = false
		}
	}
	return out
}

// topKeys is every top-level key either side carries, sorted.
func topKeys(a, b map[string]any) []string {
	seen := map[string]bool{}
	for _, m := range []map[string]any{a, b} {
		for k := range m {
			seen[k] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func hasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

// diffParts aligns two ordered lists of triggers or steps and compares each
// pair. views are the readings of the same lists, index for index.
func diffParts[T any](a, b []map[string]any, va, vb []T) []PartDiff[T] {
	out := []PartDiff[T]{}
	for _, pair := range align(partKeys(a), partKeys(b)) {
		i, j := pair[0], pair[1]
		var p PartDiff[T]
		if i >= 0 && i < len(va) {
			p.Here = &va[i]
		}
		if j >= 0 && j < len(vb) {
			p.There = &vb[j]
		}
		switch {
		case j < 0:
			p.Kind = "+"
		case i < 0:
			p.Kind = "-"
		default:
			p.Fields = diffFields(a[i], b[j], nil)
			p.Kind = " "
			if len(p.Fields) > 0 {
				p.Kind = "~"
			}
		}
		out = append(out, p)
	}
	return out
}

// partKeys is what makes two steps "the same step": their type and their name.
// Not the id, which a scenario rebuilt by hand on another instance does not
// share, and not the position, which is exactly what an inserted step changes.
func partKeys(parts []map[string]any) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = firstString(p, "type", "stepType") + "\x00" + firstString(p, "name")
	}
	return out
}

// align pairs two ordered lists by their longest common subsequence of keys.
// Each pair is (index here, index there), with -1 on the side that lacks it,
// in an order that keeps both lists' own order.
func align(a, b []string) [][2]int {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out [][2]int
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, [2]int{i, -1})
			i++
		default:
			out = append(out, [2]int{-1, j})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, [2]int{i, -1})
	}
	for ; j < len(b); j++ {
		out = append(out, [2]int{-1, j})
	}
	return out
}

// diffFields compares two definitions leaf by leaf. skip holds paths left out,
// together with everything under them.
func diffFields(a, b map[string]any, skip map[string]bool) []FieldDiff {
	fa, fb := map[string]any{}, map[string]any{}
	flatten("", a, skip, fa)
	flatten("", b, skip, fb)

	paths := make([]string, 0, len(fa)+len(fb))
	for p := range fa {
		paths = append(paths, p)
	}
	for p := range fb {
		if _, ok := fa[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	out := []FieldDiff{}
	for _, p := range paths {
		x, inA := fa[p]
		y, inB := fb[p]
		switch {
		case !inB:
			out = append(out, FieldDiff{Kind: "+", Path: p, Here: leafText(x)})
		case !inA:
			out = append(out, FieldDiff{Kind: "-", Path: p, There: leafText(y)})
		default:
			tx, ty := leafText(x), leafText(y)
			if tx == ty {
				continue
			}
			f := FieldDiff{Kind: "~", Path: p, Here: tx, There: ty}
			// Text of several lines is a body — a query, a script — and is read
			// the way code is. Past the recipe's limit it stays two strings.
			if strings.Contains(tx, "\n") || strings.Contains(ty, "\n") {
				la, lb := strings.Split(tx, "\n"), strings.Split(ty, "\n")
				if len(la) <= maxDiffLines && len(lb) <= maxDiffLines {
					f.Lines = diffLines(la, lb)
				}
			}
			out = append(out, f)
		}
	}
	return out
}

// flatten writes every leaf of v under its path. A list of plain values is one
// leaf — a schedule's days read as one thing — and a list of objects is walked
// into, since each of its entries is a thing of its own. An empty map or list is
// a leaf too: `reporters: []` against a list of three is a difference.
func flatten(prefix string, v any, skip map[string]bool, out map[string]any) {
	if prefix != "" && skip[prefix] {
		return
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 && prefix != "" {
			out[prefix] = t
			return
		}
		for k, child := range t {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			flatten(path, child, skip, out)
		}
	case []any:
		if len(t) == 0 || !hasObject(t) {
			out[prefix] = t
			return
		}
		for i, child := range t {
			flatten(prefix+"["+strconv.Itoa(i)+"]", child, skip, out)
		}
	default:
		if prefix != "" {
			out[prefix] = t
		}
	}
}

func hasObject(list []any) bool {
	for _, v := range list {
		switch v.(type) {
		case map[string]any, []any:
			return true
		}
	}
	return false
}

// leafText is a value as the panel shows it. A string as itself — a query is
// read, not unquoted — except the empty one, which would otherwise be nothing
// on the screen next to something.
func leafText(v any) string {
	if s, ok := v.(string); ok {
		if s == "" {
			return `""`
		}
		return s
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

func diffScript(a, b *ScenarioDefinition, there string) *ScriptDiff {
	switch {
	case a == nil || !a.PayloadRead:
		return &ScriptDiff{Note: withNote("le script n'a pas pu être lu ici", a)}
	case b == nil || !b.PayloadRead:
		return &ScriptDiff{Note: withNote("le script n'a pas pu être lu sur "+there, b)}
	case a.Payload == b.Payload:
		return &ScriptDiff{Identical: true}
	}
	left, right := strings.Split(a.Payload, "\n"), strings.Split(b.Payload, "\n")
	if len(left) > maxDiffLines || len(right) > maxDiffLines {
		return &ScriptDiff{TooLong: true}
	}
	return &ScriptDiff{Lines: diffLines(left, right)}
}

// withNote adds to a comparison's refusal the reason the read gave, when it gave
// one: "could not be read" is where it stopped, the note is why.
func withNote(msg string, d *ScenarioDefinition) string {
	if d != nil && d.PayloadNote != "" {
		return msg + " (" + d.PayloadNote + ")"
	}
	return msg
}

// Summary is the one-line verdict, written here so every reader of the same
// numbers says the same thing about them.
func (d *ScenarioDiff) Summary(here, there string) string {
	var parts []string
	if d.HereActive != d.ThereActive {
		if d.HereActive {
			parts = append(parts, "actif ici, désactivé là-bas")
		} else {
			parts = append(parts, "désactivé ici, actif là-bas")
		}
	}
	if d.HereType != d.ThereType {
		parts = append(parts, "type différent")
	}
	parts = append(parts, partWords(d.Triggers, "déclencheur", "modifié")...)
	parts = append(parts, partWords(d.Steps, "étape", "modifiée")...)
	if n := len(d.Settings); n > 0 {
		parts = append(parts, fmt.Sprintf("%d réglage%s différent%s", n, plural(n), plural(n)))
	}
	if s := d.Script; s != nil && !s.Identical {
		switch {
		case s.Note != "":
			parts = append(parts, "script non comparé")
		default:
			parts = append(parts, "script différent")
		}
	}
	if len(parts) == 0 {
		return here + " → " + there + " · identiques"
	}
	return here + " → " + there + " · " + strings.Join(parts, ", ")
}

// partWords counts one list's differences. changed is the participle in the
// noun's gender, singular: "étape" and "déclencheur" do not agree alike.
func partWords[T any](parts []PartDiff[T], noun, changed string) []string {
	var added, removed, modified int
	for _, p := range parts {
		switch p.Kind {
		case "+":
			added++
		case "-":
			removed++
		case "~":
			modified++
		}
	}
	var out []string
	if added > 0 {
		out = append(out, fmt.Sprintf("%d %s%s de plus ici", added, noun, plural(added)))
	}
	if removed > 0 {
		out = append(out, fmt.Sprintf("%d %s%s de plus là-bas", removed, noun, plural(removed)))
	}
	if modified > 0 {
		out = append(out, fmt.Sprintf("%d %s%s %s%s", modified, noun, plural(modified), changed, plural(modified)))
	}
	return out
}
