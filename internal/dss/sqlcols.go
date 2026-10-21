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
	"regexp"
	"sort"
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

	// Kind says what sort of computation a derived column is: "window",
	// "agg", "case", "cast", "func" or "expr".
	Kind string `json:"kind,omitempty"`

	// Inner is the expression that computed the column further down, when this
	// query only recopies or wraps a column a CTE or a subquery had computed:
	// `SELECT total AS ca FROM base` holds no SUM, `base` does.
	Inner string `json:"inner,omitempty"`

	// Unread is what the expression holds that could not be followed — a
	// bracketed query whose columns did not resolve — so that the trail can
	// say its answer for this column is not complete.
	Unread string `json:"unread,omitempty"`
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
	//
	// StarBare tells `SELECT *` from `SELECT a.*`, which the qualifier list
	// alone cannot: `SELECT *, b.*` and `SELECT b.*` both leave `b` in it, and
	// the first covers every table read while the second covers one.
	Star           bool     `json:"star,omitempty"`
	StarBare       bool     `json:"starBare,omitempty"`
	StarQualifiers []string `json:"starQualifiers,omitempty"`

	// StarExcept is the names a star does not carry as they are: Snowflake's
	// `* EXCLUDE (a)` drops them, `* REPLACE (… AS a)` and `* RENAME (a AS b)`
	// give them as columns of their own, in Columns.
	StarExcept []string `json:"starExcept,omitempty"`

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
	return readQuery(sql, 0, nil)
}

// maxNesting stops a query that refers to itself from taking the process with
// it. Not a bound on honest queries: a recipe written as a chain of CTEs —
// sources, base, a branch per case, a UNION of them, an aggregate, a join, a
// dedup — is ten deep, and at six the last CTE read as a real table.
const maxNesting = 32

// queryMemo is the queries already read in one parse, by text. A CTE that two
// others read — the stacked rows that are both aggregated and joined back —
// is read once: read again on each path, a chain of such diamonds cost two to
// the power of its depth.
type queryMemo map[string]*QueryColumns

func (m queryMemo) read(sql string, depth int) *QueryColumns {
	if q, ok := m[sql]; ok {
		return q
	}
	q := readQuery(sql, depth, m)
	m[sql] = q
	return q
}

func readQuery(sql string, depth int, memo queryMemo) *QueryColumns {
	if memo == nil {
		memo = queryMemo{}
	}
	clean := withoutSessionPreamble(stripComments(sql))
	if strings.TrimSpace(clean) == "" {
		return &QueryColumns{Reason: "requête vide"}
	}

	// `INSERT INTO cible (a, b) SELECT x, y FROM …` is how a SQL *script*
	// recipe writes its output, and the names that come out of it are the ones
	// in the brackets, not the ones in the SELECT. Read the query and rename by
	// position — which is what the statement itself does.
	if names, rest, ok := insertTargets(clean); ok {
		q := readQuery(rest, depth, memo)
		for i := range q.Columns {
			if i < len(names) {
				q.Columns[i].Name = names[i]
			}
		}
		return q
	}

	ctes, body := splitCTEs(clean)

	// A query built with UNION — or INTERSECT, or EXCEPT — is several queries,
	// and SQL lines their output lists up by position: column N of the result
	// reads column N of every branch. Reading one of them, which is what taking
	// the last SELECT amounted to, dropped the other half of the lineage without
	// saying a word about it.
	if branches := splitSetOps(body); len(branches) > 1 && depth < maxNesting {
		return mergeBranches(ctes, branches, depth, memo)
	}

	sel := parseSelect(body)
	if sel == nil {
		return &QueryColumns{Reason: "aucun SELECT lisible dans cette requête"}
	}

	out := &QueryColumns{Parsed: true}
	for _, item := range sel.items {
		if !item.star {
			out.Columns = append(out.Columns, item.origin)
		}
		out.Columns = append(out.Columns, item.extra...)
	}

	// What the FROM names that is not a real table: a CTE, or a subquery written
	// in place. They are the same problem — a name in the output list that
	// resolves to another query's output list — and are resolved together.
	//
	// Both matter more than they look. A query written with WITH names none of
	// its real tables in the final SELECT, and `FROM (SELECT … ) x` is how
	// anyone writes a window function they then filter on. Stopping at either
	// loses the table the trail was following.
	inner := map[string]*QueryColumns{}
	var real []FromRef
	// opaque: a FROM entry that is a query and could not be read. A bare `*`
	// over it covers columns nobody can list, so it stays a star.
	opaque := false
	if depth < maxNesting {
		for _, f := range sel.from {
			var sub *QueryColumns
			switch {
			case f.sub != "":
				// With the WITH block carried in, because a subquery written
				// inside a query that has CTEs reads those CTEs. Without it,
				// `FROM ( SELECT r.* FROM retenues r ) AS x` came back saying
				// the column comes from a table called `retenues` — a name that
				// matches no dataset on any instance, so the trail died at the
				// one hop that was supposed to cross the query.
				sub = memo.read(carryCTEs(ctes, f.sub), depth+1)
			default:
				if body, isCTE := ctes[strings.ToLower(f.Table)]; isCTE {
					sub = memo.read(carryCTEs(ctes, body), depth+1)
				}
			}
			if sub == nil {
				real = append(real, f.FromRef)
				continue
			}
			if !sub.Parsed {
				opaque = true
				continue
			}
			for _, name := range []string{f.Alias, f.Table} {
				if name != "" {
					inner[strings.ToLower(name)] = sub
				}
			}
			// Hoisted without their aliases: an alias belongs to the scope it
			// was written in, and at this level `r` names nothing. Callers match
			// on the table, and a qualifier that resolves to nothing would be a
			// claim this cannot support.
			for _, inner := range sub.From {
				real = append(real, FromRef{Table: inner.Table})
			}
		}
	} else {
		for _, f := range sel.from {
			real = append(real, f.FromRef)
		}
	}
	out.From = dedupeFrom(real)
	if len(inner) > 0 {
		out.resolve(inner)
	}
	out.expandStars(sel, inner, opaque)
	return out
}

// expandStars puts the output list back in the order the SELECT wrote it, with
// every star over a CTE or a subquery replaced by the columns that query
// produces.
//
// A star over a query whose output list is known is not a star: it is that
// list. Left as a star, `SELECT j.* FROM joined j` handed the trail nothing but
// a name to look for in every table underneath, and a join key — the one
// column every side declares — came out as coming from all of them, when the
// CTE had said `personnes.numero_personne` in so many words.
//
// What stays a star is what really is one: a star over a real table, or over a
// query that itself ends in a star — said then in terms of the real tables,
// since the alias it was written against names nothing at this level.
func (q *QueryColumns) expandStars(sel *parsedSelect, inner map[string]*QueryColumns, opaque bool) {
	explicit := q.Columns
	q.Columns = nil
	next := 0
	for _, item := range sel.items {
		if !item.star {
			q.Columns = append(q.Columns, explicit[next])
			next++
			continue
		}
		q.expandStar(item, sel, inner, opaque)
		// What the star's REPLACE and RENAME made, after what it carried.
		q.Columns = append(q.Columns, explicit[next:next+len(item.extra)]...)
		next += len(item.extra)
	}
	seen := map[string]bool{}
	var quals []string
	for _, s := range q.StarQualifiers {
		if !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			quals = append(quals, s)
		}
	}
	q.StarQualifiers = quals
}

// expandStar is one star of the list: the columns of the queries it covers
// where they are known, and a star over the real tables where they are not.
func (q *QueryColumns) expandStar(item selectItem, sel *parsedSelect, inner map[string]*QueryColumns, opaque bool) {
	keep := func() {
		q.Star = true
		q.StarExcept = append(q.StarExcept, item.drop...)
	}
	if item.starQualifier != "" {
		if sub := inner[strings.ToLower(item.starQualifier)]; sub != nil {
			q.passThrough(sub, item.drop)
		} else {
			keep()
			q.StarQualifiers = append(q.StarQualifiers, item.starQualifier)
		}
		return
	}
	// A bare star covers every FROM entry, and an unreadable one would leave
	// a hole in the list nobody could point at: it stays what it was.
	if opaque || len(inner) == 0 {
		keep()
		q.StarBare = true
		return
	}
	for _, f := range sel.from {
		key := nonEmpty(f.Alias, f.Table)
		if sub := inner[strings.ToLower(key)]; sub != nil {
			q.passThrough(sub, item.drop)
			continue
		}
		keep()
		q.StarQualifiers = append(q.StarQualifiers, key)
	}
}

// StarCarries says a star of this query carries a column under its own name:
// there is a star, and no EXCLUDE, REPLACE or RENAME took the name out of it.
func (q *QueryColumns) StarCarries(column string) bool {
	if !q.Star {
		return false
	}
	for _, name := range q.StarExcept {
		if strings.EqualFold(name, column) {
			return false
		}
	}
	return true
}

// passThrough appends what a star over an inner query carries: its columns,
// with their sources said through its own FROM, and its own leftover star, said
// by the real tables it covers. drop is the names the star leaves out.
func (q *QueryColumns) passThrough(sub *QueryColumns, drop []string) {
	for _, col := range sub.Columns {
		if containsFold(drop, col.Name) {
			continue
		}
		c := col
		c.Sources = nil
		for _, s := range col.Sources {
			c.Sources = append(c.Sources, sub.unalias(s))
		}
		q.Columns = append(q.Columns, c)
	}
	if !sub.Star {
		return
	}
	q.Star = true
	q.StarExcept = append(append(q.StarExcept, drop...), sub.StarExcept...)
	if sub.StarBare {
		if len(sub.From) == 0 {
			q.StarBare = true
		}
		for _, f := range sub.From {
			q.StarQualifiers = append(q.StarQualifiers, f.Table)
		}
	}
	for _, qual := range sub.StarQualifiers {
		q.StarQualifiers = append(q.StarQualifiers, sub.unalias(ColumnRef{Qualifier: qual}).Qualifier)
	}
}

// withoutSessionPreamble drops the statements that only set up the session —
// `ALTER SESSION`, `USE DATABASE`, `SET`, `CALL` — when one statement is left
// after them.
//
// A CALL is there because Snowflake recipes use one to fill a session
// variable, `CALL latest_partition(…) ->> SET p = (SELECT … FROM $1)`, which
// the query then filters on. What a procedure does besides is not the query's
// output either way: the statement left is still the one that writes it.
//
// A Snowflake recipe in DSS routinely opens with those, each followed by
// `-- DKU_END_STATEMENT`. Read as one text, the WITH no longer stood at the
// head of it, so its CTEs were never found: the final `SELECT * FROM joined`
// came out as a star over a real table called `joined`, and every input
// declaring the column was offered as its origin. Anything more than a
// preamble — a temporary table, a second query — is left as it was, since
// which statement feeds the output is then a question this does not answer.
func withoutSessionPreamble(sql string) string {
	parts := splitTopLevel(sql, ';')
	var kept []string
	sets := map[string]string{}
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		lower := strings.ToLower(p)
		if hasWordPrefix(lower, "set") {
			if m := setLiteral.FindStringSubmatch(p); m != nil {
				sets[strings.ToLower(m[1])] = strings.ReplaceAll(m[2], "''", "'")
			}
			continue
		}
		if hasWordPrefix(lower, "use") || hasWordPrefix(lower, "call") ||
			hasWordPrefix(lower, "alter") && hasWordPrefix(strings.TrimSpace(lower[len("alter"):]), "session") {
			continue
		}
		kept = append(kept, p)
	}
	if len(parts) < 2 || len(kept) != 1 {
		return sql
	}
	return withIdentifiers(kept[0], sets)
}

// setLiteral is `SET name = 'text'`: a session variable given a string the
// script spells out, which is the only kind whose value can be read here.
var setLiteral = regexp.MustCompile(`(?is)^set\s+([a-z_][a-z0-9_]*)\s*=\s*'((?:[^']|'')*)'\s*$`)

// identifierCall is Snowflake's `IDENTIFIER($name)` or `IDENTIFIER('text')`,
// a table named by a string.
var identifierCall = regexp.MustCompile(`(?i)\bidentifier\s*\(\s*(?:\$([a-z_][a-z0-9_]*)|'((?:[^']|'')*)')\s*\)`)

// withIdentifiers writes out the tables a query names through IDENTIFIER().
//
// `SET t = 'DB.SCHEMA.CLIENTS'` and then `FROM IDENTIFIER($t)` is how a
// Snowflake recipe picks its table at run time, and the name is in the script
// all along. Left as it was, the FROM named a table called
// `IDENTIFIER($t)`, which no dataset is. A variable the script does not set
// to a string is left alone: its value is not in the text.
func withIdentifiers(stmt string, sets map[string]string) string {
	return identifierCall.ReplaceAllStringFunc(stmt, func(call string) string {
		m := identifierCall.FindStringSubmatch(call)
		if m[1] == "" {
			return strings.ReplaceAll(m[2], "''", "'")
		}
		if v, ok := sets[strings.ToLower(m[1])]; ok {
			return v
		}
		return call
	})
}

// mergeBranches reads every branch of a set operation and folds them into one
// answer.
//
// By position, because that is what SQL says a UNION is: the name comes from the
// first branch that gives one — which is also the name the result carries — and
// the sources are everything every branch reads into that position. A column of
// a UNION really does come from two places, and the trail should show both.
//
// A branch that could not be read is said rather than dropped: what comes back
// is the lineage of the branches that *were* read, carrying the reason the
// others were not.
func mergeBranches(ctes map[string]string, branches []string, depth int, memo queryMemo) *QueryColumns {
	out := &QueryColumns{}
	var unread []string
	for _, branch := range branches {
		sub := memo.read(carryCTEs(ctes, branch), depth+1)
		if !sub.Parsed {
			unread = append(unread, sub.Reason)
			continue
		}
		out.Parsed = true
		out.Star = out.Star || sub.Star
		out.StarBare = out.StarBare || sub.StarBare
		out.StarQualifiers = append(out.StarQualifiers, sub.StarQualifiers...)
		out.StarExcept = append(out.StarExcept, sub.StarExcept...)
		out.From = append(out.From, sub.From...)
		for i, col := range sub.Columns {
			if i == len(out.Columns) {
				out.Columns = append(out.Columns, ColumnOrigin{Name: col.Name, Expr: col.Expr})
			}
			if out.Columns[i].Name == "" {
				out.Columns[i].Name = col.Name
			}
			// Through the branch's own FROM on the way out: a branch reading
			// one table says where its columns come from even when it did not
			// qualify them, and a merged list of bare names would leave the
			// caller to guess which branch each came from.
			for _, src := range col.Sources {
				out.Columns[i].Sources = append(out.Columns[i].Sources, sub.unalias(src))
			}
			out.Columns[i].Derived = out.Columns[i].Derived || col.Derived
			out.Columns[i].Kind = nonEmpty(out.Columns[i].Kind, col.Kind)
			out.Columns[i].Inner = nonEmpty(out.Columns[i].Inner, col.Inner)
			out.Columns[i].Unread = nonEmpty(out.Columns[i].Unread, col.Unread)
		}
	}
	for i := range out.Columns {
		out.Columns[i].Sources = dedupeRefs(out.Columns[i].Sources)
	}
	out.From = dedupeFrom(out.From)
	if len(unread) > 0 {
		out.Reason = "une branche de l'union n'a pas pu être lue : " + strings.Join(unread, " ; ")
	}
	if !out.Parsed && out.Reason == "" {
		out.Reason = "aucune branche lisible dans cette union"
	}
	return out
}

// resolve rewrites every source that points at a CTE or a subquery into whatever
// that query read, so the trail comes out naming real columns of real tables.
func (q *QueryColumns) resolve(inner map[string]*QueryColumns) {
	// A single inner source is the one case where an unqualified name has only
	// one place it can have come from. That is not a guess: there is nowhere
	// else for it to be.
	var only *QueryColumns
	distinct := map[*QueryColumns]bool{}
	for _, sub := range inner {
		distinct[sub] = true
	}
	if len(distinct) == 1 {
		for sub := range distinct {
			only = sub
		}
	}

	for i := range q.Columns {
		var resolved []ColumnRef
		col := &q.Columns[i]
		outer := *col
		for _, src := range outer.Sources {
			sub := inner[strings.ToLower(src.Qualifier)]
			if sub == nil && src.Qualifier == "" {
				sub = only
			}
			if sub == nil {
				resolved = append(resolved, src)
				continue
			}
			found := false
			for _, got := range sub.Columns {
				if got.Name != "" && strings.EqualFold(got.Name, src.Column) {
					// Through the inner query's own FROM on the way out. Its
					// sources are qualified by *its* aliases — `h`, `b`, `r` —
					// and those name nothing in this scope. Carrying them
					// outward unchanged is how a trail ends up reporting that a
					// column comes from a table called "h".
					for _, s := range got.Sources {
						resolved = append(resolved, sub.unalias(s))
					}
					if got.Derived {
						col.Derived = true
						// What computed the column is the inner query's
						// expression, and an outer one that only recopies it
						// (`SELECT total AS ca FROM base`) has nothing to say
						// about the computation. One that wraps it as well
						// keeps its own and says what was inside.
						if outer.Derived {
							col.Inner = nonEmpty(col.Inner, got.Expr)
						} else {
							col.Expr, col.Kind = got.Expr, got.Kind
							col.Inner = got.Inner
						}
					}
					col.Unread = nonEmpty(col.Unread, got.Unread)
					found = true
					break
				}
			}
			if found {
				continue
			}
			// Not in its output list. If that list was a star the name it was
			// asked for is the name it read; otherwise the source is kept as it
			// was, which is the honest thing to report about a column the inner
			// query does not appear to produce.
			if sub.Star {
				// Through the same translation as a named column: a star passes
				// the name through, and the table it passed it through from is
				// exactly what the trail is after.
				resolved = append(resolved, sub.unalias(ColumnRef{Column: src.Column}))
			} else {
				resolved = append(resolved, src)
			}
		}
		col.Sources = dedupeRefs(resolved)
	}
}

// unalias replaces a source's qualifier with the table that alias stood for in
// this query, so the reference means something to whoever reads it next.
func (q *QueryColumns) unalias(ref ColumnRef) ColumnRef {
	if ref.Qualifier == "" {
		// Unqualified, and one table in play: naming it is not a guess, and it
		// is what keeps the trail going through the common case.
		if len(q.From) == 1 {
			ref.Qualifier = q.From[0].Table
		}
		return ref
	}
	for _, f := range q.From {
		if f.Alias != "" && strings.EqualFold(f.Alias, ref.Qualifier) {
			ref.Qualifier = f.Table
			return ref
		}
		if strings.EqualFold(f.Table, ref.Qualifier) {
			return ref
		}
	}
	// An alias this query does not have: it came from further in and cannot be
	// resolved here. Left as it is, so that what reads it can say so.
	return ref
}

// insertTargets reads the column list of an INSERT INTO and hands back the query
// that feeds it.
//
// Only the one shape, and only when it is the whole statement: anything else —
// an INSERT with no column list, a script of several statements — is left to be
// read as it was, because renaming columns by position out of a statement this
// did not fully understand is the kind of guess that gets believed.
func insertTargets(sql string) (names []string, rest string, ok bool) {
	trimmed := strings.TrimSpace(sql)
	if !hasWordPrefix(strings.ToLower(trimmed), "insert") {
		return nil, "", false
	}
	open := strings.Index(trimmed, "(")
	if open < 0 {
		return nil, "", false
	}
	end := matchParen(trimmed[open:])
	if end < 0 {
		return nil, "", false
	}
	list := trimmed[open+1 : open+end]
	after := strings.TrimSpace(trimmed[open+end+1:])
	lower := strings.ToLower(after)
	if !hasWordPrefix(lower, "select") && !hasWordPrefix(lower, "with") && !strings.HasPrefix(after, "(") {
		return nil, "", false
	}
	for _, raw := range splitTopLevel(list, ',') {
		name := unquoteIdent(strings.TrimSpace(raw))
		if name == "" || !isBareIdent(name) && !strings.HasPrefix(strings.TrimSpace(raw), "\"") {
			return nil, "", false
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil, "", false
	}
	return names, after, true
}

// carryCTEs puts the WITH block back in front of a CTE's body, so that a CTE
// reading another CTE can be read the same way.
func carryCTEs(ctes map[string]string, body string) string {
	if len(ctes) == 0 {
		return body
	}
	// In a fixed order, so that the same query is the same text — which is
	// what the memo knows it by.
	names := make([]string, 0, len(ctes))
	for name := range ctes {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("WITH ")
	for i, name := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(name)
		b.WriteString(" AS (")
		b.WriteString(ctes[name])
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
	// drop and extra are a star's modifiers: the names it no longer carries
	// as they are, and the columns its REPLACE and RENAME give in their place.
	drop  []string
	extra []ColumnOrigin
}

type parsedSelect struct {
	items []selectItem
	from  []fromItem
}

// fromItem is one entry of a FROM: a table, or a subquery written in place with
// the text of the query it holds.
type fromItem struct {
	FromRef
	sub string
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
	if star, ok := readStar(item); ok {
		return star
	}
	expr, alias := splitAlias(item)
	expr = strings.TrimSpace(expr)

	if strings.HasSuffix(expr, "*") {
		qualifier := strings.TrimSuffix(expr, "*")
		qualifier = strings.TrimSuffix(strings.TrimSpace(qualifier), ".")
		return selectItem{star: true, starQualifier: unquoteIdent(strings.TrimSpace(qualifier))}
	}

	// A plain column reference, qualified or not: the one case that is a rename
	// rather than a computation. A keyword that parses as one — CURRENT_DATE,
	// TRUE — is not a column, and calling it one would put a source on a trail
	// that reads nothing.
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

	// Anything else: a computation. Every name it reads that is not a function,
	// a keyword or a type is a column it depends on — which is a reading of the
	// expression's words and not of the database, and is why the result is
	// marked derived rather than presented as a rename.
	scan := scanExpression(expr)
	var refs []ColumnRef
	for _, r := range scan.refs {
		refs = append(refs, r.ColumnRef)
	}
	origin := ColumnOrigin{
		Name:    alias,
		Derived: true,
		Expr:    strings.Join(strings.Fields(expr), " "),
		Kind:    exprKind(expr, scan),
	}
	// A query written inside the expression has columns of its own. Its output
	// is one value, and the columns that value reads are read as the CTE's would
	// be — through the subquery's own tables.
	for _, sub := range scan.subs {
		q := readQuery(sub.text, maxNesting-3, nil)
		switch {
		case !q.Parsed || len(q.Columns) != 1 || q.Star:
			origin.Unread = "sous-requête dans l'expression, non suivie : (" + shorten(sub.text) + ")"
		default:
			for _, src := range q.Columns[0].Sources {
				refs = append(refs, q.unalias(src))
			}
			if len(q.Columns[0].Sources) == 0 {
				origin.Unread = "sous-requête dans l'expression qui ne lit aucune colonne : (" + shorten(sub.text) + ")"
			}
			origin.Unread = nonEmpty(origin.Unread, q.Columns[0].Unread)
		}
	}
	// An expression with no alias has a name only the engine knows. Reported as
	// unnamed rather than invented.
	origin.Sources = dedupeRefs(refs)
	return selectItem{origin: origin}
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

// readStar reads a star, with what Snowflake lets follow it: `* EXCLUDE (a,
// b)`, `* REPLACE (expr AS a)`, `* RENAME (a AS b)`. Read as an expression, `* REPLACE (CURRENT_TIMESTAMP() AS
// built_at)` came out as one computed column, and every other column of the
// table stopped there. `* ILIKE 'pattern'` keeps a star: which names the
// pattern lets through is the schema's to say.
func readStar(item string) (selectItem, bool) {
	s := strings.TrimSpace(item)
	at := strings.IndexByte(s, '*')
	if at < 0 {
		return selectItem{}, false
	}
	head := strings.TrimSpace(s[:at])
	if head != "" && (!strings.HasSuffix(head, ".") || strings.ContainsAny(head, " ()'")) {
		return selectItem{}, false
	}
	out := selectItem{star: true, starQualifier: unquoteIdent(strings.TrimSuffix(head, "."))}
	rest := strings.TrimSpace(s[at+1:])
	for rest != "" {
		word := strings.ToLower(leadingWord(rest))
		if word == "" {
			return selectItem{}, false
		}
		rest = strings.TrimSpace(rest[len(word):])
		var args []string
		if strings.HasPrefix(rest, "(") {
			end := matchParen(rest)
			if end < 0 {
				return selectItem{}, false
			}
			args = splitTopLevel(rest[1:end], ',')
			rest = strings.TrimSpace(rest[end+1:])
		} else if word == "ilike" || word == "like" {
			end := strings.IndexByte(rest[min(1, len(rest)):], '\'')
			if !strings.HasPrefix(rest, "'") || end < 0 {
				return selectItem{}, false
			}
			rest = strings.TrimSpace(rest[end+2:])
			continue
		} else {
			// One name, or for RENAME one `a AS b`, without brackets.
			n := len(leadingWord(rest))
			if word == "rename" {
				if fields := strings.Fields(rest); len(fields) >= 3 && strings.EqualFold(fields[1], "as") {
					n = strings.Index(rest, fields[2]) + len(fields[2])
				}
			}
			args = []string{rest[:n]}
			rest = strings.TrimSpace(rest[n:])
		}
		for _, arg := range args {
			arg = strings.TrimSpace(arg)
			switch word {
			case "exclude":
				out.drop = append(out.drop, unquoteIdent(arg))
			case "replace", "rename":
				expr, alias := splitAlias(arg)
				if alias == "" {
					return selectItem{}, false
				}
				out.extra = append(out.extra, readItem(arg).origin)
				out.drop = append(out.drop, alias)
				if word == "rename" {
					out.drop = append(out.drop, unquoteIdent(strings.TrimSpace(expr)))
				}
			default:
				return selectItem{}, false
			}
		}
	}
	return out, true
}

// leadingWord is the identifier a text starts with, or nothing.
func leadingWord(s string) string {
	i := 0
	for i < len(s) && (isIdentByte(s[i]) || s[i] == '"') {
		i++
	}
	return s[:i]
}

func containsFold(list []string, want string) bool {
	for _, got := range list {
		if strings.EqualFold(got, want) {
			return true
		}
	}
	return false
}

// plainRef reads `col`, `"col"`, `t.col` or `"t"."col"` and nothing else.
func plainRef(expr string) (ColumnRef, bool) {
	parts := splitQualified(expr)
	if parts == nil {
		return ColumnRef{}, false
	}
	// `1 AS un` is a number, not a column called 1: no unquoted name starts
	// with a digit.
	if t := strings.TrimSpace(expr); t != "" && t[0] >= '0' && t[0] <= '9' {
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
func readFrom(part string) []fromItem {
	end := len(part)
	for _, stop := range []string{"where", "group by", "having", "order by", "limit", "window", "qualify", "union", "fetch"} {
		if at := firstTopLevel(part, stop); at >= 0 && at < end {
			end = at
		}
	}
	part = part[:end]

	var out []fromItem
	// Split on commas and on every flavour of JOIN. What joins to what does not
	// matter here: the question is only which tables are in play.
	for _, piece := range splitJoins(part) {
		for _, one := range splitTopLevel(piece, ',') {
			if ref, ok := readFromItem(one); ok {
				out = append(out, ref)
			}
		}
	}
	return out
}

func readFromItem(one string) (fromItem, bool) {
	s := strings.TrimSpace(one)
	if s == "" {
		return fromItem{}, false
	}
	// A subquery written in place. Its body is kept so the caller can read it
	// the same way it reads a CTE, and its alias is how the outer query names
	// the columns that come out of it.
	if strings.HasPrefix(s, "(") {
		end := matchParen(s)
		if end < 0 {
			return fromItem{}, false
		}
		item := fromItem{sub: s[1:end]}
		rest := splitTopLevelFields(strings.TrimSpace(s[end+1:]))
		switch {
		case len(rest) >= 2 && strings.EqualFold(rest[0], "as"):
			item.Alias = unquoteIdent(rest[1])
		case len(rest) >= 1 && isBareIdent(rest[0]):
			item.Alias = unquoteIdent(rest[0])
		}
		return item, true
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
		return fromItem{}, false
	}
	ref := fromItem{FromRef: FromRef{Table: lastSegment(fields[0])}}
	if len(fields) >= 3 && strings.EqualFold(fields[1], "as") {
		ref.Alias = unquoteIdent(fields[2])
	} else if len(fields) >= 2 && isBareIdent(fields[1]) && !isKeyword(fields[1]) {
		ref.Alias = unquoteIdent(fields[1])
	}
	if ref.Table == "" {
		return fromItem{}, false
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
