package dss

// Columns a query names that the tables it reads do not have.
//
// This rests on the scope (scope.go), which already follows a column from an
// input's schema through CTEs and subqueries, and it keeps its rule: only what
// could be read is judged. A SELECT whose FROM holds anything the scope could
// not follow — a table that is not an input, a table function, a PIVOT, a
// star over an unknown table — is not checked at all, because a column missing
// from a list that is itself incomplete is not a finding. And a word is
// reported only when it can be nothing else: not a function, a type, a keyword
// of the language, an alias the query gives, or a path into a variant.

import (
	"fmt"
	"strings"
)

// notColumns are the words that sit where a column could, and are not one:
// the parts of a date, the values SQL gives without a table, the type names
// that can follow a cast without `::`.
var notColumns = wordSet(`
and or not in is like ilike rlike regexp similar between exists any all some
case when then else end over partition by order group having where qualify
filter within distinct on using as asc desc nulls first last rows range groups
unbounded preceding following current row ignore respect except exclude rename
replace limit offset fetch next only top with recursive union intersect minus
null true false default escape collate to for from both leading trailing
interval date time timestamp timestamp_ntz timestamp_ltz timestamp_tz at zone
year quarter month week day hour minute second millisecond microsecond nanosecond
dayofweek dayofyear dow doy epoch epoch_second epoch_millisecond yy yyyy mm dd hh mi ss
current_date current_time current_timestamp current_user current_role current_database
current_schema current_warehouse localtime localtimestamp sysdate systimestamp
array object map struct variant cast
`)

// blocksWeCannotFollow are what a FROM may hold that adds, removes or renames
// columns in a way the scope does not read.
var blocksWeCannotFollow = wordSet("pivot unpivot match_recognize tablesample sample changes before lateral flatten table unnest window")

// lintColumns checks the column names of every query in the text against the
// inputs' schemas.
func lintColumns(o *lintOut, s string, inputs []InputSchema) {
	if len(inputs) == 0 {
		return
	}
	clean, mask := maskSQL(s)
	r := &resolver{clean: clean, mask: mask, inputs: inputs, caret: -1}
	for _, st := range r.statements() {
		if r.startsQuery(st) {
			r.checkQuery(o, st, nil, scopeKnown{}, 0)
		}
	}
}

// statements cuts the text on the semicolons that are not inside brackets.
func (r *resolver) statements() []span {
	var out []span
	depth, start := 0, 0
	for i := 0; i < len(r.mask); i++ {
		switch r.mask[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				out = append(out, span{start, i})
				start = i + 1
			}
		}
	}
	return append(out, span{start, len(r.mask)})
}

// scopeKnown is what a nested query may reach in the one around it, and
// whether that is all of it.
type scopeKnown struct {
	rels []*relation
	ok   bool
}

func (r *resolver) checkQuery(o *lintOut, body span, env *cteNode, outer scopeKnown, depth int) {
	if depth > maxScopeDepth {
		return
	}
	sh := r.shapeOf(body)
	for _, d := range sh.ctes {
		node := &cteNode{name: d.name, cols: d.cols, body: d.body, up: env, recursive: sh.recursive}
		inner := env
		if sh.recursive {
			inner = node
		}
		r.checkQuery(o, d.body, inner, scopeKnown{}, depth+1)
		env = node
	}
	for _, b := range sh.branches {
		if b.paren != nil {
			r.checkQuery(o, *b.paren, env, outer, depth+1)
			continue
		}
		if b.hasSelect {
			r.checkBranch(o, b, env, outer, depth)
		}
	}
}

func (r *resolver) checkBranch(o *lintOut, b branch, env *cteNode, outer scopeKnown, depth int) {
	rels := r.relationsOf(b, env, 0)
	ok := len(rels) > 0 || len(outer.rels) > 0
	for _, rel := range rels {
		if len(rel.notes) > 0 || len(rel.cols) == 0 || rel.kind == "unknown" {
			ok = false
		}
	}
	ok = ok && (len(outer.rels) == 0 || outer.ok)
	ref := r.relRefs(b)
	for _, rf := range ref {
		if rf.sub != nil {
			r.checkQuery(o, *rf.sub, env, scopeKnown{}, depth+1)
		}
	}
	if b.from.s >= 0 {
		for _, t := range r.tokens(b.from) {
			if t.kind == 'w' && blocksWeCannotFollow[strings.ToLower(r.mask[t.s:t.e])] {
				ok = false
			}
		}
		if rest := r.tokens(span{b.from.e, b.e}); len(rest) > 0 {
			for _, t := range rest {
				if r.is(t, "window") {
					ok = false
				}
			}
		}
	}
	scope := &columnScope{r: r, o: o, env: env, depth: depth, rels: append(append([]*relation{}, rels...), outer.rels...), known: ok,
		aliases: map[string]bool{}}
	for _, raw := range splitTopLevel(r.clean[b.items.s:b.items.e], ',') {
		if _, alias := splitAlias(raw); alias != "" {
			scope.aliases[strings.ToLower(alias)] = true
		}
	}

	scope.scan(b.items)
	if b.from.s >= 0 {
		// The conditions of the joins are in the FROM, among the table names.
		toks := r.tokens(b.from)
		for k, t := range toks {
			if !r.is(t, "on") {
				continue
			}
			end := b.from.e
			for _, n := range toks[k+1:] {
				if n.kind == ',' || (n.kind == 'w' && joinStarts[strings.ToLower(r.mask[n.s:n.e])]) {
					end = n.s
					break
				}
			}
			scope.scan(span{t.e, end})
		}
		scope.scan(span{b.from.e, b.e})
	}
}

var joinStarts = wordSet("join left right inner outer full cross natural lateral")

type columnScope struct {
	r       *resolver
	o       *lintOut
	env     *cteNode
	depth   int
	rels    []*relation
	known   bool
	aliases map[string]bool
}

// scan reads the words of a span of the text for column names. A query in
// brackets is checked as a query of its own, with this one's tables in reach.
func (c *columnScope) scan(sp span) {
	m, clean := c.r.mask, c.r.clean
	for i := sp.s; i < sp.e && i < len(m); {
		ch := m[i]
		switch {
		case ch == '\'':
			// A string: its content is blanked to x, so the next quote is its end.
			j := strings.IndexByte(m[i+1:], '\'')
			if j < 0 {
				return
			}
			i += j + 2
		case ch == '(':
			end := c.r.closeOf(i, sp.e)
			if inner := (span{i + 1, end}); c.r.startsQuery(inner) {
				c.r.checkQuery(c.o, inner, c.env, scopeKnown{rels: c.rels, ok: c.known}, c.depth+1)
				i = end + 1
			} else {
				i++
			}
		case ch == '"' || isIdentByte(ch) || ch >= 0x80:
			start := i
			var segs []span
			for {
				segStart := i
				if m[i] == '"' {
					j := strings.IndexByte(m[i+1:], '"')
					if j < 0 {
						return
					}
					i += j + 2
				} else {
					for i < sp.e && (isIdentByte(m[i]) || m[i] == '{' || m[i] == '}' || m[i] >= 0x80) {
						i++
					}
				}
				segs = append(segs, span{segStart, i})
				if i+1 < sp.e && m[i] == '.' && (m[i+1] == '"' || isIdentByte(m[i+1]) || m[i+1] == '*' || m[i+1] >= 0x80) {
					i++
					if m[i] == '*' {
						i++
						segs = nil
						break
					}
					continue
				}
				break
			}
			if segs != nil {
				c.word(clean, m, start, i, segs, sp)
			}
		default:
			i++
		}
	}
}

// word judges one name, written as a chain of segments.
func (c *columnScope) word(clean, m string, start, end int, segs []span, sp span) {
	if !c.known {
		return
	}
	first := clean[segs[0].s:segs[0].e]
	if first[0] >= '0' && first[0] <= '9' {
		return
	}
	for _, sg := range segs {
		if strings.ContainsAny(clean[sg.s:sg.e], "${}") {
			return
		}
	}
	// What is around it says it is not a column: a call, a named argument, an
	// index, the type after `::`, the path after `:`, the name after AS.
	after := nextSignificant(m, end, sp.e)
	if after == '(' || after == '[' || strings.HasPrefix(strings.TrimLeft(m[end:sp.e], " \t\n\r"), "=>") {
		return
	}
	before := previousSignificant(m, start, sp.s)
	if before == ':' || before == '.' {
		return
	}
	if w := previousWord(m, start, sp.s); w == "as" || w == "over" || w == "interval" {
		return
	}

	var name string
	var q *relation
	var qual string
	switch {
	case len(segs) == 1:
		name = unquoteIdent(first)
	default:
		qual = unquoteIdent(first)
		for _, rel := range c.rels {
			if rel.answersTo(qual) {
				q = rel
				break
			}
		}
		if q == nil {
			return // a schema, a struct, a function's namespace: not judged
		}
		name = unquoteIdent(clean[segs[1].s:segs[1].e])
	}

	if q != nil {
		if q.find(name) != nil {
			return
		}
	} else {
		if c.aliases[strings.ToLower(name)] {
			return
		}
		for _, rel := range c.rels {
			if rel.find(name) != nil {
				return
			}
		}
		if notColumns[strings.ToLower(name)] {
			return
		}
	}

	cols := c.rels
	if q != nil {
		cols = []*relation{q}
	}
	msg := fmt.Sprintf("« %s » n'est pas une colonne de %s.", name, describeRels(cols))
	if q == nil && len(cols) > 1 {
		msg = fmt.Sprintf("« %s » n'est une colonne d'aucune des tables lues ici (%s).", name, describeRels(cols))
	}
	if near := nearestColumn(name, cols); near != "" {
		msg += fmt.Sprintf(" Peut-être « %s » ?", near)
	}
	// The mark is on the column's own name, not on its qualifier.
	at, to := start, end
	if len(segs) > 1 {
		at, to = segs[1].s, segs[1].e
	}
	c.o.add("unknown-column", "warn", msg, lintTok{at: at}, lintTok{end: to})
}

func describeRels(rels []*relation) string {
	var names []string
	seen := map[string]bool{}
	for _, rel := range rels {
		n := rel.label
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	return strings.Join(names, ", ")
}

// nearestColumn is the column a name is most likely a slip of: one or two
// letters off, or the same letters in another case.
func nearestColumn(name string, rels []*relation) string {
	best, bestD := "", 3
	low := strings.ToLower(name)
	for _, rel := range rels {
		for _, col := range rel.cols {
			d := editDistance(low, strings.ToLower(col.Name))
			// Short names are one letter from everything.
			if d < bestD && d <= max(1, len([]rune(low))/4) {
				best, bestD = col.Name, d
			}
		}
	}
	return best
}

func editDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	prev := make([]int, len(y)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(x); i++ {
		cur := make([]int, len(y)+1)
		cur[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(y)]
}

func nextSignificant(m string, at, limit int) byte {
	for ; at < limit && at < len(m); at++ {
		if m[at] != ' ' && m[at] != '\t' && m[at] != '\n' && m[at] != '\r' {
			return m[at]
		}
	}
	return 0
}

func previousSignificant(m string, at, floor int) byte {
	for at--; at >= floor && at >= 0; at-- {
		if m[at] != ' ' && m[at] != '\t' && m[at] != '\n' && m[at] != '\r' {
			return m[at]
		}
	}
	return 0
}

// previousWord is the word that ends right before at, lower-cased.
func previousWord(m string, at, floor int) string {
	end := at
	for end > floor && (m[end-1] == ' ' || m[end-1] == '\t' || m[end-1] == '\n' || m[end-1] == '\r') {
		end--
	}
	start := end
	for start > floor && isIdentByte(m[start-1]) {
		start--
	}
	return strings.ToLower(m[start:end])
}
