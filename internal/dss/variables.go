package dss

// Project variables: reading them, writing them back, and saying what a
// `${name}` in a recipe will be replaced with.
//
// DSS has three places a variable can come from and one rule for which wins: a
// project's local variables over its standard ones, and both over the
// instance's. Standard variables travel with a bundle and local ones do not,
// which is the whole point of the split — a design node and an automation node
// run the same SQL against different dates or schemas because each holds its
// own locals. So "what does ${date_arrete} mean here" is a lookup across three
// maps, one of which is usually unreadable (the instance's are an admin
// endpoint), and the answer is only worth giving if it says which map it came
// from and which one it hid.
//
// Writes follow the round-trip rule. The object read is kept whole — DSS may
// carry more than the two scopes — and a save replaces only the scope that was
// edited, after checking that nobody changed that scope in the meantime.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ProjectVariables reads a project's variables as DSS returns them: an object
// with at least `standard` and `local`, kept as a map so a save can put back
// whatever else it holds.
func (c *Client) ProjectVariables(ctx context.Context, projectKey string) (map[string]any, error) {
	var out map[string]any
	path := "/projects/" + escape(projectKey) + "/variables/"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// SaveProjectVariables writes a variables object back. It must be one
// ProjectVariables returned, with only the edited scope replaced.
func (c *Client) SaveProjectVariables(ctx context.Context, projectKey string, vars map[string]any) error {
	path := "/projects/" + escape(projectKey) + "/variables/"
	return c.put(ctx, path, nil, vars, nil)
}

// InstanceVariables reads the instance-wide variables. An admin endpoint: most
// keys get a 403 here, which callers report as "could not be read" rather than
// as "there are none".
func (c *Client) InstanceVariables(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.get(ctx, "/admin/variables/", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// The scopes a value can come from, in the words the page shows.
const (
	ScopeLocal     = "local"
	ScopeStandard  = "standard"
	ScopeInstance  = "instance"
	ScopeDeclared  = "declared"
	ScopeBuiltin   = "builtin"
	ScopePartition = "partition"
)

// VarSources is everything a lookup can consult.
type VarSources struct {
	Project  string
	Local    map[string]any
	Standard map[string]any
	Instance map[string]any

	// Declared are instance variables the person typed in because the key
	// cannot read the real ones. They rank last: a value DSS gave wins.
	Declared map[string]string

	// InstanceUnread is why the instance's variables are not in Instance — a
	// 403 on a key that is not an admin's, usually. Empty when they were read.
	InstanceUnread string
}

// SourcesOf lifts the two project scopes out of a ProjectVariables read.
func SourcesOf(project string, raw map[string]any) VarSources {
	src := VarSources{Project: project}
	src.Standard, _ = raw["standard"].(map[string]any)
	src.Local, _ = raw["local"].(map[string]any)
	return src
}

// VarShadow is a value a winning scope hid.
type VarShadow struct {
	Scope string `json:"scope"`
	Value string `json:"value"`
}

// VarRef is one variable a text uses, resolved.
type VarRef struct {
	Name string `json:"name"`

	// Value is what DSS will put in place of `${Name}`. Meaningless when
	// Unknown or when Scope is partition.
	Value string `json:"value,omitempty"`
	Scope string `json:"scope,omitempty"`

	// Shadows are the scopes that also define it and lost. A local variable
	// hiding a standard one is the case worth seeing: it is how an automation
	// node ends up running on a date nobody on the design node sees.
	Shadows []VarShadow `json:"shadows,omitempty"`

	// Lines are where the text uses it, 1-based.
	Lines []int `json:"lines,omitempty"`

	// Unknown says no source defines it; Note says why that may not be the
	// whole story, or what a value that is not text becomes.
	Unknown bool   `json:"unknown,omitempty"`
	Note    string `json:"note,omitempty"`
}

// varPattern is DSS's substitution syntax. No nesting and no newline: a `${`
// that runs to the next line is not a variable anybody wrote.
var varPattern = regexp.MustCompile(`\$\{([^{}\n]+)\}`)

// UsedVariables lists the variables a text refers to, in order of first use,
// each resolved against the sources.
func UsedVariables(text string, src VarSources) []VarRef {
	var out []VarRef
	index := map[string]int{}
	for lineNo, line := range strings.Split(text, "\n") {
		for _, m := range varPattern.FindAllStringSubmatch(line, -1) {
			name := strings.TrimSpace(m[1])
			i, seen := index[name]
			if !seen {
				i = len(out)
				index[name] = i
				out = append(out, src.Lookup(name))
			}
			lines := out[i].Lines
			if len(lines) == 0 || lines[len(lines)-1] != lineNo+1 {
				out[i].Lines = append(lines, lineNo+1)
			}
		}
	}
	return out
}

// Lookup resolves one name.
func (src VarSources) Lookup(name string) VarRef {
	ref := VarRef{Name: name}
	// Partition variables are filled by the build that runs the recipe, for the
	// partition it is building. There is no value to give before that, and
	// showing one would be showing a guess.
	if strings.HasPrefix(name, "DKU_DST_") || strings.HasPrefix(name, "DKU_SRC_") {
		ref.Scope = ScopePartition
		ref.Note = "variable de partition : sa valeur dépend de la partition construite"
		return ref
	}
	type scope struct {
		name string
		vars map[string]any
	}
	declared := map[string]any{}
	for k, v := range src.Declared {
		declared[k] = v
	}
	for _, sc := range []scope{{ScopeLocal, src.Local}, {ScopeStandard, src.Standard}, {ScopeInstance, src.Instance}, {ScopeDeclared, declared}} {
		v, ok := sc.vars[name]
		if !ok {
			continue
		}
		text, note := render(v)
		if ref.Scope == "" {
			ref.Scope, ref.Value, ref.Note = sc.name, text, note
			continue
		}
		ref.Shadows = append(ref.Shadows, VarShadow{Scope: sc.name, Value: text})
	}
	if ref.Scope != "" {
		return ref
	}
	if name == "projectKey" && src.Project != "" {
		ref.Scope, ref.Value = ScopeBuiltin, src.Project
		return ref
	}
	ref.Unknown = true
	if src.InstanceUnread != "" {
		ref.Note = "ni locale ni standard ; les variables d'instance n'ont pas pu être lues (" + src.InstanceUnread + ") : elle peut en être une, à déclarer dans les réglages de l'instance"
	} else {
		ref.Note = "définie nulle part : ni dans le projet, ni dans l'instance"
	}
	return ref
}

// render is what a value becomes once substituted into text. A string is
// itself; anything else is its JSON, which is what DSS writes — and it is said,
// because a list pasted into a WHERE clause is rarely what was meant.
func render(v any) (string, string) {
	switch t := v.(type) {
	case string:
		return t, ""
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), ""
	case bool:
		return strconv.FormatBool(t), ""
	case nil:
		return "", "valeur nulle : remplacée par du vide"
	}
	b, _ := json.Marshal(v)
	return string(b), "valeur non textuelle, écrite en JSON"
}

// Substitute replaces every variable of a text with its value, the way DSS
// does before running a SQL recipe. What it cannot resolve is returned instead
// of substituted: running a query with a `${…}` left in it, or with a value
// made up for it, would be running a different query from the one DSS runs.
func Substitute(text string, src VarSources) (string, []VarRef, []string) {
	refs := UsedVariables(text, src)
	known := map[string]bool{}
	for _, r := range refs {
		known[r.Name] = true
	}
	var missing []string
	out := text
	// A value may itself use variables ("db": "${snowflake_env}"), and DSS
	// expands those too. The depth bound is what stops a variable that
	// refers to itself: what is still unexpanded then is reported, not run.
	for depth := 0; ; depth++ {
		used := UsedVariables(out, src)
		if len(used) == 0 {
			return out, refs, nil
		}
		if depth == maxVarDepth {
			for _, r := range used {
				missing = append(missing, r.Name)
			}
			return "", refs, missing
		}
		values := map[string]string{}
		for _, r := range used {
			if !known[r.Name] {
				known[r.Name] = true
				refs = append(refs, r)
			}
			if r.Unknown || r.Scope == ScopePartition {
				missing = append(missing, r.Name)
				continue
			}
			values[r.Name] = r.Value
		}
		if len(missing) > 0 {
			return "", refs, missing
		}
		out = varPattern.ReplaceAllStringFunc(out, func(m string) string {
			return values[strings.TrimSpace(varPattern.FindStringSubmatch(m)[1])]
		})
	}
}

// maxVarDepth bounds how many times a value may refer to another variable.
const maxVarDepth = 10

// VarRow is one variable of the project as the variables panel lists it: the
// value that wins, and what it hides.
type VarRow struct {
	Name    string      `json:"name"`
	Value   string      `json:"value"`
	Scope   string      `json:"scope"`
	Shadows []VarShadow `json:"shadows,omitempty"`
	Note    string      `json:"note,omitempty"`
}

// ResolvedRows is every variable the project and the instance define, each
// resolved: the table that answers "what will a recipe see".
func ResolvedRows(src VarSources) []VarRow {
	names := map[string]bool{}
	for _, m := range []map[string]any{src.Local, src.Standard, src.Instance} {
		for k := range m {
			names[k] = true
		}
	}
	for k := range src.Declared {
		names[k] = true
	}
	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	out := make([]VarRow, 0, len(sorted))
	for _, name := range sorted {
		r := src.Lookup(name)
		out = append(out, VarRow{Name: name, Value: r.Value, Scope: r.Scope, Shadows: r.Shadows, Note: r.Note})
	}
	return out
}

// ScopeText is one scope as it is edited: indented JSON, keys sorted, so that
// two reads of the same scope give the same text and a comparison of texts is
// a comparison of values.
func ScopeText(raw map[string]any, scope string) string {
	v, ok := raw[scope]
	if !ok || v == nil {
		v = map[string]any{}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ParseScope reads what someone typed for a scope. It has to be a JSON object,
// and when it is not, the error says where it stopped — a line and a column,
// not a byte offset.
func ParseScope(text string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line, col := position(text, se.Offset)
			return nil, fmt.Errorf("JSON illisible ligne %d, colonne %d", line, col)
		}
		return nil, fmt.Errorf("JSON illisible : %v", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("JSON illisible : du texte après la fin de l'objet")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("une portée de variables est un objet JSON { … }, pas une valeur seule")
	}
	return normalise(obj).(map[string]any), nil
}

// normalise turns the json.Numbers UseNumber left behind into what an ordinary
// decode gives, so that a value typed as 12 is written back as 12 and compares
// equal to the 12 a read returns. UseNumber is there only so that a number too
// long for a float is refused rather than rounded.
func normalise(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalise(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = normalise(x)
		}
		return t
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return float64(i)
		}
		f, _ := t.Float64()
		return f
	}
	return v
}

// position turns a byte offset into a 1-based line and column.
func position(text string, offset int64) (int, int) {
	if offset > int64(len(text)) {
		offset = int64(len(text))
	}
	before := text[:offset]
	line := strings.Count(before, "\n") + 1
	col := len(before) - strings.LastIndex(before, "\n")
	return line, col
}

// SameScope reports whether two texts hold the same values. Formatting and key
// order do not count: both are compared as the indented JSON ScopeText writes.
func SameScope(a, b string) bool {
	pa, errA := ParseScope(a)
	pb, errB := ParseScope(b)
	if errA != nil || errB != nil {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	ja, _ := json.Marshal(pa)
	jb, _ := json.Marshal(pb)
	return bytes.Equal(ja, jb)
}
