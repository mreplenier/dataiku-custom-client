package dss

// What an expression of a SELECT list reads, and what kind of computation it is.
//
// A column is often not a column but a function of several: a ratio of two sums,
// a CASE over three flags, a date cut to the month. The trail follows every
// column such an expression reads, and for that the one thing that has to be
// right is which words *are* columns. A column list that includes `varchar`
// after `::`, or `month` in `DATE_TRUNC(month, d)`, sends the trail looking for
// a column that does not exist and ends in an impasse nobody can act on.

import (
	"regexp"
	"strings"
)

// exprRef is a column an expression reads, with where it was written (byte
// offsets in the expression).
type exprRef struct {
	ColumnRef
	at, to int
}

// exprScan is what one expression says about itself.
type exprScan struct {
	refs []exprRef
	// subs are the bracketed queries inside it — `(SELECT MAX(x) FROM t)` — as
	// the text they hold and where it starts. Their words are not this
	// expression's columns; they belong to a query of their own.
	subs []exprSub

	over  bool
	cased bool
	calls []string
}

type exprSub struct {
	text string
	at   int
}

// dateFunctions take a part of a date as their first argument, written bare:
// `DATE_TRUNC(month, d)`, `DATEDIFF(day, a, b)`, `EXTRACT(YEAR FROM d)`.
var dateFunctions = wordSet(`date_trunc datediff dateadd timestampadd timestampdiff
timestamp_add timestamp_diff date_part datepart extract last_day timediff timeadd
time_slice trunc date_add date_sub datetime_trunc timestamp_trunc`)

var dateParts = wordSet(`year years quarter quarters month months week weeks day days
hour hours minute minutes second seconds millisecond milliseconds microsecond
microseconds nanosecond nanoseconds dayofweek dayofyear dayofmonth weekofyear
yearofweek yearofweekiso weekiso dow doy epoch epoch_second epoch_millisecond
yy yyyy qq mm dd hh mi ss ms ns mon dy wk`)

// aggregateFunctions collapse several rows into one value. A column that is
// "agrégé" is a different fact from one that is "calculé": it no longer has the
// grain of the table it was read from.
var aggregateFunctions = wordSet(`sum count avg min max median listagg array_agg
object_agg any_value stddev stddev_pop stddev_samp variance var_pop var_samp corr
covar_pop covar_samp mode approx_count_distinct approx_percentile percentile_cont
percentile_disc bool_and bool_or boolor_agg booland_agg bitand_agg bitor_agg
string_agg group_concat count_if hll hll_estimate arrayagg first_value_agg
max_by min_by`)

// scanExpression reads the columns out of an expression.
//
// A name is not a column when it is: a keyword or a number; a function (followed
// by an opening bracket); the word after AS or OVER (an alias, a type, a
// window); the type after `::`; a path into a variant after a single `:`; the
// date part that opens a date function; a variable, `${VAR}` or `$name`; or
// anything inside a bracketed query, which is returned apart in subs.
func scanExpression(s string) exprScan {
	var out exprScan
	previous := ""
	// Where the opening bracket of the last function call ended: a date part is
	// only a date part when it is the first thing inside one.
	callName, callInner := "", -1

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
		case s[i] == '$':
			// `${VAR}` is text DSS writes in before the query runs, and
			// `$name` a Snowflake session variable: neither is a column.
			// `${DB}.${SCHEMA}.BLANK_TO_NULL(x)` is a function in a schema
			// named by variables, and the dot after one goes with it, so
			// that what follows reads as the call it is.
			i++
			if i < len(s) && s[i] == '{' {
				if end := strings.IndexByte(s[i:], '}'); end >= 0 {
					i += end + 1
				}
				for i < len(s) && s[i] == '.' {
					i++
				}
			} else {
				for i < len(s) && isIdentByte(s[i]) {
					i++
				}
			}
			previous = ""
		case s[i] == '(':
			if sub, ok := subqueryAt(s, i); ok {
				out.subs = append(out.subs, exprSub{text: s[i+1 : i+len(sub)-1], at: i + 1})
				i += len(sub)
				previous = ""
				continue
			}
			i++
		case s[i] == '"' || isIdentByte(s[i]) && !(s[i] >= '0' && s[i] <= '9'):
			start := i
			parts := splitQualifiedPrefix(s[i:])
			if parts.length == 0 {
				i++
				continue
			}
			i += parts.length
			names := parts.parts
			last := names[len(names)-1]
			lower := strings.ToLower(last)

			// A name followed by ( is a call, and its own name is not a column.
			rest := strings.TrimLeft(s[i:], " \t\n\r")
			if strings.HasPrefix(rest, "(") {
				isType := previous == "as" || strings.HasSuffix(strings.TrimRight(s[:start], " \t\n\r"), "::")
				previous = lower
				// `OVER (…)` reads like a call and is the mark of a window.
				if lower == "over" {
					out.over = true
					continue
				}
				if !isType {
					out.calls = append(out.calls, lower)
					callName, callInner = lower, i+(len(s[i:])-len(rest))+1
				}
				continue
			}
			after := previous
			previous = lower
			switch lower {
			case "over":
				out.over = true
			case "case":
				out.cased = true
			}
			if isKeyword(last) || after == "as" || after == "over" {
				continue
			}
			before := strings.TrimRight(s[:start], " \t\n\r")
			if strings.HasSuffix(before, "::") {
				continue // a type
			}
			if strings.HasSuffix(before, ":") {
				continue // a path into a variant
			}
			if len(names) == 1 && callInner >= 0 && dateFunctions[callName] && dateParts[lower] &&
				strings.TrimSpace(s[callInner:start]) == "" {
				continue
			}
			ref := exprRef{ColumnRef: ColumnRef{Column: last}, at: start, to: i}
			if len(names) >= 2 {
				ref.Qualifier = names[len(names)-2]
			}
			out.refs = append(out.refs, ref)
		default:
			i++
		}
	}
	return out
}

// subqueryAt says whether the bracket at i opens a query, and returns the text
// from the bracket to the one closing it.
func subqueryAt(s string, i int) (string, bool) {
	inner := strings.TrimLeft(s[i+1:], " \t\n\r")
	if !hasWordPrefix(inner, "select") && !hasWordPrefix(inner, "with") {
		return "", false
	}
	end := matchParen(s[i:])
	if end < 0 {
		return "", false
	}
	return s[i : i+end+1], true
}

var castTail = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\s*\(\s*[0-9]+(\s*,\s*[0-9]+)?\s*\))?$`)

// exprKind says what sort of computation an expression is, in the order a
// reader would care about: a window function, an aggregate, a condition, a
// function, a conversion, and failing all of those, plain arithmetic or
// concatenation. Only the first that applies is given — a SUM inside a CASE is
// one computation in two words, and the most telling is the grain it changes.
func exprKind(expr string, scan exprScan) string {
	e := strings.TrimSpace(expr)
	if scan.over {
		return "window"
	}
	for _, c := range scan.calls {
		if aggregateFunctions[c] {
			return "agg"
		}
	}
	if scan.cased {
		return "case"
	}
	if isCast(e) {
		return "cast"
	}
	if len(scan.calls) > 0 {
		return "func"
	}
	return "expr"
}

// isCast says the expression only changes the type of one column.
func isCast(e string) bool {
	lower := strings.ToLower(e)
	for _, fn := range []string{"cast", "try_cast"} {
		if strings.HasPrefix(lower, fn+"(") {
			if end := matchParen(e[len(fn):]); end >= 0 && len(fn)+end == len(e)-1 {
				return len(scanExpression(e).refs) == 1
			}
		}
	}
	if at := strings.Index(e, "::"); at > 0 {
		if _, ok := plainRef(e[:at]); ok && castTail.MatchString(strings.TrimSpace(e[at+2:])) {
			return true
		}
	}
	return false
}
