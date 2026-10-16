package dss

// Tidying a SQL recipe, and reading it for the mistakes that do not fail.
//
// The formatter changes nothing a database could read differently. It works on
// tokens — strings, quoted names, comments and DSS variables are passed
// through untouched — and each of the things it does can be switched off
// (sqlrules.go): the case of the language's own words, the case of unquoted
// names, the whitespace at the end of a line, tabs in indentation, the end of
// the text, one argument per line in a call, and commas at the start of a line.
// SQL's words and unquoted names are case-insensitive everywhere; a name in
// quotes is not, and is never touched. The clauses themselves are never
// re-flowed: that is where formatters change a query's meaning, and a recipe
// is production code. The layout steps (sqlformatlayout.go) only add or take
// away blanks around the tokens, and move a comma across them.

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
using lateral intersect except nulls window filter within insert into values update set
delete merge create table view drop alter truncate rows unbounded preceding following
temporary transient recursive if natural rlike regexp for any some of to tablesample minus
current_date current_time current_timestamp localtime localtimestamp`)

// formatFuncs are the functions written in the keywords' case, when followed
// by a parenthesis.
var formatFuncs = wordSet(`count sum avg min max coalesce nullif cast round floor ceil abs
upper lower trim ltrim rtrim length substr substring concat replace row_number rank
dense_rank lag lead first_value last_value nvl iff greatest least date_trunc dateadd
datediff to_date to_char to_number extract current_date current_timestamp try_cast`)

// typeNames are the names of data types. They are words of the language only
// after `::` or `as`: elsewhere, text, date or number is as likely a column.
var typeNames = wordSet(`int integer bigint smallint tinyint byteint float float4 float8 double
real decimal numeric number dec varchar char character string text binary varbinary boolean
bool date datetime time timestamp timestamp_ntz timestamp_ltz timestamp_tz variant object
array geography geometry`)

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
	body, laid := layoutSQL(body, opts)
	changes += laid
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

// formatTokens is the formatting itself, without the layout and the final
// newline: what it counts are changes made inside the text.
func formatTokens(s string, opts FormatOptions) (string, int) {
	toks := lexSQL(s)
	changes := 0
	var ctx nameContext
	var b strings.Builder
	for i, t := range toks {
		text := t.text
		switch t.kind {
		case "word":
			text = formatWord(toks, i, &ctx, opts)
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
		ctx.advance(toks, i)
		if text != t.text {
			changes++
		}
		b.WriteString(text)
	}
	return b.String(), changes
}

// nameContext follows what the formatter must not recase around a word: a
// name is case-insensitive when unquoted, but these are not names.
//
//   - A path into semi-structured data (`col:Key.Sub[0]`): Snowflake reads its
//     keys with their case.
//   - A stage path (`@stage/Dir/File.csv`): files are as case-sensitive as the
//     storage under them.
//   - What sits in backticks or brackets: another engine's quoted name.
//   - The word after `::`, which is a type.
type nameContext struct {
	json, stage, backtick bool
	brackets              int
	afterCast             bool
}

// protects says whether a word is out of reach of the case steps.
func (c *nameContext) protects(word string) bool {
	if c.json || c.stage || c.backtick || c.brackets > 0 {
		return true
	}
	// 1E5, 0xFF: a number is not a name.
	return word != "" && word[0] >= '0' && word[0] <= '9'
}

// advance moves the context past toks[i], for the token that follows.
func (c *nameContext) advance(toks []sqlToken, i int) {
	t := toks[i]
	c.afterCast = false
	switch t.kind {
	case "word", "quoted":
		// A path goes on through its keys.
	case "string", "var":
		c.json = false
	case "other":
		switch t.text {
		case "`":
			c.backtick = !c.backtick
			c.json = false
		case "[":
		case "]":
			if c.brackets > 0 {
				c.brackets--
			}
		case ".":
		case "@":
			c.stage, c.json = true, false
		case ":":
			prev := i > 0 && toks[i-1].kind == "other" && toks[i-1].text == ":"
			next := i+1 < len(toks) && toks[i+1].kind == "other" && toks[i+1].text == ":"
			c.json = !prev && !next
			c.afterCast = prev
		case ",", ";", "(", ")":
			c.json, c.stage = false, false
		default:
			c.json = false
		}
		if t.text == "[" {
			c.brackets++
		}
	default:
		c.json, c.stage = false, false
	}
}

// formatWord is a word as the formatter writes it: the language's own words in
// the chosen case, the names of columns and tables in lower case, and
// everything it cannot be sure of as it was written.
func formatWord(toks []sqlToken, i int, ctx *nameContext, opts FormatOptions) string {
	text := toks[i].text
	if ctx.protects(text) {
		return text
	}
	lower := strings.ToLower(text)
	if isLanguageWord(toks, i, lower, ctx) {
		switch opts.Keywords {
		case KeywordsUpper:
			return strings.ToUpper(text)
		case KeywordsLower:
			return lower
		}
		return text
	}
	// A call to a function the formatter does not know, or a type the person
	// invented: its case is theirs.
	if i+1 < len(toks) && toks[i+1].text == "(" || ctx.afterCast {
		return text
	}
	if opts.on("lowercase-names") {
		return lower
	}
	return text
}

// isLanguageWord says whether a word is SQL's own here rather than a name.
func isLanguageWord(toks []sqlToken, i int, lower string, ctx *nameContext) bool {
	if formatWords[lower] {
		return true
	}
	if formatFuncs[lower] && nextNonSpace(toks, i) == "(" {
		return true
	}
	prev := prevWord(toks, i)
	switch {
	case typeNames[lower] && (ctx.afterCast || prev == "as"):
		return true
	case lower == "replace" && prev == "or":
		return true
	case lower == "matched" && (prev == "not" || prev == "when"):
		return true
	case lower == "row" && prev == "current":
		return true
	case lower == "current" && nextWord(toks, i) == "row":
		return true
	case (lower == "first" || lower == "last") && prev == "nulls":
		return true
	}
	return false
}

// prevWord and nextWord are the neighbouring token that is not a blank or a
// comment, lower-cased.
func prevWord(toks []sqlToken, i int) string {
	for j := i - 1; j >= 0; j-- {
		if k := toks[j].kind; k != "space" && k != "newline" && k != "comment" {
			return strings.ToLower(toks[j].text)
		}
	}
	return ""
}

func nextWord(toks []sqlToken, i int) string {
	if j := nextCode(toks, i); j >= 0 {
		return strings.ToLower(toks[j].text)
	}
	return ""
}

// nextCode is the index of the token after toks[i] that is not a blank or a
// comment, or -1.
func nextCode(toks []sqlToken, i int) int {
	for j := i + 1; j < len(toks); j++ {
		if k := toks[j].kind; k != "space" && k != "newline" && k != "comment" {
			return j
		}
	}
	return -1
}

func nextNonSpace(toks []sqlToken, i int) string {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].kind != "space" {
			return toks[j].text
		}
	}
	return ""
}
