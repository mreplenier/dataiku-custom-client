package dss

// Reading one entry of a SELECT list: what it produces, and from which columns.
//
// Not a SQL parser. It reads the shape of an item — `a`, `t.a`, `a AS b`, `t.*`,
// an expression — and says "derived" for anything it cannot call a plain
// rename, rather than presenting a guess as a source.

import "strings"

// ColumnOrigin is where one output column of a query comes from.
type ColumnOrigin struct {
	// Name is the column as the query names it on the way out.
	Name string

	// Sources are the columns it reads. One for a rename, several for an
	// expression, none for something computed out of nothing (a literal, a
	// CURRENT_DATE).
	Sources []ColumnRef

	// Derived says the column is computed from its sources rather than copied.
	Derived bool

	// Expr is the text this came out of.
	Expr string
}

// ColumnRef is a column named in a query, with whatever qualified it.
type ColumnRef struct {
	// Qualifier is the table or alias in front of the dot, empty when there was
	// none.
	Qualifier string
	Column    string
}

type selectItem struct {
	origin        ColumnOrigin
	star          bool
	starQualifier string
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
	// rather than a computation. A keyword that parses as one — CURRENT_DATE,
	// TRUE — is not a column, and calling it one would give a source to
	// something that reads nothing.
	if ref, ok := plainRef(expr); ok && !isKeyword(ref.Column) {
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
	// is marked derived rather than presented as a rename. An expression with no
	// alias has a name only the engine knows: left empty rather than invented.
	return selectItem{origin: ColumnOrigin{
		Name:    alias,
		Sources: identifiers(expr),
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
