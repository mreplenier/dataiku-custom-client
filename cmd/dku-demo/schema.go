package main

// The output-schema question, demo side.
//
// DSS asks it of itself after every recipe save: the code writes some set of
// columns, the output dataset declares another, and someone has to say what to
// do about the difference. The client now asks it too, so the demo has to be
// able to answer — an endpoint that always 404s would leave the whole exchange
// impossible to look at from a machine with no instance.
//
// The answer is worked out from the query's own text. That is a demo's licence,
// not a claim about SQL: a real instance runs the statement against the
// database and reads the result set's metadata, which is the only way to know
// what a SELECT returns. Here the final SELECT list is read for the names it
// gives its columns, which is enough to make editing a query change a schema,
// and honest about being a stand-in.

import (
	"encoding/json"
	"regexp"
	"strings"
)

var identifier = regexp.MustCompile(`^[A-Za-z_]\w*$`)

// outputColumns reads the columns a query's last SELECT names.
//
// Anything it cannot read the name of is skipped rather than guessed at: a
// column called END, picked off the tail of a CASE expression, would be worse
// than the column being missing.
func outputColumns(sql string) []column {
	i := strings.LastIndex("\n"+sql, "\nSELECT")
	if i < 0 {
		return nil
	}
	body := sql[i:]
	if j := strings.Index(body, "\nFROM"); j >= 0 {
		body = body[:j]
	}
	lines := strings.Split(body, "\n")
	if len(lines) > 0 {
		lines = lines[1:] // the SELECT itself
	}

	// Entries can run over several lines — a window function with its own
	// ORDER BY does — so a line is only an entry once it ends on a comma or
	// runs out.
	var items []string
	var acc string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		acc = strings.TrimSpace(acc + " " + line)
		if strings.HasSuffix(acc, ",") {
			items = append(items, strings.TrimSuffix(acc, ","))
			acc = ""
		}
	}
	if acc != "" {
		items = append(items, acc)
	}

	var out []column
	seen := map[string]bool{}
	for _, item := range items {
		name := columnName(item)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, column{Name: name, Type: columnType(name)})
	}
	if len(out) < 2 {
		// Not enough of it was readable to call it a schema.
		return nil
	}
	return out
}

// columnName is what an entry of a SELECT list calls itself: what follows AS,
// or the column being read when the entry is only a column.
func columnName(item string) string {
	if i := strings.LastIndex(strings.ToUpper(item), " AS "); i >= 0 {
		return unquote(strings.TrimSpace(item[i+4:]))
	}
	// A bare reference — t."x", c.x, "x" — and nothing else. An expression
	// without a name of its own is left out.
	bare := strings.TrimSpace(item)
	if strings.ContainsAny(bare, "()' ") {
		return ""
	}
	if i := strings.LastIndex(bare, "."); i >= 0 {
		bare = bare[i+1:]
	}
	return unquote(bare)
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"`)
	if !identifier.MatchString(s) {
		return ""
	}
	return s
}

// columnType is the type this demo gives a column it has just met, from the
// naming the rest of the flow already follows.
func columnType(name string) string {
	switch {
	case strings.HasSuffix(name, "_id"):
		return "bigint"
	case strings.HasPrefix(name, "date_") || strings.HasSuffix(name, "_date") ||
		strings.Contains(name, "date_"):
		return "date"
	case strings.HasPrefix(name, "nb_") || strings.HasPrefix(name, "pts_") ||
		strings.HasSuffix(name, "_rang") || name == "rang" || name == "decile":
		return "int"
	case strings.Contains(name, "montant") || strings.Contains(name, "taux") ||
		strings.Contains(name, "prime") || strings.HasSuffix(name, "_pct") ||
		strings.HasSuffix(name, "_total") || strings.HasSuffix(name, "_moyen") ||
		strings.Contains(name, "score"):
		return "double"
	default:
		return "string"
	}
}

// settleSchemas makes the demo agree with itself: a dataset declares the columns
// the recipe that writes it actually names.
//
// Without it every recipe opens on a schema question, because the synthetic
// schemas and the generated SQL were written independently — which would show
// the feature permanently and therefore show it wrong. The question has to be
// the answer to something someone did, so the demo starts settled and only goes
// out of step when a query is edited.
//
// Walked in insertion order, which is the order the flow was built in and
// therefore topological: by the time a step is reached, its inputs already
// declare what their own recipes write, and the query is generated from those.
func (p *project) settleSchemas() {
	for _, ref := range p.order {
		kind, ok := p.recipeKinds[ref]
		if !ok || !sqlKinds[kind] {
			continue
		}
		cols := outputColumns(p.payload(ref))
		if cols == nil {
			continue
		}
		for _, out := range p.nodes[ref].Successors {
			if p.nodes[out].Type == "COMPUTABLE_DATASET" {
				p.schemaOverride[out] = cols
			}
		}
	}
}

// schemaUpdateJSON answers the question the way DSS answers it: the outputs
// that no longer match, each with the schema it would become.
func (p *project) schemaUpdateJSON(recipe, payload string) string {
	type col struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	computables := []map[string]any{}

	next := outputColumns(payload)
	for _, out := range p.nodes[recipe].Successors {
		if p.nodes[out].Type != "COMPUTABLE_DATASET" || next == nil {
			continue
		}
		current := p.columnsOf(out)
		added, removed, changed := 0, 0, 0
		have := map[string]string{}
		for _, c := range current {
			have[c.Name] = c.Type
		}
		will := map[string]bool{}
		for _, c := range next {
			will[c.Name] = true
			switch typ, ok := have[c.Name]; {
			case !ok:
				added++
			case !strings.EqualFold(typ, c.Type):
				changed++
			}
		}
		for _, c := range current {
			if !will[c.Name] {
				removed++
			}
		}
		if added+removed+changed == 0 {
			continue
		}
		columns := make([]col, 0, len(next))
		for _, c := range next {
			columns = append(columns, col{c.Name, c.Type})
		}
		computables = append(computables, map[string]any{
			"type":                   "DATASET",
			"datasetName":            out,
			"newSchema":              map[string]any{"columns": columns},
			"totalIncompatibilities": added + removed + changed,
		})
	}

	payloadJSON, _ := json.Marshal(map[string]any{
		"totalIncompatibilities": len(computables),
		"computables":            computables,
	})
	return string(payloadJSON)
}

// applySchemaUpdate is the yes: the dataset now declares what the recipe writes.
func (p *project) applySchemaUpdate(body map[string]any) {
	name, _ := body["computableId"].(string)
	schema, _ := body["newSchema"].(map[string]any)
	if name == "" || schema == nil {
		return
	}
	raw, _ := schema["columns"].([]any)
	cols := make([]column, 0, len(raw))
	for _, item := range raw {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		n, _ := c["name"].(string)
		t, _ := c["type"].(string)
		if n == "" {
			continue
		}
		if t == "" {
			t = columnType(n)
		}
		cols = append(cols, column{Name: n, Type: t})
	}
	if len(cols) == 0 {
		return
	}
	p.schemaOverride[name] = cols
}
