package dss

// The commas of a select list.
//
// `SELECT a b` is valid SQL — b is a's alias — so a forgotten comma is a
// mistake the database often accepts, and one it rejects only when a third
// word turns up. The rule reads each item of the list as a run of operands and
// says "comma?" where two of them touch. It is sure of it when the alias
// reading cannot hold (a third operand, a word followed by an argument list,
// something after `AS name`), and only suggests it when the two are on
// different lines, which is where a comma is forgotten and an alias is not.

import "strings"

// operandStops are words that never stand for a column or an alias in a select
// item: they join, close or qualify operands, so what follows one is not the
// start of a new item.
var operandStops = wordSet(`
and or not in is like ilike rlike regexp similar between exists any all some
case when then else over partition by order filter within group distinct
interval date time timestamp timestamp_ntz timestamp_ltz timestamp_tz at zone
collate escape asc desc nulls first last rows range groups unbounded preceding
following current row ignore respect except exclude rename replace
`)

// lintSelectList reads the items of a SELECT's list.
func lintSelectList(o *lintOut, b lintBlock) {
	start := b.head()
	end := b.to
	for i := start; i < b.to; i++ {
		if t := b.toks[i]; t.depth == b.depth && (t.lower == "from" || (t.kind == "word" && fromEnds[t.lower])) {
			end = i
			break
		}
	}
	if start >= end {
		return
	}

	// A comma left before the FROM, or two in a row.
	for i := start; i < end; i++ {
		t := b.toks[i]
		if t.depth != b.depth || t.text != "," {
			continue
		}
		if i+1 == end && end < b.to {
			o.add("trailing-comma", "warn",
				"Virgule en trop : elle attend une colonne de plus, et le "+strings.ToUpper(b.toks[end].text)+" qui suit ne l'est pas.", t, t)
		} else if i+1 < end && b.toks[i+1].depth == b.depth && b.toks[i+1].text == "," {
			o.add("double-comma", "warn", "Deux virgules de suite : il manque une colonne entre les deux.", t, b.toks[i+1])
		}
	}

	itemStart := start
	for i := start; i <= end; i++ {
		if i < end && !(b.toks[i].depth == b.depth && b.toks[i].text == ",") {
			continue
		}
		lintItemOperands(o, b, itemStart, i)
		itemStart = i + 1
	}
}

// operand is one thing an item says: a name, a literal or a bracket.
type operand struct {
	last int // token index
	// plain is a bare name or literal: the only operand a newline says
	// anything about. What ends in a bracket or END is often followed by its
	// alias on a line of its own.
	plain bool
	call  bool
}

func lintItemOperands(o *lintOut, b lintBlock, from, to int) {
	var prev *operand
	attach := false // the token before was a `.` or a `:`, so this one belongs to the operand
	asSeen, aliased := false, false
	events := 0

	report := func(a operand, at int, call bool) {
		first, z := b.toks[a.last], b.toks[at]
		sure := call || aliased || events >= 2
		if !sure && !(a.plain && strings.Contains(o.x.s[first.end:z.at], "\n")) {
			return // `a b` on one line: an alias, and a fine one
		}
		level, msg := "info", "Virgule oubliée ? « "+z.text+" » est lu comme l'alias de « "+first.text+" »."
		if sure {
			level, msg = "warn", "Virgule oubliée ? Deux colonnes se suivent sans virgule, et « "+z.text+" » ne peut pas être un alias."
		}
		o.add("missing-comma", level, msg, first, z)
	}

	for i := from; i < to; i++ {
		t := b.toks[i]
		if t.depth != b.depth {
			continue
		}
		word := t.kind == "word"
		switch {
		case attach:
			// `a.b`, `x::int`, `v:path`: the same operand goes on.
			if t.text == ":" {
				continue
			}
			attach = false
			if prev == nil {
				prev = &operand{}
			}
			prev.last, prev.call = i, false
			if t.text == "(" {
				prev.last, prev.plain = skipGroup(b, i), false
				i = prev.last
			}
		case t.text == "." || t.text == ":":
			attach = true
		case word && t.lower == "as":
			asSeen = true
			prev = nil
		case word && t.lower == "end":
			prev = &operand{last: i}
		case word && (t.lower == "null" || t.lower == "true" || t.lower == "false"):
			prev = &operand{last: i}
		case word && operandStops[t.lower]:
			prev = nil
		case t.text == "(":
			// Arguments right after a name are a call, one operand with it.
			if prev != nil && prev.last == i-1 && !prev.call && isNameTok(b.toks[i-1]) {
				prev.call, prev.plain = true, false
				prev.last = skipGroup(b, i)
			} else {
				prev = &operand{last: skipGroup(b, i)}
			}
			i = prev.last
		case isNameTok(t) || t.kind == "string" || isNumberTok(t):
			if asSeen && !aliased {
				aliased = true
				prev = &operand{last: i}
				continue
			}
			if prev != nil {
				events++
				report(*prev, i, i+1 < to && b.toks[i+1].text == "(" && b.toks[i+1].depth == b.depth && isNameTok(t))
			}
			prev = &operand{last: i, plain: true}
		default:
			// An operator, a star: what comes after is not an operand touching
			// one.
			prev = nil
		}
	}
}

// skipGroup is the index of the parenthesis that closes the one at i.
func skipGroup(b lintBlock, i int) int {
	for j := i + 1; j < b.to; j++ {
		if b.toks[j].depth == b.depth && b.toks[j].text == ")" {
			return j
		}
	}
	return b.to - 1
}

func isNameTok(t lintTok) bool {
	switch t.kind {
	case "quoted", "var":
		return true
	case "word":
		return !isNumberTok(t) && !operandStops[t.lower]
	}
	return false
}

func isNumberTok(t lintTok) bool {
	return t.kind == "word" && t.text != "" && t.text[0] >= '0' && t.text[0] <= '9'
}
