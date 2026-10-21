package dss

// Where a recipe's code defines one of its output columns.
//
// The trail says a column came out of `SUM(montant)`; this says *where* in the
// recipe that is, so that the page can open the code on it, show the expression
// as it was written, and underline the columns it reads. It reads the text the
// way the linter and the completion do — on the masked copy, where every offset
// is the original's — and not the way the trail does, on strings cut out of
// strings, which have forgotten where they came from.

import (
	"strings"
	"unicode/utf8"
)

// ColumnSite is one output column's definition in a recipe's code. Offsets are
// UTF-16 units of the code, which is how the page indexes its strings.
type ColumnSite struct {
	From int `json:"from"`
	To   int `json:"to"`
	Line int `json:"line"`

	// Text is the select item as written, from the first character of the
	// expression to the last of its alias. Cut at maxSiteText.
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`

	// Refs are the columns the expression reads, where they are written.
	Refs []SiteSpan `json:"refs,omitempty"`

	// Star says the column is not written by name: a `*` of the output list
	// carries it, and the site is that star.
	Star bool `json:"star,omitempty"`
}

// SiteSpan is a stretch of the code.
type SiteSpan struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// maxSiteText keeps a column that is a hundred-line CASE from becoming the whole
// recipe in a hover card.
const maxSiteText = 1500

// maxSiteDepth is how far a plain rename is followed into the CTEs and
// subqueries it reads from.
const maxSiteDepth = 5

type siteItem struct {
	sp      span
	name    string
	star    bool
	derived bool
	ref     ColumnRef
}

type siteReader struct {
	r    *resolver
	text *lintText
	sql  string
}

func newSiteReader(sql string) *siteReader {
	clean, mask := maskSQL(sql)
	return &siteReader{
		r:    &resolver{clean: clean, mask: mask, caret: -1},
		text: newLintText(sql),
		sql:  sql,
	}
}

// LocateColumn finds where the code writes one of the query's output columns.
//
// Where the final SELECT only recopies a column a CTE or a subquery computed
// (`SELECT total AS ca FROM base`), the site is the CTE's item: that is where
// the expression the trail shows is written. Nil when the code does not name
// the column and no `*` carries it — the same cases the trail reports as lost.
func LocateColumn(sql, column string) *ColumnSite {
	x := newSiteReader(sql)
	q, names, ok := x.finalQuery()
	if !ok {
		return nil
	}
	if it := x.locate(q, names, column, 0, nil); it != nil {
		return x.site(*it)
	}
	// Not by name: a star carries it.
	for _, b := range x.r.shapeOf(q).branches {
		for _, it := range x.items(b) {
			if it.star {
				s := x.site(it)
				s.Star = true
				return s
			}
		}
	}
	return nil
}

// ColumnAt is the output column the caret is in, and where it is written.
//
// In the final SELECT that is the item itself. In a CTE or a subquery — which is
// where most of a recipe's work is written — it is the output column that item
// ends up in: the one the final SELECT recopies it as, or that a `*` carries.
// The caret in an item that no output column comes from answers nothing: which
// of the output's columns it feeds is a question the trail can answer, and a
// guess here would follow the wrong one.
func ColumnAt(sql string, caret int) (string, *ColumnSite) {
	x := newSiteReader(sql)
	q, names, ok := x.finalQuery()
	if !ok {
		return "", nil
	}
	pos := byteOffset(sql, caret)
	sh := x.r.shapeOf(q)
	b := sh.branchAt(pos)
	for idx, it := range x.items(b) {
		if pos < it.sp.s || pos > it.sp.e || it.star {
			continue
		}
		name := it.name
		if names != nil && idx < len(names) && b.s == sh.branches[0].s {
			name = names[idx]
		}
		if name == "" {
			return "", nil
		}
		return name, x.site(it)
	}

	// Inside a query within the query: the item under the caret, and the output
	// column it ends up in.
	blocks := x.r.blocksAt(x.r.statementAt(pos), pos)
	if len(blocks) < 2 {
		return "", nil
	}
	inner := blocks[len(blocks)-1]
	ish := x.r.shapeOf(inner)
	var here *siteItem
	for _, it := range x.items(ish.branchAt(pos)) {
		if pos >= it.sp.s && pos <= it.sp.e {
			it := it
			here = &it
			break
		}
	}
	if here == nil || here.star {
		return "", nil
	}
	for _, branch := range sh.branches[:1] {
		for idx, out := range x.items(branch) {
			if out.star {
				if here.name != "" && x.starReaches(q, inner, 0, nil) {
					return here.name, x.site(*here)
				}
				continue
			}
			name := out.name
			if names != nil && idx < len(names) {
				name = names[idx]
			}
			if name == "" {
				continue
			}
			if got := x.locate(q, names, name, 0, nil); got != nil && got.sp == here.sp {
				return name, x.site(*here)
			}
		}
	}
	return "", nil
}

// starReaches says a `*` of the query passes through the one in target: the
// query selects `*` from a CTE or subquery that is target, or that selects `*`
// from it in turn.
func (x *siteReader) starReaches(q, target span, depth int, env []cteDef) bool {
	if q == target {
		return true
	}
	if depth >= maxSiteDepth {
		return false
	}
	sh := x.r.shapeOf(q)
	env = append(append([]cteDef{}, env...), sh.ctes...)
	for _, b := range sh.branches {
		for _, it := range x.items(b) {
			if !it.star {
				continue
			}
			read := readItem(x.r.clean[it.sp.s:it.sp.e])
			if body, ok := x.source(b, ColumnRef{Qualifier: read.starQualifier}, env); ok && x.starReaches(body, target, depth+1, env) {
				return true
			}
		}
	}
	return false
}

// finalQuery is where the recipe writes its output: the last statement that
// reads as a query, or the SELECT an INSERT feeds from, with the names the
// INSERT gives its columns.
func (x *siteReader) finalQuery() (q span, names []string, ok bool) {
	sts := x.r.statements()
	for i := len(sts) - 1; i >= 0; i-- {
		st := sts[i]
		if x.r.startsQuery(st) {
			return st, nil, true
		}
		if !hasWordPrefix(x.r.mask[st.s:st.e], "insert") {
			continue
		}
		toks := x.r.tokens(st)
		for k := 2; k < len(toks); k++ {
			switch {
			case toks[k].kind == '(' && toks[k].closed && names == nil:
				in := x.r.inner(toks[k])
				for _, c := range splitTopLevel(x.r.clean[in.s:in.e], ',') {
					names = append(names, unquoteIdent(strings.TrimSpace(c)))
				}
				if rest := (span{toks[k].e, st.e}); x.r.startsQuery(rest) {
					return rest, names, true
				}
			case x.r.is(toks[k], "select") || x.r.is(toks[k], "with"):
				return span{toks[k].s, st.e}, names, true
			}
		}
	}
	return span{}, nil, false
}

// items cuts a branch's select list into its entries, each with the name the
// query gives it.
func (x *siteReader) items(b branch) []siteItem {
	if !b.hasSelect || b.items.e <= b.items.s {
		return nil
	}
	var out []siteItem
	at := b.items.s
	for _, piece := range splitTopLevel(x.r.mask[b.items.s:b.items.e], ',') {
		s, e := at, at+len(piece)
		at = e + 1
		for s < e && strings.IndexByte(" \t\r\n", x.r.mask[s]) >= 0 {
			s++
		}
		for e > s && strings.IndexByte(" \t\r\n", x.r.mask[e-1]) >= 0 {
			e--
		}
		if s == e {
			continue
		}
		read := readItem(x.r.clean[s:e])
		it := siteItem{sp: span{s, e}, name: read.origin.Name, star: read.star, derived: read.origin.Derived}
		if len(read.origin.Sources) == 1 && !read.origin.Derived {
			it.ref = read.origin.Sources[0]
		}
		out = append(out, it)
	}
	return out
}

// locate finds the item that names the column in a query, following a plain
// rename into the CTE or subquery it reads from.
func (x *siteReader) locate(q span, names []string, column string, depth int, env []cteDef) *siteItem {
	sh := x.r.shapeOf(q)
	env = append(append([]cteDef{}, env...), sh.ctes...)
	for _, b := range sh.branches {
		for idx, it := range x.items(b) {
			name := it.name
			if names != nil && idx < len(names) {
				name = names[idx]
			}
			if it.star || name == "" || !strings.EqualFold(name, column) {
				continue
			}
			if it.derived || it.ref.Column == "" || depth >= maxSiteDepth {
				return &it
			}
			if body, ok := x.source(b, it.ref, env); ok {
				if inner := x.locate(body, nil, it.ref.Column, depth+1, env); inner != nil {
					return inner
				}
			}
			return &it
		}
	}
	return nil
}

// source is the CTE or subquery a plain reference reads from, when the FROM
// makes that certain: the qualifier names it, or it is the only thing read.
func (x *siteReader) source(b branch, ref ColumnRef, env []cteDef) (span, bool) {
	if b.from.s < 0 {
		return span{}, false
	}
	from := x.r.clean[b.from.s:b.from.e]
	items := readFrom(from)
	var pick *fromItem
	for i := range items {
		f := &items[i]
		if ref.Qualifier != "" && (strings.EqualFold(f.Alias, ref.Qualifier) || strings.EqualFold(f.Table, ref.Qualifier)) {
			pick = f
			break
		}
	}
	if pick == nil && ref.Qualifier == "" && len(items) == 1 {
		pick = &items[0]
	}
	if pick == nil {
		return span{}, false
	}
	if pick.sub != "" {
		at := strings.Index(from, pick.sub)
		if at < 0 {
			return span{}, false
		}
		return span{b.from.s + at, b.from.s + at + len(pick.sub)}, true
	}
	// The nearest declaration of the name wins, as it does in SQL.
	for i := len(env) - 1; i >= 0; i-- {
		if strings.EqualFold(env[i].name, pick.Table) {
			return env[i].body, true
		}
	}
	return span{}, false
}

// site is an item as the page wants it.
func (x *siteReader) site(it siteItem) *ColumnSite {
	text := x.sql[it.sp.s:it.sp.e]
	out := &ColumnSite{
		From: x.text.off(it.sp.s),
		To:   x.text.off(it.sp.e),
		Line: x.text.line(it.sp.s),
		Text: text,
	}
	if len(text) > maxSiteText {
		cut := maxSiteText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		out.Text, out.Truncated = text[:cut], true
	}
	if it.star {
		return out
	}
	// The expression without its alias, read on the copy where comments are
	// blank: a word in a comment is not a column.
	expr, _ := splitAlias(x.r.clean[it.sp.s:it.sp.e])
	for _, ref := range scanExpression(expr).refs {
		out.Refs = append(out.Refs, SiteSpan{From: x.text.off(it.sp.s + ref.at), To: x.text.off(it.sp.s + ref.to)})
	}
	return out
}
