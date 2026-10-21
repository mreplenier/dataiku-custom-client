package dss

// What a query can name at the caret: the tables, the CTEs, the columns.
//
// The editor's completion used to offer every column of every input wherever
// the caret was. With a FROM already written that is noise, and with a WITH in
// front of it it is wrong: the final SELECT reads `base`, whose columns are
// whatever `base` selects, not the columns of the table `base` reads. So the
// scope is worked out from the text — which relations the enclosing SELECT
// reads, and for a CTE or a subquery what its own SELECT puts out, followed
// down to the inputs' declared schemas.
//
// Like sqlcols.go this reads the shape of a query and gives up on the rest, and
// the same rule holds: what could not be read is said (Notes), never filled in
// with a guess. A column list that stops at an expression without an alias, a
// `*` over a table that is not an input, a FROM this does not understand — each
// leaves a note beside the list, because a completion that silently omits the
// column someone is looking for is the kind of answer that gets trusted.
//
// Everything works on positions in one text, comments blanked, so the span of a
// CTE's body and the span of the caret's SELECT are comparable.

import (
	"fmt"
	"strings"
)

// ScopeAsk is a question about the caret: the text as it is being typed, not as
// DSS holds it.
type ScopeAsk struct {
	Text string
	// Caret is a UTF-16 offset, which is what the browser's selectionStart is.
	Caret int
	// Ask is "columns" or "tables" when the person said which (`:` or `::`, or a
	// keyword that takes one); empty leaves it to the clause the caret is in.
	Ask string
	// SQL says the text is a query. Python and R get every input and no CTE.
	SQL    bool
	Inputs []InputSchema
}

// Scope is what can be completed at the caret.
type Scope struct {
	// Want is what the caret is asking for: "columns", "tables", "any" (the
	// text gives no clause to decide by), or "none" (an alias is being typed,
	// where neither is meant).
	Want string `json:"want"`

	// Open says the enclosing SELECT has no FROM yet, so the columns are those
	// of everything in reach rather than of what it reads.
	Open bool `json:"open,omitempty"`

	Tables    []ScopeTable    `json:"tables,omitempty"`
	Relations []ScopeRelation `json:"relations,omitempty"`
	// Aliases are the names the FROM gives what it reads, offered with the
	// tables when they are asked for by `::`.
	Aliases []ScopeAlias `json:"aliases,omitempty"`
	Notes   []string     `json:"notes,omitempty"`
}

// ScopeTable is something a FROM or a JOIN can name: an input, or a CTE
// declared above the caret.
type ScopeTable struct {
	// Kind is "input" or "cte".
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Dataset string `json:"dataset,omitempty"`
	// Table is set when the input's table name is readable: Name is then that.
	Table string `json:"table,omitempty"`
}

// ScopeRelation is one thing the query reads and the columns it hands over.
type ScopeRelation struct {
	// Label is how the list heads these columns: the dataset, the CTE, the
	// subquery, with the alias the FROM gives it.
	Label string `json:"label"`
	// Kind is "input", "cte" or "subquery".
	Kind    string `json:"kind"`
	Dataset string `json:"dataset,omitempty"`
	// Prefix is what a column must be written after, when several relations are
	// read and the name alone would not say which.
	Prefix  string        `json:"prefix,omitempty"`
	Columns []ScopeColumn `json:"columns"`
}

// ScopeAlias is a name a FROM gives to a table or a subquery.
type ScopeAlias struct {
	// Name is as it is written in the FROM, quotes included.
	Name string `json:"name"`
	// Label says what it stands for: the dataset, the CTE, the subquery.
	Label string `json:"label"`
	// Target is the real name behind the alias: the table, the CTE.
	Target string `json:"target,omitempty"`
}

// ScopeColumn is one column in scope. Type and Comment are carried through
// every hop that only renames the column; a column computed on the way is
// marked, and says what it reads.
type ScopeColumn struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Comment string `json:"comment,omitempty"`
	Derived bool   `json:"derived,omitempty"`
	Via     string `json:"via,omitempty"`
}

// Recase writes the columns and the tables an input provides in the case
// asked for, as the completion offers them. A name in quotes keeps its case,
// since to the database `"Client"` and `client` are two names; a CTE or an
// alias is the person's own spelling and is left as they wrote it.
func (s *Scope) Recase(c KeywordCase) {
	if c != KeywordsUpper && c != KeywordsLower {
		return
	}
	one := func(name string) string {
		if strings.ContainsAny(name, "\"`[") {
			return name
		}
		if c == KeywordsUpper {
			return strings.ToUpper(name)
		}
		return strings.ToLower(name)
	}
	for i, t := range s.Tables {
		if t.Kind == "input" {
			s.Tables[i].Name = one(t.Name)
		}
	}
	for i := range s.Relations {
		for j, col := range s.Relations[i].Columns {
			s.Relations[i].Columns[j].Name = one(col.Name)
		}
	}
}

// ScopeAt answers what can be completed at the caret.
func ScopeAt(a ScopeAsk) *Scope {
	if !a.SQL {
		return plainScope(a)
	}
	pos := byteOffset(a.Text, a.Caret)
	clean, mask := maskSQL(a.Text)
	r := &resolver{clean: clean, mask: mask, inputs: a.Inputs, caret: pos}

	stmt := r.statementAt(pos)
	blocks := r.blocksAt(stmt, pos)

	// Walk from the outermost query in, carrying the CTEs each level declares.
	// `visible` marks whether the level above can be read from the one below:
	// a subquery in a WHERE sees the outer FROM, a derived table or a CTE's
	// body does not.
	type level struct {
		br      branch
		env     *cteNode
		visible bool
	}
	var levels []level
	var env *cteNode
	for bi, blk := range blocks {
		sh := r.shapeOf(blk)
		inCTE := -1
		for k, d := range sh.ctes {
			if pos >= d.body.s && pos <= d.body.e {
				inCTE = k
			}
		}
		for k, d := range sh.ctes {
			node := &cteNode{name: d.name, cols: d.cols, body: d.body, up: env, recursive: sh.recursive}
			if inCTE >= 0 && k >= inCTE {
				// The CTE the caret is in sees the ones above it, and itself
				// only when the WITH is recursive.
				if k == inCTE && sh.recursive {
					env = node
				}
				break
			}
			env = node
		}
		br := sh.branchAt(pos)
		correlated := false
		if bi+1 < len(blocks) && inCTE < 0 {
			open := blocks[bi+1].s - 1
			correlated = !(br.from.s >= 0 && open >= br.from.s && open < br.from.e)
		}
		levels = append(levels, level{br: br, env: env, visible: correlated})
	}
	inner := levels[len(levels)-1]

	scope := &Scope{}
	clause := r.clauseAt(inner.br, pos)
	switch {
	case a.Ask == "columns" || a.Ask == "tables":
		scope.Want = a.Ask
	case !inner.br.hasSelect:
		scope.Want = "any"
	case clause == "table":
		scope.Want = "tables"
	case clause == "after":
		scope.Want = "none"
	case clause == "pre":
		scope.Want = "any"
	default:
		scope.Want = "columns"
	}
	qualifier := qualifierAt(clean, pos)
	if scope.Want == "tables" && qualifier != "" {
		scope.Want = "none"
	}
	if scope.Want == "none" {
		return scope
	}

	if scope.Want == "tables" || scope.Want == "any" {
		scope.Tables = r.tablesIn(inner.env)
	}

	// The relations the caret can read, innermost first.
	var rels []*relation
	noFrom, joined := false, false
	for i := len(levels) - 1; i >= 0; i-- {
		lv := levels[i]
		if i < len(levels)-1 && !lv.visible {
			break
		}
		if lv.br.from.s >= 0 && lv.br.hasSelect {
			own := r.relationsOf(lv.br, lv.env, 0)
			joined = joined || len(own) > 1
			rels = append(rels, own...)
		} else if i == len(levels)-1 {
			noFrom = true
		}
	}
	if noFrom && len(rels) == 0 {
		scope.Open = true
		rels = r.reach(inner.env)
	}
	if scope.Want == "tables" {
		// Only the names the FROM gave: what it reads is not asked about here.
		for _, rel := range rels {
			if rel.alias != "" {
				scope.Aliases = append(scope.Aliases, ScopeAlias{Name: rel.written, Label: rel.label, Target: rel.target})
			}
		}
		return scope
	}
	if scope.Open && scope.Want == "columns" {
		scope.Notes = append(scope.Notes, "Pas de FROM ici : les colonnes de toutes les entrées et CTE à portée.")
	}

	if qualifier != "" {
		var named []*relation
		for _, rel := range rels {
			if rel.answersTo(qualifier) {
				named = append(named, rel)
			}
		}
		if len(named) > 0 {
			rels = named
		} else {
			scope.Notes = append(scope.Notes, fmt.Sprintf("« %s » n'est ni un alias ni une table de cette requête : toutes les colonnes à portée.", qualifier))
		}
	}

	// Qualified only once a FROM joins several relations: a correlated
	// subquery reading one table resolves a bare name to its own, so the outer
	// FROM alone gives no reason to prefix.
	qualify := joined && len(rels) > 1 && !scope.Open && qualifier == ""
	for _, rel := range rels {
		out := ScopeRelation{Label: rel.label, Kind: rel.kind, Dataset: rel.dataset, Columns: rel.cols}
		if qualify {
			out.Prefix = rel.written
		}
		scope.Notes = append(scope.Notes, rel.notes...)
		if len(rel.cols) > 0 {
			scope.Relations = append(scope.Relations, out)
		}
	}
	scope.Notes = uniqueStrings(scope.Notes)
	return scope
}

// plainScope is the answer for code that is not a query: every input's columns
// and tables, as before there was a scope to work out.
func plainScope(a ScopeAsk) *Scope {
	s := &Scope{Want: "any"}
	if a.Ask == "columns" || a.Ask == "tables" {
		s.Want = a.Ask
	}
	for _, in := range a.Inputs {
		name, table := in.Dataset, in.Table
		if table != "" {
			name = table
		}
		s.Tables = append(s.Tables, ScopeTable{Kind: "input", Name: name, Dataset: in.Dataset, Table: table})
		cols := make([]ScopeColumn, 0, len(in.Columns))
		for _, c := range in.Columns {
			cols = append(cols, ScopeColumn{Name: c.Name, Type: c.Type, Comment: c.Comment})
		}
		if len(cols) > 0 {
			s.Relations = append(s.Relations, ScopeRelation{Label: in.Dataset, Kind: "input", Dataset: in.Dataset, Columns: cols})
		}
	}
	if s.Want == "tables" {
		s.Relations = nil
	}
	if s.Want == "columns" {
		s.Tables = nil
	}
	return s
}

// ---- reading the text ----

type span struct{ s, e int }

// resolver reads one text. clean has the comments blanked; mask has the
// contents of strings and quoted names blanked as well, so that what looks like
// syntax in it is syntax — and both are the length of the original, so a
// position in one is a position in the other.
type resolver struct {
	clean, mask string
	inputs      []InputSchema
	// caret is the byte offset being completed: the table name under it is
	// being typed, not read, and would only be reported as unknown.
	caret int
}

// maskSQL blanks what is not code, keeping every offset where it was.
func maskSQL(text string) (clean, mask string) {
	c := []byte(text)
	m := []byte(text)
	blank := func(b []byte, from, to int, with byte) {
		for k := from; k < to; k++ {
			if b[k] != '\n' {
				b[k] = with
			}
		}
	}
	for i := 0; i < len(text); {
		switch {
		case text[i] == '\'' || text[i] == '"':
			q := text[i]
			fill := byte('x')
			if q == '"' {
				fill = '_'
			}
			j := i + 1
			for j < len(text) {
				if text[j] == q {
					if j+1 < len(text) && text[j+1] == q {
						j += 2
						continue
					}
					break
				}
				j++
			}
			blank(m, i+1, j, fill)
			i = j + 1
		case strings.HasPrefix(text[i:], "--"):
			j := i
			for j < len(text) && text[j] != '\n' {
				j++
			}
			blank(c, i, j, ' ')
			blank(m, i, j, ' ')
			i = j
		case strings.HasPrefix(text[i:], "/*"):
			j := strings.Index(text[i+2:], "*/")
			end := len(text)
			if j >= 0 {
				end = i + 2 + j + 2
			}
			blank(c, i, end, ' ')
			blank(m, i, end, ' ')
			i = end
		default:
			i++
		}
	}
	return string(c), string(m)
}

// byteOffset turns the browser's UTF-16 offset into a byte offset.
func byteOffset(s string, u16 int) int {
	n := 0
	for i, r := range s {
		if n >= u16 {
			return i
		}
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return len(s)
}

// statementAt is the statement the caret is in: a script's statements are cut
// on the semicolons at the top level.
func (r *resolver) statementAt(pos int) span {
	st := span{0, len(r.mask)}
	depth := 0
	for i := 0; i < len(r.mask); i++ {
		switch r.mask[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth > 0 {
				continue
			}
			if i < pos {
				st.s = i + 1
			} else {
				st.e = i
				return st
			}
		}
	}
	return st
}

// blocksAt are the queries the caret is inside, outermost first: the statement,
// then every bracket opening a SELECT or a WITH that is still open at the caret.
func (r *resolver) blocksAt(stmt span, pos int) []span {
	blocks := []span{stmt}
	var stack []int
	for i := stmt.s; i < pos && i < len(r.mask); i++ {
		switch r.mask[i] {
		case '(':
			stack = append(stack, i)
		case ')':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for _, open := range stack {
		inner := span{open + 1, r.closeOf(open, stmt.e)}
		if r.startsQuery(inner) {
			blocks = append(blocks, inner)
		}
	}
	return blocks
}

// closeOf is where the bracket at open closes, or limit when it never does.
func (r *resolver) closeOf(open, limit int) int {
	depth := 0
	for i := open; i < limit && i < len(r.mask); i++ {
		switch r.mask[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return limit
}

// startsQuery says whether a span opens with SELECT or WITH.
func (r *resolver) startsQuery(sp span) bool {
	i := sp.s
	for i < sp.e && (r.mask[i] == ' ' || r.mask[i] == '\t' || r.mask[i] == '\n' || r.mask[i] == '\r' || r.mask[i] == '(') {
		i++
	}
	rest := r.mask[i:sp.e]
	return hasWordPrefix(rest, "select") || hasWordPrefix(rest, "with")
}

// tok is a piece of the top level of a span: a word, a comma, or a whole
// bracket (kind '(') taken as one piece.
type tok struct {
	s, e   int
	kind   byte
	closed bool
}

func (r *resolver) tokens(sp span) []tok {
	var out []tok
	m := r.mask
	for i := sp.s; i < sp.e && i < len(m); {
		c := m[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';':
			i++
		case c == ',':
			out = append(out, tok{s: i, e: i + 1, kind: ','})
			i++
		case c == ')':
			i++
		case c == '(':
			end := r.closeOf(i, sp.e)
			closed := end < sp.e && m[end] == ')'
			stop := end
			if closed {
				stop = end + 1
			}
			out = append(out, tok{s: i, e: stop, kind: '(', closed: closed})
			i = stop
		default:
			j := i
			for j < sp.e && !strings.ContainsRune(" \t\n\r(),;", rune(m[j])) {
				j++
			}
			out = append(out, tok{s: i, e: j, kind: 'w'})
			i = j
		}
	}
	return out
}

func (r *resolver) is(t tok, word string) bool {
	return t.kind == 'w' && strings.EqualFold(r.mask[t.s:t.e], word)
}

// inner is what is inside a bracket token.
func (r *resolver) inner(t tok) span {
	if t.closed {
		return span{t.s + 1, t.e - 1}
	}
	return span{t.s + 1, t.e}
}

// ---- the shape of a query ----

type cteDef struct {
	name string
	cols []string
	body span
}

type branch struct {
	span
	hasSelect bool
	// list is the select list, items the part of it after DISTINCT or TOP n.
	list, items span
	// from is the FROM clause's content; from.s is -1 when there is none.
	from span
	// paren is set for a branch that is only a bracketed query.
	paren *span
}

type queryShape struct {
	ctes      []cteDef
	recursive bool
	branches  []branch
}

var clauseEnds = map[string]bool{
	"where": true, "group": true, "having": true, "order": true, "limit": true,
	"window": true, "qualify": true, "fetch": true, "offset": true, "returning": true,
}

func (r *resolver) shapeOf(sp span) *queryShape {
	toks := r.tokens(sp)
	sh := &queryShape{}
	mainS := sp.s
	i := 0
	if len(toks) > 0 && r.is(toks[0], "with") {
		i = 1
		if i < len(toks) && r.is(toks[i], "recursive") {
			sh.recursive = true
			i++
		}
		for i < len(toks) {
			start := i
			if toks[i].kind != 'w' {
				break
			}
			def := cteDef{name: unquoteIdent(r.clean[toks[i].s:toks[i].e])}
			i++
			if i < len(toks) && toks[i].kind == '(' {
				in := r.inner(toks[i])
				for _, c := range splitTopLevel(r.clean[in.s:in.e], ',') {
					def.cols = append(def.cols, unquoteIdent(strings.TrimSpace(c)))
				}
				i++
			}
			if i >= len(toks) || !r.is(toks[i], "as") {
				i = start
				break
			}
			i++
			for i < len(toks) && (r.is(toks[i], "not") || r.is(toks[i], "materialized")) {
				i++
			}
			if i >= len(toks) || toks[i].kind != '(' {
				i = start
				break
			}
			def.body = r.inner(toks[i])
			sh.ctes = append(sh.ctes, def)
			i++
			if i < len(toks) && toks[i].kind == ',' {
				i++
				continue
			}
			break
		}
		if i < len(toks) {
			mainS = toks[i].s
		} else {
			mainS = sp.e
		}
	}

	main := span{mainS, sp.e}
	cut := main.s
	for _, t := range r.tokens(main) {
		if t.kind == 'w' && (r.is(t, "union") || r.is(t, "intersect") || r.is(t, "except") || r.is(t, "minus")) {
			sh.branches = append(sh.branches, r.branchOf(span{cut, t.s}))
			cut = t.e
		}
	}
	sh.branches = append(sh.branches, r.branchOf(span{cut, main.e}))
	return sh
}

// branchAt is the branch of a set operation the caret is in.
func (sh *queryShape) branchAt(pos int) branch {
	got := sh.branches[0]
	for _, b := range sh.branches {
		if b.s <= pos {
			got = b
		}
	}
	return got
}

func (r *resolver) branchOf(sp span) branch {
	b := branch{span: sp, from: span{-1, -1}}
	toks := r.tokens(sp)
	si := -1
	for k, t := range toks {
		if r.is(t, "select") {
			si = k
			break
		}
	}
	if si < 0 {
		if len(toks) == 1 && toks[0].kind == '(' {
			in := r.inner(toks[0])
			b.paren = &in
		}
		return b
	}
	b.hasSelect = true
	b.list.s = toks[si].e
	k := si + 1
	for k < len(toks) {
		switch {
		case r.is(toks[k], "distinct") || r.is(toks[k], "all"):
			k++
			if k+1 < len(toks) && r.is(toks[k], "on") && toks[k+1].kind == '(' {
				k += 2
			}
			continue
		case r.is(toks[k], "top") && k+1 < len(toks):
			k += 2
			continue
		}
		break
	}
	b.items.s = toks[si].e
	if k > si+1 {
		b.items.s = toks[k-1].e
	}
	b.list.e, b.items.e = sp.e, sp.e
	for f := si + 1; f < len(toks); f++ {
		if !r.is(toks[f], "from") || (f > 0 && r.is(toks[f-1], "distinct")) {
			continue
		}
		b.list.e, b.items.e = toks[f].s, toks[f].s
		b.from = span{toks[f].e, sp.e}
		for g := f + 1; g < len(toks); g++ {
			if toks[g].kind == 'w' && clauseEnds[strings.ToLower(r.mask[toks[g].s:toks[g].e])] {
				b.from.e = toks[g].s
				break
			}
		}
		break
	}
	return b
}

// clauseAt says what the caret is positioned to write in a SELECT: "pre" before
// the select list, "select" in it, "table" where a FROM or a JOIN wants a name,
// "after" where an alias or the next keyword goes, "cond" anywhere else.
func (r *resolver) clauseAt(b branch, pos int) string {
	if !b.hasSelect || pos < b.list.s {
		return "pre"
	}
	if b.from.s < 0 || pos <= b.list.e {
		return "select"
	}
	if pos < b.from.s {
		return "select"
	}
	if pos > b.from.e {
		return "cond"
	}
	state, count := "table", 0
	for _, t := range r.tokens(span{b.from.s, b.from.e}) {
		if t.s >= pos {
			break
		}
		// The word being typed is not yet a table name or an alias.
		if t.kind == 'w' && t.e >= pos {
			break
		}
		switch {
		case t.kind == ',' || r.is(t, "join"):
			state, count = "table", 0
		case r.is(t, "on") || r.is(t, "using"):
			state = "cond"
		case state == "table":
			count++
		}
	}
	switch {
	case state == "cond":
		return "cond"
	case count == 0:
		return "table"
	}
	return "after"
}

// qualifierAt is the name written before the dot the caret follows, unquoted.
func qualifierAt(text string, pos int) string {
	i := pos
	for i > 0 && isIdentByte(text[i-1]) {
		i--
	}
	if i < 2 || text[i-1] != '.' {
		return ""
	}
	end := i - 1
	if text[end-1] == '"' {
		start := strings.LastIndexByte(text[:end-1], '"')
		if start < 0 {
			return ""
		}
		return text[start+1 : end-1]
	}
	start := end
	for start > 0 && isIdentByte(text[start-1]) {
		start--
	}
	return text[start:end]
}

// ---- relations ----

// cteNode is a CTE as the caret sees it: the ones declared before it are
// further up the chain, which is what lets `WITH clients AS (SELECT * FROM
// clients)` read the input and not itself.
type cteNode struct {
	name      string
	cols      []string
	body      span
	up        *cteNode
	recursive bool

	state int // 0 unread, 1 being read, 2 done
	out   []ScopeColumn
	notes []string
}

func lookup(env *cteNode, name string) *cteNode {
	for n := env; n != nil; n = n.up {
		if strings.EqualFold(n.name, name) {
			return n
		}
	}
	return nil
}

// relation is something a query reads, with the columns it hands over.
type relation struct {
	label, kind, dataset string
	alias, target        string   // as unquoted, empty when the FROM gives none
	names                []string // what a qualifier may call it
	written              string   // how it is written in front of a column
	cols                 []ScopeColumn
	notes                []string
}

func (rel *relation) answersTo(name string) bool {
	for _, n := range rel.names {
		if n != "" && strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func (rel *relation) find(column string) *ScopeColumn {
	for i := range rel.cols {
		if strings.EqualFold(rel.cols[i].Name, column) {
			return &rel.cols[i]
		}
	}
	return nil
}

type relRef struct {
	table   string
	written string
	alias   string
	sub     *span
	unread  string
	typing  bool
}

var afterTable = map[string]bool{
	"on": true, "using": true, "join": true, "left": true, "right": true, "inner": true,
	"outer": true, "full": true, "cross": true, "natural": true, "lateral": true,
	"tablesample": true, "pivot": true, "unpivot": true, "window": true,
}

// relRefs are the tables, subqueries and brackets a FROM names.
func (r *resolver) relRefs(b branch) []relRef {
	if b.from.s < 0 {
		return nil
	}
	toks := r.tokens(b.from)
	var out []relRef
	expect := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == ',' || r.is(t, "join") {
			expect = true
			continue
		}
		if !expect || r.is(t, "lateral") {
			continue
		}
		expect = false
		ref := relRef{}
		text := r.clean[t.s:t.e]
		if t.kind == '(' {
			in := r.inner(t)
			if r.startsQuery(in) {
				ref.sub = &in
			} else {
				ref.unread = "une parenthèse du FROM qui n'est pas une sous-requête"
			}
		} else {
			ref.table = lastSegment(text)
			ref.written = lastWritten(text)
			if ref.table == "" {
				ref.unread = "un nom de table illisible"
			}
			if t.s < r.caret && r.caret <= t.e {
				// Still being typed; the alias is read, the name not yet.
				ref.typing = true
			}
		}
		j := i + 1
		hasAs := j < len(toks) && r.is(toks[j], "as")
		if hasAs {
			j++
		}
		if j < len(toks) && toks[j].kind == 'w' && (hasAs || !afterTable[strings.ToLower(r.mask[toks[j].s:toks[j].e])]) {
			word := r.clean[toks[j].s:toks[j].e]
			ref.alias = unquoteIdent(word)
			ref.written = word
			i = j
		}
		out = append(out, ref)
	}
	return out
}

// lastWritten is the last dotted segment, as it was written. A dot inside
// quotes or inside `${…}` is not a separator.
func lastWritten(w string) string {
	quoted, braces, cut := false, 0, -1
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case '"':
			quoted = !quoted
		case '{':
			braces++
		case '}':
			if braces > 0 {
				braces--
			}
		case '.':
			if !quoted && braces == 0 {
				cut = i
			}
		}
	}
	return w[cut+1:]
}

func (r *resolver) inputNamed(name string) *InputSchema {
	for i := range r.inputs {
		in := &r.inputs[i]
		for _, n := range inputNames(in) {
			if strings.EqualFold(n, name) {
				return in
			}
		}
	}
	return nil
}

// inputNames are the names a FROM can read an input by: the dataset, its
// table substituted, and its table as the definition writes it.
func inputNames(in *InputSchema) []string {
	names := []string{in.Dataset}
	if in.Table != "" {
		names = append(names, lastSegment(in.Table))
	}
	if in.Written != "" {
		names = append(names, lastSegment(in.Written))
	}
	return names
}

func inputColumns(in *InputSchema) []ScopeColumn {
	cols := make([]ScopeColumn, 0, len(in.Columns))
	for _, c := range in.Columns {
		cols = append(cols, ScopeColumn{Name: c.Name, Type: c.Type, Comment: c.Comment})
	}
	return cols
}

const maxScopeDepth = 8

// relationsOf resolves what a SELECT reads.
func (r *resolver) relationsOf(b branch, env *cteNode, depth int) []*relation {
	var out []*relation
	for _, ref := range r.relRefs(b) {
		if ref.typing {
			continue
		}
		rel := &relation{written: ref.written, alias: ref.alias}
		switch {
		case ref.unread != "":
			rel.label, rel.kind = "?", "unknown"
			rel.notes = append(rel.notes, "Le FROM contient "+ref.unread+" : ses colonnes ne sont pas lues.")
		case ref.sub != nil:
			rel.kind = "subquery"
			rel.label = "sous-requête"
			if ref.alias != "" {
				rel.label += " " + ref.alias
				rel.names = []string{ref.alias}
			}
			cols, notes := r.outputOf(*ref.sub, env, depth+1)
			rel.cols = cols
			for _, n := range notes {
				rel.notes = append(rel.notes, rel.label+" : "+n)
			}
		default:
			rel.names = []string{nonEmpty(ref.alias, ref.table)}
			rel.target = ref.table
			if node := lookup(env, ref.table); node != nil {
				rel.kind, rel.label = "cte", "CTE "+node.name
				rel.cols, rel.notes = r.cteOutput(node, depth+1)
			} else if in := r.inputNamed(ref.table); in != nil {
				rel.kind, rel.label, rel.dataset = "input", in.Dataset, in.Dataset
				rel.cols = inputColumns(in)
				if len(rel.cols) == 0 {
					rel.notes = append(rel.notes, in.Dataset+" : "+nonEmpty(in.Note, "aucune colonne connue")+".")
				}
			} else {
				rel.kind, rel.label = "unknown", ref.table
				rel.notes = append(rel.notes, "« "+ref.table+" » n'est ni une entrée de la recipe ni une CTE : ses colonnes sont inconnues.")
			}
			if ref.alias != "" {
				rel.label += " (" + ref.alias + ")"
			}
		}
		out = append(out, rel)
	}
	return out
}

// reach is everything a SELECT without a FROM could end up reading: the CTEs
// above the caret, then the inputs.
func (r *resolver) reach(env *cteNode) []*relation {
	var out []*relation
	for _, node := range chain(env) {
		rel := &relation{kind: "cte", label: "CTE " + node.name, names: []string{node.name}}
		rel.cols, rel.notes = r.cteOutput(node, 0)
		out = append(out, rel)
	}
	for i := range r.inputs {
		in := &r.inputs[i]
		rel := &relation{kind: "input", label: in.Dataset, dataset: in.Dataset, cols: inputColumns(in)}
		rel.names = inputNames(in)
		if len(rel.cols) == 0 {
			rel.notes = append(rel.notes, in.Dataset+" : "+nonEmpty(in.Note, "aucune colonne connue")+".")
		}
		out = append(out, rel)
	}
	return out
}

// chain lists the CTEs an environment can see, the first declared first, the
// ones a nearer declaration shadows left out.
func chain(env *cteNode) []*cteNode {
	var out []*cteNode
	seen := map[string]bool{}
	for n := env; n != nil; n = n.up {
		k := strings.ToLower(n.name)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append([]*cteNode{n}, out...)
	}
	return out
}

func (r *resolver) tablesIn(env *cteNode) []ScopeTable {
	var out []ScopeTable
	for _, n := range chain(env) {
		out = append(out, ScopeTable{Kind: "cte", Name: n.name})
	}
	for _, in := range r.inputs {
		name := nonEmpty(in.Table, in.Dataset)
		out = append(out, ScopeTable{Kind: "input", Name: name, Dataset: in.Dataset, Table: in.Table})
	}
	return out
}

// cteOutput is what a CTE puts out, worked out once.
func (r *resolver) cteOutput(n *cteNode, depth int) ([]ScopeColumn, []string) {
	if n.state == 2 {
		return n.out, n.notes
	}
	if n.state == 1 {
		return nil, []string{"CTE " + n.name + " : elle se lit elle-même, ses colonnes ne sont pas suivies."}
	}
	n.state = 1
	env := n.up
	if n.recursive {
		env = n
	}
	cols, notes := r.outputOf(n.body, env, depth)
	if len(n.cols) > 0 {
		if len(n.cols) != len(cols) {
			notes = append(notes, fmt.Sprintf("la liste de colonnes de la CTE en donne %d et sa requête %d.", len(n.cols), len(cols)))
		}
		for i := range cols {
			if i < len(n.cols) {
				cols[i].Name = n.cols[i]
				cols[i].Via = ""
			}
		}
	}
	for i := range notes {
		notes[i] = "CTE " + n.name + " : " + notes[i]
	}
	n.out, n.notes, n.state = cols, notes, 2
	return cols, notes
}

// outputOf is the columns a query puts out, by the names it gives them — the
// first branch's, as SQL does for a UNION. A star is followed into what it
// reads, so a CTE written `SELECT * FROM clients` hands over the columns of
// `clients`.
func (r *resolver) outputOf(body span, env *cteNode, depth int) ([]ScopeColumn, []string) {
	if depth > maxScopeDepth {
		return nil, []string{"requêtes trop imbriquées pour être suivies."}
	}
	sh := r.shapeOf(body)
	for _, d := range sh.ctes {
		env = &cteNode{name: d.name, cols: d.cols, body: d.body, up: env}
		if sh.recursive {
			env.recursive = true
		}
	}
	b := sh.branches[0]
	if b.paren != nil {
		return r.outputOf(*b.paren, env, depth+1)
	}
	if !b.hasSelect {
		return nil, []string{"aucun SELECT lisible."}
	}
	rels := r.relationsOf(b, env, depth)
	var cols []ScopeColumn
	var notes []string
	for _, rel := range rels {
		notes = append(notes, rel.notes...)
	}

	for _, raw := range splitTopLevel(r.clean[b.items.s:b.items.e], ',') {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		it := readItem(raw)
		if it.star {
			matched := 0
			for _, rel := range rels {
				if it.starQualifier != "" && !rel.answersTo(it.starQualifier) {
					continue
				}
				matched++
				cols = append(cols, rel.cols...)
			}
			if it.starQualifier != "" && matched == 0 {
				notes = append(notes, "« "+it.starQualifier+".* » ne correspond à aucune table du FROM.")
			}
			continue
		}
		o := it.origin
		if o.Name == "" {
			notes = append(notes, "une expression sans alias (« "+shorten(o.Expr)+" ») : son nom n'est connu que de la base.")
			continue
		}
		col := ScopeColumn{Name: o.Name}
		if o.Derived {
			col.Derived = true
			col.Via = "calculée"
			if names := sourceNames(o.Sources); names != "" {
				col.Via += " à partir de " + names
			}
		} else if len(o.Sources) == 1 {
			ref := o.Sources[0]
			if src := findIn(rels, ref); src != nil {
				col.Type, col.Comment = src.Type, src.Comment
				col.Derived, col.Via = src.Derived, src.Via
			}
			if !strings.EqualFold(ref.Column, o.Name) {
				col.Via = "renommée de " + joinRef(ref)
			}
		}
		cols = append(cols, col)
	}
	return cols, notes
}

// findIn looks a column up in the relations a SELECT reads: in the one the
// qualifier names, or, with none, in the only one that has it.
func findIn(rels []*relation, ref ColumnRef) *ScopeColumn {
	var found *ScopeColumn
	for _, rel := range rels {
		if ref.Qualifier != "" && !rel.answersTo(ref.Qualifier) {
			continue
		}
		if c := rel.find(ref.Column); c != nil {
			if found != nil {
				return nil
			}
			found = c
		}
	}
	return found
}

func joinRef(ref ColumnRef) string {
	if ref.Qualifier == "" {
		return ref.Column
	}
	return ref.Qualifier + "." + ref.Column
}

func sourceNames(refs []ColumnRef) string {
	var names []string
	for i, ref := range refs {
		if i == 4 {
			names = append(names, "…")
			break
		}
		names = append(names, ref.Column)
	}
	return strings.Join(names, ", ")
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
