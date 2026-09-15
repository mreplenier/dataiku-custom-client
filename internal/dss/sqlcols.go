package dss

// Reading a query well enough to follow one column through it.
//
// The column lineage this client had followed *names*: a dataset was on the path
// if its schema carried a column of that name. That is honest and it is wrong
// wherever a recipe writes `client_id AS id` — the trail stops at exactly the
// place someone opened it to understand. And now that every recipe worth
// following is a query, the answer is in the query.
//
// This is not a SQL parser and must not be mistaken for one. It reads the shape
// of a SELECT — its output list, its aliases, its FROM, its CTEs — and gives up
// on everything else. The rule it is built on:
//
//	**Never guess.** A column whose source cannot be read is reported as
//	unresolved, with the expression that defeated it. A trail that says "I lose
//	it here" is useful; a trail that invents a link is worse than no trail,
//	because it will be believed.
//
// What it handles is what real queries are mostly made of: `a`, `t.a`, `a AS b`,
// `t.a AS b`, `*`, `t.*`, an expression over several columns, and CTEs — which
// matter more than they look, because a query written with `WITH` is a query
// whose final SELECT names none of the real tables.

import (
	"strings"
)

// ColumnOrigin is where one output column of a query comes from.
type ColumnOrigin struct {
	// Name is the column as the query names it on the way out.
	Name string `json:"name"`

	// Sources are the columns it reads. One for a rename, several for an
	// expression, none for something computed out of nothing (a literal, a
	// CURRENT_DATE).
	Sources []ColumnRef `json:"sources,omitempty"`

	// Derived says the column is not a copy of its source but something
	// computed from it — a SUM, a CASE, a concatenation. The trail still
	// follows it, and says so: "montant_total vient de montant, agrégé" is a
	// different fact from "id vient de client_id".
	Derived bool `json:"derived,omitempty"`

	// Expr is the text this came out of, kept for the one case that matters:
	// saying what could not be read.
	Expr string `json:"expr,omitempty"`
}

// ColumnRef is a column named in a query, with whatever qualified it.
type ColumnRef struct {
	// Qualifier is the table or alias in front of the dot, empty when there was
	// none. Resolving it to a dataset is the caller's job — this file knows
	// nothing about datasets.
	Qualifier string `json:"qualifier,omitempty"`
	Column    string `json:"column"`
}

// QueryColumns is what a query says about its own output.
type QueryColumns struct {
	// Columns is one entry per output column, in order. Empty when the query
	// could not be read at all.
	Columns []ColumnOrigin `json:"columns,omitempty"`

	// Star is set when the output list carries a `*` — the query passes through
	// everything it reads, and its output columns are not knowable from the
	// query alone. Qualifiers holds what was in front of the stars, so
	// `SELECT a.*, b.x` can still say which side the rest came from.
	Star           bool     `json:"star,omitempty"`
	StarQualifiers []string `json:"starQualifiers,omitempty"`

	// From is the tables the final SELECT reads, by alias. A CTE that was
	// resolved does not appear here; what appears is what the query really
	// touches, which is what a caller has to match against the recipe's inputs.
	From []FromRef `json:"from,omitempty"`

	// Parsed says whether any of this is worth trusting.
	Parsed bool   `json:"parsed"`
	Reason string `json:"reason,omitempty"`
}

// FromRef is one table named in a FROM or a JOIN.
type FromRef struct {
	// Table is the last segment of whatever was written — `"ANALYTICS"."DKU"."CLIENTS"`
	// comes back as CLIENTS, because that is the part a dataset's address can be
	// matched against.
	Table string `json:"table"`
	Alias string `json:"alias,omitempty"`
}

// ReadQueryColumns works out where each output column of a query comes from.
//
// Only SELECT statements. A script of several statements, an INSERT, anything
// with a shape this does not recognise comes back unparsed and says why.
func ReadQueryColumns(sql string) *QueryColumns {
	clean := stripComments(sql)
	if strings.TrimSpace(clean) == "" {
		return &QueryColumns{Reason: "requête vide"}
	}

	ctes, body := splitCTEs(clean)
	sel := parseSelect(body)
	if sel == nil {
		return &QueryColumns{Reason: "aucun SELECT lisible dans cette requête"}
	}

	out := &QueryColumns{Parsed: true}
	out.From = sel.from
	for _, item := range sel.items {
		if item.star {
			out.Star = true
			if item.starQualifier != "" {
				out.StarQualifiers = append(out.StarQualifiers, item.starQualifier)
			}
			continue
		}
		out.Columns = append(out.Columns, item.origin)
	}

	// Resolve through the CTEs. A query written with WITH names none of the real
	// tables in its final SELECT, so without this the trail stops at the first
	// `base` or `agrege` and reports it as a table nobody can find.
	if len(ctes) > 0 {
		out.resolveCTEs(ctes, 0)
	}
	return out
}

// maxCTEDepth stops a query that refers to itself from taking the process with
// it. Six is deeper than any query anyone writes by hand.
const maxCTEDepth = 6

// resolveCTEs rewrites every source that points at a CTE into whatever that CTE
// read, following as far as the real tables.
func (q *QueryColumns) resolveCTEs(ctes map[string]string, depth int) {
	if depth >= maxCTEDepth {
		return
	}
	// Which aliases in this query's FROM are CTEs rather than tables.
	inner := map[string]*QueryColumns{}
	var real []FromRef
	for _, f := range q.From {
		body, isCTE := ctes[strings.ToLower(f.Table)]
		if !isCTE {
			real = append(real, f)
			continue
		}
		sub := ReadQueryColumns(carryCTEs(ctes, body))
		if sub.Parsed {
			inner[strings.ToLower(nonEmpty(f.Alias, f.Table))] = sub
			inner[strings.ToLower(f.Table)] = sub
			real = append(real, sub.From...)
		}
	}
	if len(inner) == 0 {
		return
	}
	q.From = dedupeFrom(real)

	for i := range q.Columns {
		var resolved []ColumnRef
		derived := q.Columns[i].Derived
		for _, src := range q.Columns[i].Sources {
			sub := inner[strings.ToLower(src.Qualifier)]
			if sub == nil && len(inner) == 1 && src.Qualifier == "" {
				// Unqualified, and there is only one thing it could have come
				// from. That is not a guess: there is nowhere else.
				for _, only := range inner {
					sub = only
				}
			}
			if sub == nil {
				resolved = append(resolved, src)
				continue
			}
			found := false
			for _, col := range sub.Columns {
				if strings.EqualFold(col.Name, src.Column) {
					resolved = append(resolved, col.Sources...)
					derived = derived || col.Derived
					found = true
					break
				}
			}
			if !found {
				// The CTE passed everything through, so the name it was asked
				// for is the name it read.
				if sub.Star {
					resolved = append(resolved, ColumnRef{Column: src.Column})
				} else {
					resolved = append(resolved, src)
				}
			}
		}
		q.Columns[i].Sources = dedupeRefs(resolved)
		q.Columns[i].Derived = derived
	}
}

// carryCTEs puts the WITH block back in front of a CTE's body, so that a CTE
// reading another CTE can be read the same way.
func carryCTEs(ctes map[string]string, body string) string {
	if len(ctes) == 0 {
		return body
	}
	var b strings.Builder
	b.WriteString("WITH ")
	first := true
	for name, text := range ctes {
		if !first {
			b.WriteString(", ")
		}
		first = false
		b.WriteString(name)
		b.WriteString(" AS (")
		b.WriteString(text)
		b.WriteString(")")
	}
	b.WriteString(" ")
	b.WriteString(body)
	return b.String()
}

// ---- the reading itself ----

type selectItem struct {
	origin        ColumnOrigin
	star          bool
	starQualifier string
}

type parsedSelect struct {
	items []selectItem
	from  []FromRef
}

// parseSelect reads the last top-level SELECT of a body and its FROM.
//
// The last one, not the first: a query whose final statement is the one that
// writes the output is the only one this is about, and a subquery in a WHERE is
// not it. Depth is tracked so a SELECT inside brackets is never mistaken for the
// outer one.
func parseSelect(body string) *parsedSelect {
	start := lastTopLevel(body, "select")
	if start < 0 {
		return nil
	}
	rest := body[start+len("select"):]
	// DISTINCT and friends sit between SELECT and the list, and say nothing
	// about where a column comes from.
	rest = strings.TrimSpace(rest)
	for _, word := range []string{"distinct on", "distinct", "all"} {
		if hasWordPrefix(rest, word) {
			rest = strings.TrimSpace(rest[len(word):])
			if strings.HasPrefix(rest, "(") {
				if end := matchParen(rest); end > 0 {
					rest = strings.TrimSpace(rest[end+1:])
				}
			}
		}
	}

	fromAt := firstTopLevel(rest, "from")
	list := rest
	var fromPart string
	if fromAt >= 0 {
		list = rest[:fromAt]
		fromPart = rest[fromAt+len("from"):]
	}

	out := &parsedSelect{}
	for _, raw := range splitTopLevel(list, ',') {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		out.items = append(out.items, readItem(item))
	}
	if fromPart != "" {
		out.from = readFrom(fromPart)
	}
	if len(out.items) == 0 {
		return nil
	}
	return out
}

// readItem works out what one entry of a SELECT list produces and from what.
func readItem(item string) selectItem {
	expr, alias := splitAlias(item)
	expr = strings.TrimSpace(expr)

	if strings.HasSuffix(expr, "*") {
		qualifier := strings.TrimSuffix(expr, "*")
		qualifier = strings.TrimSuffix(strings.TrimSpace(qualifier), ".")
		return selectItem{star: true, starQualifier: unquoteIdent(strings.TrimSpace(qualifier))}
	}

	// A plain column reference, qualified or not: the one case that is a rename
	// rather than a computation.
	if ref, ok := plainRef(expr); ok {
		name := alias
		if name == "" {
			name = ref.Column
		}
		return selectItem{origin: ColumnOrigin{
			Name:    name,
			Sources: []ColumnRef{ref},
			Expr:    expr,
		}}
	}

	// Anything else. Every identifier in it that is not a function name or a
	// keyword is a column it reads — which is a heuristic, and is why the result
	// is marked derived rather than presented as a rename.
	refs := identifiers(expr)
	name := alias
	if name == "" {
		// An expression with no alias has a name only the engine knows. Reported
		// as unnamed rather than invented.
		name = ""
	}
	return selectItem{origin: ColumnOrigin{
		Name:    name,
		Sources: refs,
		Derived: true,
		Expr:    strings.Join(strings.Fields(expr), " "),
	}}
}

// splitAlias separates an item from its output name: `expr AS name`, or
// `expr name`, or neither.
func splitAlias(item string) (expr, alias string) {
	trimmed := strings.TrimSpace(item)
	if at := lastTopLevel(trimmed, "as"); at >= 0 {
		return trimmed[:at], unquoteIdent(strings.TrimSpace(trimmed[at+len("as"):]))
	}
	// A trailing bare identifier is an alias only when something precedes it and
	// that something does not end in an operator — `a + b c` aliases, `a +` does
	// not.
	fields := splitTopLevelFields(trimmed)
	if len(fields) >= 2 {
		last := fields[len(fields)-1]
		if isBareIdent(last) && !endsWithOperator(fields[len(fields)-2]) {
			return strings.TrimSuffix(trimmed, last), unquoteIdent(last)
		}
	}
	return trimmed, ""
}

// plainRef reads `col`, `"col"`, `t.col` or `"t"."col"` and nothing else.
func plainRef(expr string) (ColumnRef, bool) {
	parts := splitQualified(expr)
	if parts == nil {
		return ColumnRef{}, false
	}
	switch len(parts) {
	case 1:
		return ColumnRef{Column: parts[0]}, true
	default:
		// More than two parts is schema.table.column; the qualifier that matters
		// is the one next to the column.
		return ColumnRef{Qualifier: parts[len(parts)-2], Column: parts[len(parts)-1]}, true
	}
}

// readFrom reads the tables of a FROM clause, stopping where the clause does.
func readFrom(part string) []FromRef {
	end := len(part)
	for _, stop := range []string{"where", "group by", "having", "order by", "limit", "window", "qualify", "union", "fetch"} {
		if at := firstTopLevel(part, stop); at >= 0 && at < end {
			end = at
		}
	}
	part = part[:end]

	var out []FromRef
	// Split on commas and on every flavour of JOIN. What joins to what does not
	// matter here: the question is only which tables are in play.
	for _, piece := range splitJoins(part) {
		for _, one := range splitTopLevel(piece, ',') {
			if ref, ok := readFromItem(one); ok {
				out = append(out, ref)
			}
		}
	}
	return dedupeFrom(out)
}

func readFromItem(one string) (FromRef, bool) {
	s := strings.TrimSpace(one)
	if s == "" || strings.HasPrefix(s, "(") {
		// A subquery in a FROM. Not read: following into one is a different
		// piece of work, and claiming its columns would be guessing.
		return FromRef{}, false
	}
	// Drop anything after ON — that is a join condition, not a table.
	if at := firstTopLevel(s, "on"); at >= 0 {
		s = s[:at]
	}
	if at := firstTopLevel(s, "using"); at >= 0 {
		s = s[:at]
	}
	fields := splitTopLevelFields(s)
	if len(fields) == 0 {
		return FromRef{}, false
	}
	ref := FromRef{Table: lastSegment(fields[0])}
	if len(fields) >= 3 && strings.EqualFold(fields[1], "as") {
		ref.Alias = unquoteIdent(fields[2])
	} else if len(fields) >= 2 && isBareIdent(fields[1]) && !isKeyword(fields[1]) {
		ref.Alias = unquoteIdent(fields[1])
	}
	if ref.Table == "" {
		return FromRef{}, false
	}
	return ref, true
}

// splitCTEs pulls a WITH block apart into its named bodies and what follows.
func splitCTEs(sql string) (map[string]string, string) {
	trimmed := strings.TrimSpace(sql)
	if !hasWordPrefix(strings.ToLower(trimmed), "with") {
		return nil, trimmed
	}
	rest := strings.TrimSpace(trimmed[len("with"):])
	if hasWordPrefix(strings.ToLower(rest), "recursive") {
		rest = strings.TrimSpace(rest[len("recursive"):])
	}

	ctes := map[string]string{}
	for {
		at := firstTopLevel(rest, "as")
		if at < 0 {
			break
		}
		name := unquoteIdent(strings.TrimSpace(rest[:at]))
		after := strings.TrimSpace(rest[at+len("as"):])
		if !strings.HasPrefix(after, "(") {
			break
		}
		end := matchParen(after)
		if end < 0 {
			break
		}
		if name != "" {
			ctes[strings.ToLower(name)] = after[1:end]
		}
		rest = strings.TrimSpace(after[end+1:])
		if strings.HasPrefix(rest, ",") {
			rest = strings.TrimSpace(rest[1:])
			continue
		}
		break
	}
	return ctes, rest
}
