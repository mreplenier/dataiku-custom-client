package dss

// The formatter's layout steps: one argument per line in a call, commas at the
// start of a line, and the indentation of what parentheses hold.
//
// Both only add or remove blanks around the tokens, and a comma moves across
// blanks and comments; no other token is moved, so the query reads the same.
// They run on the text the word steps left, and a second run changes nothing:
// the first leaves the arguments where the second would put them.

import (
	"strings"
	"unicode/utf8"
)

// wrapIndent is how far an argument sits in from the line its call starts on.
const wrapIndent = 4

// layoutSQL runs the layout steps that are on, and counts what they changed.
func layoutSQL(s string, opts FormatOptions) (string, int) {
	wrap, commas, indent := opts.on("wrap-args"), opts.on("leading-commas"), opts.on("indent")
	if !wrap && !commas && !indent {
		return s, 0
	}
	toks := lexSQL(s)
	changes := 0
	if commas {
		// The commas the text already has at the end of a line; the ones a wrap
		// writes are not a change of the person's text.
		_, changes = leadingCommas(toks)
	}
	if wrap {
		var n int
		toks, n = wrapCalls(toks, commas)
		changes += n
	}
	if commas {
		toks, _ = leadingCommas(toks)
	}
	if indent {
		var n int
		toks, n = reindent(toks)
		changes += n
	}
	out := joinTokens(toks)
	if out == s {
		return s, 0
	}
	return out, max(changes, 1)
}

var newline = sqlToken{"newline", "\n"}

func blanks(n int) sqlToken { return sqlToken{"space", strings.Repeat(" ", n)} }

// blankWidth is the width of a run of blanks, a tab counting for four.
func blankWidth(s string) int {
	n := 0
	for _, r := range s {
		if r == '\t' {
			n += 4
		} else {
			n++
		}
	}
	return n
}

func isBlank(t sqlToken) bool { return t.kind == "space" || t.kind == "newline" }

func isLineComment(t sqlToken) bool { return t.kind == "comment" && strings.HasPrefix(t.text, "--") }

func joinTokens(toks []sqlToken) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.text)
	}
	return b.String()
}

// callArg is one argument of a call: its tokens, and the line comments that sit
// on its line and must stay there when the comma lands after it.
type callArg struct {
	lo, hi int
	trail  []sqlToken
}

// wrapCalls puts each argument of a call on its own line, from two arguments
// up, the closing parenthesis on a line of its own. What it counts is the calls
// that were not already so — judged as they will be written, so that a call
// whose commas already lead its lines is not counted for moving them.
func wrapCalls(toks []sqlToken, commasLead bool) ([]sqlToken, int) {
	same := func(a, b []sqlToken) bool {
		if commasLead {
			a, _ = leadingCommas(a)
			b, _ = leadingCommas(b)
		}
		return joinTokens(a) == joinTokens(b)
	}
	out := make([]sqlToken, 0, len(toks)+16)
	changes := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != "other" || t.text != "(" {
			out = append(out, t)
			continue
		}
		closeAt, args, ok := callAt(toks, i)
		if !ok {
			out = append(out, t)
			continue
		}
		base := lineIndent(out)
		start := len(out)
		out = append(out, t)
		inner := base + wrapIndent
		for n, a := range args {
			out = append(out, newline, blanks(inner))
			body := relativize(toks[a.lo:a.hi], columnAt(toks, a.lo))
			body, c := wrapCalls(body, commasLead)
			changes += c
			out = append(out, indentLines(body, inner)...)
			last := n == len(args)-1
			if !last {
				if isLineComment(toks[a.hi-1]) {
					out = append(out, newline, blanks(inner))
				}
				out = append(out, sqlToken{"other", ","})
			}
			for _, c := range a.trail {
				out = append(out, blanks(1), c)
			}
		}
		out = append(out, newline)
		if base > 0 {
			out = append(out, blanks(base))
		}
		out = append(out, toks[closeAt])
		if !same(out[start:], toks[i:closeAt+1]) {
			changes++
		}
		i = closeAt
	}
	return out, changes
}

// callAt says whether the "(" at toks[i] opens the arguments of a function
// call with at least two of them, and gives where it closes and what they are.
//
// Not calls: what a keyword opens (IN, VALUES, OVER, USING…), the size of a
// type (number(38, 0)), the column list of a table or CTE, and a subquery.
func callAt(toks []sqlToken, i int) (int, []callArg, bool) {
	k := i - 1
	if k > 0 && toks[k].kind == "space" && toks[k-1].kind == "word" && formatFuncs[strings.ToLower(toks[k-1].text)] {
		k--
	}
	if k < 0 || toks[k].kind != "word" {
		return 0, nil, false
	}
	name := strings.ToLower(toks[k].text)
	if formatWords[name] || typeNames[name] {
		return 0, nil, false
	}
	switch prevWord(toks, k) {
	case "into", "table", "view":
		return 0, nil, false
	}
	closeAt, depth := -1, 0
find:
	for j := i; j < len(toks); j++ {
		if toks[j].kind != "other" {
			continue
		}
		switch toks[j].text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				closeAt = j
				break find
			}
		}
	}
	if closeAt < 0 {
		return 0, nil, false
	}
	if first := nextWord(toks, i); first == "select" || first == "with" {
		return 0, nil, false
	}
	// cte(a, b) as (…) names columns; it does not call anything.
	if as := nextCode(toks, closeAt); as >= 0 && strings.EqualFold(toks[as].text, "as") && nextWord(toks, as) == "(" {
		return 0, nil, false
	}
	args, ok := splitArgs(toks, i+1, closeAt)
	if !ok || len(args) < 2 {
		return 0, nil, false
	}
	return closeAt, args, true
}

// splitArgs cuts toks[lo:hi] at the commas that belong to it, and trims each
// piece. It gives up on an empty argument, which is not worth guessing at.
func splitArgs(toks []sqlToken, lo, hi int) ([]callArg, bool) {
	var cuts []int
	depth := 0
	for j := lo; j < hi; j++ {
		if toks[j].kind != "other" {
			continue
		}
		switch toks[j].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				cuts = append(cuts, j)
			}
		}
	}
	var args []callArg
	from := lo
	for n := 0; n <= len(cuts); n++ {
		to := hi
		if n < len(cuts) {
			to = cuts[n]
		}
		a := callArg{lo: from, hi: to}
		if n > 0 {
			// What follows a comma on its line, and ends it, is said of the
			// argument before.
			q := a.lo
			var comments []sqlToken
			for q < a.hi && toks[q].kind == "space" {
				q++
			}
			for q < a.hi && toks[q].kind == "comment" {
				comments = append(comments, toks[q])
				q++
				for q < a.hi && toks[q].kind == "space" {
					q++
				}
			}
			if len(comments) > 0 && (q >= a.hi || toks[q].kind == "newline") {
				args[n-1].trail = append(args[n-1].trail, comments...)
				a.lo = q
			}
		}
		for a.lo < a.hi && isBlank(toks[a.lo]) {
			a.lo++
		}
		for a.hi > a.lo && isBlank(toks[a.hi-1]) {
			a.hi--
		}
		// A line comment after the argument, on its line, would swallow the
		// comma that is about to follow.
		if q := a.hi; q > a.lo && isLineComment(toks[q-1]) {
			p := q - 1
			for p > a.lo && toks[p-1].kind == "space" {
				p--
			}
			if p > a.lo && toks[p-1].kind != "newline" {
				a.trail = append([]sqlToken{toks[q-1]}, a.trail...)
				a.hi = p
				for a.hi > a.lo && isBlank(toks[a.hi-1]) {
					a.hi--
				}
			}
		}
		if a.hi <= a.lo {
			return nil, false
		}
		args = append(args, a)
		from = to + 1
	}
	return args, true
}

// lineIndent is how far in the line being written starts. A comma and its
// space at the start of it count as indentation: they are where the leading
// commas put the next argument, and the line is still the argument's.
func lineIndent(out []sqlToken) int {
	k := 0
	for j := len(out) - 1; j >= 0; j-- {
		if out[j].kind == "newline" {
			k = j + 1
			break
		}
	}
	w := 0
	if k < len(out) && out[k].kind == "space" {
		w = blankWidth(out[k].text)
		k++
	}
	if k < len(out) && out[k].kind == "other" && out[k].text == "," {
		w++
		if k+1 < len(out) && out[k+1].kind == "space" {
			w += blankWidth(out[k+1].text)
		}
	}
	return w
}

// columnAt is the column toks[idx] starts at.
func columnAt(toks []sqlToken, idx int) int {
	col := 0
	for k := idx - 1; k >= 0; k-- {
		t := toks[k]
		if t.kind == "newline" {
			return col
		}
		if at := strings.LastIndexByte(t.text, '\n'); at >= 0 {
			return col + utf8.RuneCountInString(t.text[at+1:])
		}
		col += blankWidthOrRunes(t)
	}
	return col
}

func blankWidthOrRunes(t sqlToken) int {
	if t.kind == "space" {
		return blankWidth(t.text)
	}
	return utf8.RuneCountInString(t.text)
}

// relativize measures the indentation of an argument's own lines from the
// column it starts at, so that `end` stays under the `case` it closes wherever
// the argument is put.
func relativize(body []sqlToken, from int) []sqlToken {
	out := make([]sqlToken, 0, len(body))
	for k := 0; k < len(body); k++ {
		out = append(out, body[k])
		if body[k].kind == "newline" && k+1 < len(body) && body[k+1].kind == "space" {
			k++
			if w := blankWidth(body[k].text) - from; w > 0 {
				out = append(out, blanks(w))
			}
		}
	}
	return out
}

// indentLines moves the lines of an argument in by n, the blank ones apart.
func indentLines(body []sqlToken, n int) []sqlToken {
	out := make([]sqlToken, 0, len(body)+4)
	for k := 0; k < len(body); k++ {
		out = append(out, body[k])
		if body[k].kind != "newline" {
			continue
		}
		w, at := 0, k+1
		if at < len(body) && body[at].kind == "space" {
			w = blankWidth(body[at].text)
			at++
		}
		if at >= len(body) || body[at].kind == "newline" {
			continue
		}
		out = append(out, blanks(w+n))
		k = at - 1
	}
	return out
}

// leadingCommas moves a comma that ends a line to the start of the next line
// that holds code, one column left of what is there, so that the arguments
// stay where they were. What it counts is the commas it moved.
func leadingCommas(toks []sqlToken) ([]sqlToken, int) {
	moves := map[int]bool{} // comma index
	into := map[int]bool{}  // index of the first token of the line that receives one
	for c, t := range toks {
		if t.kind != "other" || t.text != "," {
			continue
		}
		q := c + 1
		for q < len(toks) && (toks[q].kind == "space" || toks[q].kind == "comment") {
			q++
		}
		if q >= len(toks) || toks[q].kind != "newline" {
			continue
		}
		// The next line that holds code: blank lines and comments are crossed.
		ls := q + 1
		for ls < len(toks) {
			first := -1
			end := ls
			for end < len(toks) && toks[end].kind != "newline" {
				if first < 0 && toks[end].kind != "space" && toks[end].kind != "comment" {
					first = end
				}
				end++
			}
			if first >= 0 {
				if f := toks[first]; f.kind == "other" && (f.text == "," || f.text == ")" || f.text == ";") {
					break
				}
				moves[c], into[ls] = true, true
				break
			}
			ls = end + 1
		}
	}
	if len(moves) == 0 {
		return toks, 0
	}
	out := make([]sqlToken, 0, len(toks)+len(moves))
	for k := 0; k < len(toks); k++ {
		t := toks[k]
		if moves[k] {
			// The blank that was before the comma would end the line.
			if n := len(out); n > 0 && out[n-1].kind == "space" && k+1 < len(toks) && toks[k+1].kind == "newline" {
				out = out[:n-1]
			}
			continue
		}
		if into[k] {
			comma := sqlToken{"other", ","}
			switch {
			case t.kind == "space" && !strings.Contains(t.text, "\t") && blankWidth(t.text) >= 2:
				out = append(out, blanks(blankWidth(t.text)-2), comma, blanks(1))
				continue
			case t.kind == "space" && strings.Contains(t.text, "\t"):
				out = append(out, t, comma, blanks(1))
				continue
			case t.kind == "space":
				out = append(out, comma, blanks(1))
				continue
			}
			out = append(out, comma, blanks(1))
		}
		out = append(out, t)
	}
	return out, len(moves)
}

// openParen is a parenthesis still open while the lines are re-indented.
type openParen struct {
	// indent is the new indentation of the line it is on, delta how far that
	// line moved.
	indent, delta int
	// block: nothing but blanks and comments follow it on its line, so what it
	// holds starts on the next one, and sits one step in from its line.
	block bool
	// shift is how far the lines of a block move, set by its first line.
	shift   int
	shifted bool
}

// reindent puts what a parenthesis holds at the right depth: the lines of a
// block that a parenthesis opens at the end of a line sit one step in from
// that line, and a line that starts with the closing parenthesis goes back to
// it. A block moves as a whole, from its first line, so the indentation inside
// it — a WHERE under its SELECT, the comma of a leading-comma list — stays as
// it was written. Lines outside any parenthesis are not touched: how far a
// clause sits under another is the author's style, not a depth. A parenthesis
// opened in the middle of a line, its arguments lined up under it, carries its
// lines along with its own line and nothing more. What counts is the "other"
// tokens, so a parenthesis in a string or a comment is not one, and a line
// that starts inside a multi-line comment or string is not a line here.
func reindent(toks []sqlToken) ([]sqlToken, int) {
	out := make([]sqlToken, 0, len(toks)+8)
	var stack []openParen
	changes := 0
	curDelta, curIndent := 0, 0
	start := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if start {
			start = false
			w, j := 0, i
			if t.kind == "space" {
				w, j = blankWidth(t.text), i+1
			}
			// A blank line keeps its blanks: they are the trailing-space step's.
			if j < len(toks) && toks[j].kind != "newline" {
				want := w
				if len(stack) > 0 {
					top := &stack[len(stack)-1]
					first := toks[j]
					switch {
					case first.kind == "other" && isCloser(first.text):
						want = top.indent
					case top.block:
						if !top.shifted {
							top.shift, top.shifted = top.indent+wrapIndent-w, true
						}
						want = w + top.shift
					default:
						want = w + top.delta
					}
				}
				want = max(want, 0)
				// A leading comma and its space are indentation, as they are to
				// the wrap (lineIndent): the line is still its argument's.
				curDelta, curIndent = want-w, want
				if first := toks[j]; first.kind == "other" && first.text == "," {
					curIndent++
					if j+1 < len(toks) && toks[j+1].kind == "space" {
						curIndent += blankWidth(toks[j+1].text)
					}
				}
				if want != w {
					changes++
					if want > 0 {
						out = append(out, blanks(want))
					}
				} else if t.kind == "space" {
					out = append(out, t)
				}
				if t.kind == "space" {
					continue
				}
			}
		}
		out = append(out, t)
		switch {
		case t.kind == "newline":
			start = true
		case t.kind == "other" && (t.text == "(" || t.text == "[" || t.text == "{"):
			stack = append(stack, openParen{indent: curIndent, delta: curDelta, block: endsLine(toks, i+1)})
		case t.kind == "other" && isCloser(t.text) && len(stack) > 0:
			stack = stack[:len(stack)-1]
		}
	}
	return out, changes
}

func isCloser(s string) bool { return s == ")" || s == "]" || s == "}" }

// endsLine says whether nothing but blanks and comments lie between toks[i]
// and the end of its line.
func endsLine(toks []sqlToken, i int) bool {
	for ; i < len(toks); i++ {
		switch toks[i].kind {
		case "newline":
			return true
		case "space":
		case "comment":
			if !isLineComment(toks[i]) {
				return false
			}
		default:
			return false
		}
	}
	return false
}
