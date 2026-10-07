package dss

// Tidying a SQL recipe, and reading it for the mistakes that do not fail.
//
// The formatter changes nothing a database could read differently. It works on
// tokens — strings, quoted names, comments and DSS variables are passed
// through untouched — and only ever does three things: the case of the
// language's own words, the whitespace at the end of a line, and tabs in
// indentation. SQL's words are case-insensitive everywhere; a name in quotes
// is not, and is never touched. Re-flowing clauses onto lines would read
// nicer and is left out on purpose: it is where formatters change a query's
// meaning, and a recipe is production code.

import (
	"fmt"
	"regexp"
	"strings"
)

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
func lexSQL(s string) []sqlToken {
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
		case c == '-' && j < len(s) && s[j] == '-':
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
		case isIdentByte(c):
			kind = "word"
			for j < len(s) && isIdentByte(s[j]) {
				j++
			}
		}
		out = append(out, sqlToken{kind, s[i:j]})
		i = j
	}
	return out
}

// FormatSQL tidies a query and says how many changes it made.
func FormatSQL(s string, words KeywordCase) (string, int) {
	body, changes := formatTokens(s, words)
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
func formatTokens(s string, words KeywordCase) (string, int) {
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
				text = ""
			} else {
				text = strings.ReplaceAll(text, "\t", "    ")
			}
		case "comment":
			// A comment's own trailing blanks, on each of its lines.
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

// LintNote is one remark about a query: a line, what is worth a look, and how
// sure the reading is.
type LintNote struct {
	Line    int    `json:"line"`
	Rule    string `json:"rule"`
	Level   string `json:"level"` // "warn" or "info"
	Message string `json:"message"`
}

var (
	selectStar = regexp.MustCompile(`(?i)^\s*select\s+(distinct\s+)?\*\s`)
	joinWord   = regexp.MustCompile(`(?i)\b(inner|left|right|full)?\s*(outer\s+)?join\b`)
	notInSub   = regexp.MustCompile(`(?i)\bnot\s+in\s*\(\s*select\b`)
	unionBare  = regexp.MustCompile(`(?i)\bunion\s+(?:select|\()`)
)

// LintSQL reads a SQL recipe for what runs and is probably not what was
// meant. Each rule is a reading of the text, and says so: they point at a
// line to look at, never at a line that is wrong.
func LintSQL(s string) []LintNote {
	clean := stripComments(s)
	var out []LintNote
	add := func(at int, rule, level, msg string) {
		out = append(out, LintNote{Line: lineAt(clean, at), Rule: rule, Level: level, Message: msg})
	}

	// The final SELECT: the last top-level one, which is what the recipe
	// writes.
	if at := lastTopLevel(clean, "select"); at >= 0 && selectStar.MatchString(clean[at:]) {
		add(at, "select-star", "info",
			"SELECT * en sortie : le schéma de la sortie suit celui des entrées sans qu'on le voie, et une colonne ajoutée en amont arrive sans prévenir.")
	}
	for _, m := range joinWord.FindAllStringIndex(clean, -1) {
		// The optional words before JOIN let the match start on the blank
		// ahead of it; the line is the word's.
		m[0] += len(clean[m[0]:m[1]]) - len(strings.TrimLeft(clean[m[0]:m[1]], " \t\r\n"))
		rest := clean[m[1]:]
		next := len(rest)
		if n := joinWord.FindStringIndex(rest); n != nil {
			next = n[0]
		}
		for _, w := range []string{"where", "group", "order", "union", "having"} {
			if p := findWord(rest[:next], w, false); p >= 0 && p < next {
				next = p
			}
		}
		seg := rest[:next]
		if findWord(seg, "on", false) < 0 && findWord(seg, "using", false) < 0 && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(clean[m[0]:m[1]])), "cross") {
			add(m[0], "join-without-on", "warn",
				"JOIN sans ON ni USING : chaque ligne d'un côté est associée à chaque ligne de l'autre.")
		}
	}
	for _, m := range notInSub.FindAllStringIndex(clean, -1) {
		add(m[0], "not-in-null", "info",
			"NOT IN (SELECT …) ne rend aucune ligne dès que la sous-requête contient un NULL ; NOT EXISTS n'a pas ce piège.")
	}
	for _, m := range unionBare.FindAllStringIndex(clean, -1) {
		add(m[0], "union-distinct", "info",
			"UNION retire les doublons, ce qui coûte un tri ; UNION ALL les garde. À choisir exprès.")
	}
	if at := lastTopLevel(clean, "order"); at >= 0 && lastTopLevel(clean, "limit") < 0 && findWord(clean[at:], "by", false) >= 0 {
		if sel := lastTopLevel(clean, "select"); sel >= 0 && at > sel {
			add(at, "order-in-output", "info",
				"ORDER BY final sans LIMIT : une table n'a pas d'ordre, et la base peut ne pas le garder en l'écrivant.")
		}
	}
	if _, n := formatTokens(s, KeywordsKeep); n > 0 {
		out = append(out, LintNote{Line: 0, Rule: "whitespace", Level: "info",
			Message: fmt.Sprintf("%d espace(s) en fin de ligne ou tabulation(s) : « Formater » les retire.", n)})
	}
	return out
}

func lineAt(s string, at int) int {
	if at < 0 {
		return 0
	}
	if at > len(s) {
		at = len(s)
	}
	return strings.Count(s[:at], "\n") + 1
}
