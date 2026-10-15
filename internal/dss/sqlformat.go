package dss

// Tidying a SQL recipe, and reading it for the mistakes that do not fail.
//
// The formatter changes nothing a database could read differently. It works on
// tokens — strings, quoted names, comments and DSS variables are passed
// through untouched — and only ever does a few things, each of which the
// person can switch off (sqlrules.go): the case of the language's own words,
// the whitespace at the end of a line, tabs in indentation, and the end of
// the text. SQL's words are case-insensitive everywhere; a name in quotes
// is not, and is never touched. Re-flowing clauses onto lines would read
// nicer and is left out on purpose: it is where formatters change a query's
// meaning, and a recipe is production code.

import "strings"

// KeywordCase is how the formatter writes SQL's words.
type KeywordCase string

const (
	KeywordsUpper KeywordCase = "upper"
	KeywordsLower KeywordCase = "lower"
	KeywordsKeep  KeywordCase = ""
)

// formatWords are the words whose case is the language's, not the author's.
// Reserved words only: a word that is also a common column name — date,
// first, last, row, range — is left as written, since unquoted it is a name
// as often as a keyword and the formatter does not parse.
var formatWords = wordSet(`select from where group by order having join inner left right full
outer cross on as and or not in exists between like ilike is null case when then else end
union all distinct limit offset with over partition asc desc true false interval qualify
using lateral intersect except nulls window filter within`)

// formatFuncs are the functions written in the keywords' case, when followed
// by a parenthesis.
var formatFuncs = wordSet(`count sum avg min max coalesce nullif cast round floor ceil abs
upper lower trim ltrim rtrim length substr substring concat replace row_number rank
dense_rank lag lead first_value last_value nvl iff greatest least date_trunc dateadd
datediff to_date to_char to_number extract current_date current_timestamp`)

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// sqlToken is a piece of SQL text, with what it is.
type sqlToken struct {
	kind string // word, string, quoted, comment, var, space, newline, other
	text string
}

// lexSQL cuts SQL into tokens, exactly: joined back, they are the text.
func lexSQL(s string) []sqlToken { return lexSQLOpts(s, false) }

// lexSQLOpts is lexSQL, and `slashComments` reads // to the end of the line as
// a comment, as Snowflake does. The formatter leaves it off: it only ever
// touches words and blanks, and a // that is not a comment in the engine at
// hand would have its words recased for nothing. The linter turns it on,
// because reading a commented-out query as live is the worse mistake.
func lexSQLOpts(s string, slashComments bool) []sqlToken {
	var out []sqlToken
	i := 0
	for i < len(s) {
		c := s[i]
		j := i + 1
		kind := "other"
		switch {
		case c == '\n':
			kind = "newline"
		case c == ' ' || c == '\t' || c == '\r':
			kind = "space"
			for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r') {
				j++
			}
		case (c == '-' && j < len(s) && s[j] == '-') || (slashComments && c == '/' && j < len(s) && s[j] == '/'):
			kind = "comment"
			for j < len(s) && s[j] != '\n' {
				j++
			}
		case c == '/' && j < len(s) && s[j] == '*':
			kind = "comment"
			if end := strings.Index(s[i+2:], "*/"); end >= 0 {
				j = i + 2 + end + 2
			} else {
				j = len(s)
			}
		case c == '$' && j < len(s) && s[j] == '{':
			kind = "var"
			if end := strings.IndexByte(s[i:], '}'); end >= 0 {
				j = i + end + 1
			} else {
				j = len(s)
			}
		case c == '$' && j < len(s) && s[j] == '$':
			// Snowflake's dollar-quoted string: a body of JavaScript or Python
			// holds words that are nobody's SQL.
			kind = "string"
			if end := strings.Index(s[i+2:], "$$"); end >= 0 {
				j = i + 2 + end + 2
			} else {
				j = len(s)
			}
		case c == '\'' || c == '"':
			kind = "string"
			if c == '"' {
				kind = "quoted"
			}
			for j < len(s) {
				if s[j] == c {
					if j+1 < len(s) && s[j+1] == c {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
		case isIdentByte(c) || c >= 0x80:
			// The bytes of a multi-byte letter belong to the word: année is one
			// name, not "ann" and two stray bytes that let "on" be read out of
			// the end of "éon".
			kind = "word"
			for j < len(s) && (isIdentByte(s[j]) || s[j] >= 0x80) {
				j++
			}
		}
		out = append(out, sqlToken{kind, s[i:j]})
		i = j
	}
	return out
}

// FormatSQL tidies a query and says how many changes it made.
func FormatSQL(s string, opts FormatOptions) (string, int) {
	body, changes := formatTokens(s, opts)
	if !opts.on("final-newline") {
		return body, changes
	}
	out := strings.TrimRight(body, "\n") + "\n"
	if strings.TrimSpace(out) == "" {
		out = ""
	}
	if out != body {
		changes++
	}
	return out, changes
}

// formatTokens is the formatting itself, without the final newline: what it
// counts are changes made inside the text.
func formatTokens(s string, opts FormatOptions) (string, int) {
	words := opts.Keywords
	toks := lexSQL(s)
	changes := 0
	var b strings.Builder
	for i, t := range toks {
		text := t.text
		switch t.kind {
		case "word":
			lower := strings.ToLower(text)
			isFunc := formatFuncs[lower] && nextNonSpace(toks, i) == "("
			if words != KeywordsKeep && (formatWords[lower] || isFunc) {
				if words == KeywordsUpper {
					text = strings.ToUpper(text)
				} else {
					text = lower
				}
			}
		case "space":
			// Nothing at the end of a line, and spaces rather than tabs.
			if i+1 == len(toks) || toks[i+1].kind == "newline" {
				if opts.on("trailing-space") {
					text = ""
				}
			} else if opts.on("tabs") {
				text = strings.ReplaceAll(text, "\t", "    ")
			}
		case "comment":
			// A comment's own trailing blanks, on each of its lines.
			if !opts.on("trailing-space") {
				break
			}
			lines := strings.Split(text, "\n")
			for k := range lines {
				lines[k] = strings.TrimRight(lines[k], " \t\r")
			}
			text = strings.Join(lines, "\n")
		}
		if text != t.text {
			changes++
		}
		b.WriteString(text)
	}
	return b.String(), changes
}

func nextNonSpace(toks []sqlToken, i int) string {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].kind != "space" {
			return toks[j].text
		}
	}
	return ""
}
