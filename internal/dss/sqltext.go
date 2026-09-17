package dss

// Reading SQL text without parsing SQL.
//
// Every function here answers one question about a string — where is the top
// level, what is an identifier, where does this bracket close — and they are
// separated from sqlcols.go because they are the part that has to be exactly
// right. A `SELECT` inside a subquery mistaken for the outer one, or a comma
// inside `COALESCE(a, b)` mistaken for a column separator, and everything built
// on top is confidently wrong.
//
// "Top level" means: not inside brackets, not inside a quoted identifier, not
// inside a string. Every scan below tracks those three together, because they
// are the three ways a character can look like syntax and not be.

import "strings"

// scanner walks a string once, tracking what the current character is inside of.
type scanner struct {
	s     string
	i     int
	depth int
	// inString and inQuoted are the two kinds of quoting SQL has: '…' is a
	// value, "…" is a name. Neither's contents are syntax.
	inString bool
	inQuoted bool
}

// next advances one character and reports whether the position just left is at
// the top level.
func (sc *scanner) step() (ch byte, top bool) {
	ch = sc.s[sc.i]
	switch {
	case sc.inString:
		if ch == '\'' {
			// '' inside a string is an escaped quote, not the end of it.
			if sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '\'' {
				sc.i++
			} else {
				sc.inString = false
			}
		}
	case sc.inQuoted:
		if ch == '"' {
			if sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '"' {
				sc.i++
			} else {
				sc.inQuoted = false
			}
		}
	case ch == '\'':
		sc.inString = true
	case ch == '"':
		sc.inQuoted = true
	case ch == '(':
		sc.depth++
	case ch == ')':
		sc.depth--
	}
	top = !sc.inString && !sc.inQuoted && sc.depth == 0
	sc.i++
	return ch, top
}

func (sc *scanner) atTop() bool {
	return !sc.inString && !sc.inQuoted && sc.depth == 0
}

// stripComments removes -- to end of line and /* … */, leaving the text the same
// length everywhere else so that nothing downstream has to care.
func stripComments(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	for i := 0; i < len(sql); {
		switch {
		case sql[i] == '\'' || sql[i] == '"':
			quote := sql[i]
			b.WriteByte(sql[i])
			i++
			for i < len(sql) {
				b.WriteByte(sql[i])
				if sql[i] == quote {
					if i+1 < len(sql) && sql[i+1] == quote {
						i++
						b.WriteByte(sql[i])
					} else {
						i++
						break
					}
				}
				i++
			}
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = len(sql)
			} else {
				i += end + 4
			}
			b.WriteByte(' ')
		default:
			b.WriteByte(sql[i])
			i++
		}
	}
	return b.String()
}

// firstTopLevel finds the first occurrence of a keyword at the top level, as a
// whole word, case-insensitively. -1 when there is none.
func firstTopLevel(s, word string) int {
	return findWord(s, word, false)
}

// lastTopLevel is the same, from the end.
func lastTopLevel(s, word string) int {
	return findWord(s, word, true)
}

func findWord(s, word string, last bool) int {
	lower := strings.ToLower(s)
	sc := &scanner{s: s}
	found := -1
	for sc.i < len(s) {
		at := sc.i
		top := sc.atTop()
		sc.step()
		if !top {
			continue
		}
		if !strings.HasPrefix(lower[at:], word) {
			continue
		}
		if !boundedAt(lower, at, len(word)) {
			continue
		}
		if !last {
			return at
		}
		found = at
	}
	return found
}

// boundedAt reports whether the run of length n starting at i is a whole word.
func boundedAt(s string, i, n int) bool {
	if i > 0 && isIdentByte(s[i-1]) {
		return false
	}
	end := i + n
	if end < len(s) && isIdentByte(s[end]) {
		return false
	}
	return true
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// splitTopLevel cuts on a separator that is at the top level.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	sc := &scanner{s: s}
	start := 0
	for sc.i < len(s) {
		at := sc.i
		top := sc.atTop()
		ch, _ := sc.step()
		if top && ch == sep {
			out = append(out, s[start:at])
			start = sc.i
		}
	}
	out = append(out, s[start:])
	return out
}

// splitTopLevelFields splits on whitespace at the top level, so that
// `COALESCE(a, b) AS x` comes back as three fields and not five.
func splitTopLevelFields(s string) []string {
	var out []string
	sc := &scanner{s: s}
	start := -1
	for sc.i < len(s) {
		at := sc.i
		top := sc.atTop()
		ch, _ := sc.step()
		space := top && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r')
		if space {
			if start >= 0 {
				out = append(out, s[start:at])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = at
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// joinWords are every way SQL spells "and now another table".
var joinWords = []string{
	"left outer join", "right outer join", "full outer join", "cross join",
	"inner join", "left join", "right join", "full join", "natural join", "join",
}

// splitJoins cuts a FROM clause into its tables.
func splitJoins(part string) []string {
	pieces := []string{part}
	for _, word := range joinWords {
		var next []string
		for _, piece := range pieces {
			next = append(next, splitOnWord(piece, word)...)
		}
		pieces = next
	}
	return pieces
}

func splitOnWord(s, word string) []string {
	var out []string
	for {
		at := firstTopLevel(s, word)
		if at < 0 {
			out = append(out, s)
			return out
		}
		out = append(out, s[:at])
		s = s[at+len(word):]
	}
}

// setOps are the words that make one query out of several. A query built with
// them has as many output lists as it has branches, lined up by position.
var setOps = []string{"union", "intersect", "except", "minus"}

// splitSetOps cuts a query into its branches at the top level, and returns it
// whole when there are none.
//
// The leading ALL or DISTINCT of a branch is dropped with the keyword: it says
// how the rows are merged, which is not something a column's origin depends on.
func splitSetOps(s string) []string {
	parts := []string{s}
	for _, word := range setOps {
		var next []string
		for _, part := range parts {
			next = append(next, splitOnWord(part, word)...)
		}
		parts = next
	}
	if len(parts) == 1 {
		return parts
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		for _, word := range []string{"all", "distinct"} {
			if hasWordPrefix(part, word) {
				part = strings.TrimSpace(part[len(word):])
			}
		}
		// A branch someone wrote in brackets is the same branch.
		if strings.HasPrefix(part, "(") && matchParen(part) == len(part)-1 {
			part = strings.TrimSpace(part[1 : len(part)-1])
		}
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// matchParen returns the index of the bracket closing the one at position 0.
func matchParen(s string) int {
	if len(s) == 0 || s[0] != '(' {
		return -1
	}
	sc := &scanner{s: s}
	for sc.i < len(s) {
		at := sc.i
		sc.step()
		if sc.depth == 0 && !sc.inString && !sc.inQuoted && s[at] == ')' {
			return at
		}
	}
	return -1
}

// splitQualified reads `a`, `"a"`, `a.b`, `"a"."b"` into its parts, and returns
// nil for anything that is not purely that — which is how a plain column
// reference is told apart from an expression.
func splitQualified(expr string) []string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return nil
	}
	var parts []string
	for {
		var part string
		switch {
		case strings.HasPrefix(s, `"`):
			end := strings.Index(s[1:], `"`)
			if end < 0 {
				return nil
			}
			part = s[1 : 1+end]
			s = s[end+2:]
		default:
			i := 0
			for i < len(s) && isIdentByte(s[i]) {
				i++
			}
			if i == 0 {
				return nil
			}
			part = s[:i]
			s = s[i:]
		}
		parts = append(parts, part)
		s = strings.TrimSpace(s)
		if s == "" {
			return parts
		}
		if s[0] != '.' {
			return nil // an operator, a bracket: not a plain reference
		}
		s = strings.TrimSpace(s[1:])
	}
}

// identifiers pulls out every name in an expression that reads like a column:
// not a keyword, not a number, not immediately followed by an opening bracket —
// which is how a function is told from a column without a list of functions —
// and not the word after AS or OVER.
//
// Those last two are one rule twice: **after AS comes an alias or a type, and
// after OVER comes a window**, and neither is ever a column. Without it
// `CAST(x AS BIGINT)` reports a column called BIGINT and `LAG(m) OVER w` reports
// one called w, which is the kind of claim a trail would carry all the way to
// someone's screen.
func identifiers(expr string) []ColumnRef {
	var out []ColumnRef
	previous := ""
	s := expr
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\'':
			i++
			for i < len(s) {
				if s[i] == '\'' {
					if i+1 < len(s) && s[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case s[i] == '"' || isIdentByte(s[i]) && !(s[i] >= '0' && s[i] <= '9'):
			parts := splitQualifiedPrefix(s[i:])
			if parts.length == 0 {
				i++
				continue
			}
			i += parts.length
			// A name followed by ( is a call, and its own name is not a column.
			rest := strings.TrimLeft(s[i:], " \t\n\r")
			if strings.HasPrefix(rest, "(") {
				previous = strings.ToLower(parts.parts[len(parts.parts)-1])
				continue
			}
			names := parts.parts
			last := names[len(names)-1]
			after := previous
			previous = strings.ToLower(last)
			if isKeyword(last) {
				continue
			}
			if after == "as" || after == "over" {
				continue
			}
			ref := ColumnRef{Column: last}
			if len(names) >= 2 {
				ref.Qualifier = names[len(names)-2]
			}
			out = append(out, ref)
		default:
			i++
		}
	}
	return dedupeRefs(out)
}

type qualifiedPrefix struct {
	parts  []string
	length int
}

// splitQualifiedPrefix reads a qualified name off the front of a string and says
// how many bytes it took.
func splitQualifiedPrefix(s string) qualifiedPrefix {
	out := qualifiedPrefix{}
	i := 0
	for {
		start := i
		if i < len(s) && s[i] == '"' {
			end := strings.Index(s[i+1:], `"`)
			if end < 0 {
				return out
			}
			out.parts = append(out.parts, s[i+1:i+1+end])
			i += end + 2
		} else {
			j := i
			for j < len(s) && isIdentByte(s[j]) {
				j++
			}
			if j == i {
				return out
			}
			out.parts = append(out.parts, s[i:j])
			i = j
		}
		out.length = i
		_ = start
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		return out
	}
}

// keywords are the words that can appear where a column would and are not one.
// Deliberately short: it covers what shows up inside expressions, and anything
// missing costs a spurious source on a derived column, which is a small and
// visible error rather than a silent one.
var keywords = map[string]bool{
	"and": true, "or": true, "not": true, "null": true, "is": true, "in": true,
	"between": true, "like": true, "ilike": true, "case": true, "when": true,
	"then": true, "else": true, "end": true, "as": true, "distinct": true,
	"over": true, "partition": true, "by": true, "order": true, "asc": true,
	"desc": true, "interval": true, "date": true, "timestamp": true, "cast": true,
	"true": true, "false": true, "current_date": true, "current_timestamp": true,
	"select": true, "from": true, "where": true, "group": true, "having": true,
	"on": true, "using": true, "join": true, "left": true, "right": true,
	"inner": true, "outer": true, "full": true, "cross": true, "union": true,
	"all": true, "rows": true, "range": true, "preceding": true, "following": true,
	"unbounded": true, "current": true, "row": true, "nulls": true, "first": true,
	"last": true, "with": true, "exists": true, "any": true, "some": true,
	"window": true, "limit": true, "offset": true, "qualify": true,
}

// LooksLikeKeyword is isKeyword, exported for the one caller outside this
// package that has a reason to ask: the demo's test, which checks that no
// generated query comes back claiming a column named AND.
func LooksLikeKeyword(word string) bool { return isKeyword(word) }

func isKeyword(word string) bool {
	return keywords[strings.ToLower(strings.Trim(word, `"`))]
}

func isBareIdent(s string) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && len(s) > 1 {
		return true
	}
	if s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return !isKeyword(s)
}

func endsWithOperator(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	switch s[len(s)-1] {
	case '+', '-', '*', '/', '%', '|', '&', '=', '<', '>', ',', '(':
		return true
	}
	return isKeyword(s)
}

func hasWordPrefix(s, word string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if !strings.HasPrefix(lower, word) {
		return false
	}
	return boundedAt(lower, 0, len(word))
}

func unquoteIdent(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

// lastSegment is the table out of `"ANALYTICS"."DKU"."CLIENTS"`, which is the
// part a dataset's address can be matched against.
func lastSegment(name string) string {
	parts := splitQualified(name)
	if len(parts) == 0 {
		return unquoteIdent(name)
	}
	return parts[len(parts)-1]
}

func dedupeRefs(in []ColumnRef) []ColumnRef {
	seen := map[ColumnRef]bool{}
	var out []ColumnRef
	for _, r := range in {
		key := ColumnRef{Qualifier: strings.ToLower(r.Qualifier), Column: strings.ToLower(r.Column)}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func dedupeFrom(in []FromRef) []FromRef {
	seen := map[string]bool{}
	var out []FromRef
	for _, f := range in {
		key := strings.ToLower(f.Table + "|" + f.Alias)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
