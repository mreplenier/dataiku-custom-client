package dss

// Reading SQL for the mistakes that do not fail.
//
// The linter works on tokens and on the shape the parentheses give them, never
// on the raw text: a JOIN inside a string or a comment is not a join, and the
// ON of a subquery is not the ON of the join beside it. It does not parse. Each
// rule is a reading, says so, and points at the words it read — a range of the
// text, so that the page can underline it — never at a line that is "wrong".
// What it cannot decide it stays quiet about: a rule that guessed would be
// believed.

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// LintContext is where the text will run, because the same query is not worth
// the same remark in both: a recipe writes its output somewhere, a console
// query is read once on screen.
type LintContext string

const (
	LintRecipe  LintContext = "recipe"
	LintConsole LintContext = "console"
)

// LintNote is one remark about a query: the words it is about, what is worth a
// look, and how sure the reading is.
type LintNote struct {
	Line int `json:"line"`
	// From and To bound the words, in UTF-16 units of the text that was read:
	// the page indexes its strings that way, and a byte offset would drift
	// from the first accented comment on.
	From    int    `json:"from"`
	To      int    `json:"to"`
	Rule    string `json:"rule"`
	Level   string `json:"level"` // "warn" or "info"
	Message string `json:"message"`
}

// lintTok is a token that means something to SQL, with where it stands: its
// parentheses depth, which is what tells a join's ON from a subquery's.
type lintTok struct {
	kind  string // word, string, quoted, var, op, other
	text  string
	lower string // words only
	at    int    // byte offsets in the text read
	end   int
	depth int
}

// lintStatements cuts the text on ";" and drops blanks and comments. The depth
// starts again at each statement, so that one with an unclosed parenthesis
// does not move the ones after it.
func lintStatements(s string) [][]lintTok {
	var out [][]lintTok
	var cur []lintTok
	depth, at := 0, 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
		}
		cur, depth = nil, 0
	}
	for _, t := range lexSQLOpts(s, true) {
		start := at
		at += len(t.text)
		switch t.kind {
		case "space", "newline", "comment":
			continue
		}
		if t.kind == "other" && t.text == ";" {
			flush()
			continue
		}
		lt := lintTok{kind: t.kind, text: t.text, at: start, end: at}
		if t.kind == "word" {
			lt.lower = strings.ToLower(t.text)
		}
		switch {
		case t.text == "(" && t.kind == "other":
			lt.depth = depth
			depth++
		case t.text == ")" && t.kind == "other":
			if depth > 0 {
				depth--
			}
			lt.depth = depth
		case t.kind == "other" && strings.Contains("<>=!", t.text):
			// An operator is a run of these: "<>" and "!=" are one token, so
			// that a rule about "=" does not read half of one.
			lt.depth = depth
			lt.kind = "op"
			if n := len(cur); n > 0 && cur[n-1].kind == "op" && cur[n-1].end == start {
				cur[n-1].text += t.text
				cur[n-1].end = at
				continue
			}
		default:
			lt.depth = depth
		}
		cur = append(cur, lt)
	}
	flush()
	return out
}

// lintText turns byte offsets into what the page wants: lines, and UTF-16
// units.
type lintText struct {
	s          string
	lineStarts []int
	u16        []int // per byte offset; nil when the text is ASCII
}

func newLintText(s string) *lintText {
	x := &lintText{s: s, lineStarts: []int{0}}
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			x.lineStarts = append(x.lineStarts, i+1)
		}
		if s[i] >= utf8.RuneSelf {
			ascii = false
		}
	}
	if ascii {
		return x
	}
	x.u16 = make([]int, len(s)+1)
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		units := 1
		if r >= 0x10000 {
			units = 2
		}
		for k := 0; k < size; k++ {
			x.u16[i+k] = n
		}
		n += units
		i += size
	}
	x.u16[len(s)] = n
	return x
}

func (x *lintText) off(at int) int {
	if x.u16 == nil {
		return at
	}
	return x.u16[at]
}

func (x *lintText) line(at int) int {
	return sort.Search(len(x.lineStarts), func(i int) bool { return x.lineStarts[i] > at })
}

// lintBlock is one SELECT: the tokens from its keyword up to the parenthesis
// that closes it, a set operator at its own depth, or the end of the
// statement. Its own words are those at its own depth; what is deeper belongs
// to the subqueries and calls inside it.
type lintBlock struct {
	toks     []lintTok
	from, to int
	depth    int
}

var setOperators = wordSet("union intersect except minus")

// fromEnds are the words that close the FROM clause, and the joins before
// them.
var fromEnds = wordSet("where group having qualify order limit window fetch offset union intersect except minus")

func selectBlocks(toks []lintTok) []lintBlock {
	var out []lintBlock
	var open []int // indexes into out, innermost last
	for j, t := range toks {
		for len(open) > 0 {
			b := &out[open[len(open)-1]]
			// SELECT * EXCEPT (…) is a column list, not a set operator.
			if t.depth < b.depth || (t.depth == b.depth && setOperators[t.lower] && toks[j-1].text != "*") {
				b.to = j
				open = open[:len(open)-1]
				continue
			}
			break
		}
		if t.lower == "select" {
			out = append(out, lintBlock{toks: toks, from: j, to: len(toks), depth: t.depth})
			open = append(open, len(out)-1)
		}
	}
	return out
}

// find is the first of its own words that is `word`, or -1.
func (b lintBlock) find(word string) int {
	for i := b.from + 1; i < b.to; i++ {
		if b.toks[i].depth == b.depth && b.toks[i].lower == word {
			return i
		}
	}
	return -1
}

// head is the first token of the select list: past DISTINCT, ALL and TOP n.
func (b lintBlock) head() int {
	i := b.from + 1
	for i < b.to {
		switch b.toks[i].lower {
		case "distinct", "all":
			i++
			continue
		case "top":
			i += 2
			continue
		}
		break
	}
	return i
}

type lintOut struct {
	x     *lintText
	notes []LintNote
}

func (o *lintOut) add(rule, level, msg string, first, last lintTok) {
	o.notes = append(o.notes, LintNote{
		Line: o.x.line(first.at), From: o.x.off(first.at), To: o.x.off(last.end),
		Rule: rule, Level: level, Message: msg,
	})
}

// LintSQL reads SQL for what runs and is probably not what was meant. The
// notes are in the order of the text. The inputs are the tables the query can
// read, for the rule that checks column names; without them that rule is
// silent.
func LintSQL(s string, ctx LintContext, inputs []InputSchema, opts LintOptions) []LintNote {
	o := &lintOut{x: newLintText(s)}
	for _, toks := range lintStatements(s) {
		lintStatement(o, toks, ctx)
	}
	if opts.on("unknown-column") {
		lintColumns(o, s, inputs)
	}
	if ctx == LintRecipe && opts.on("whitespace") {
		lintBlanks(o, s, opts.Format)
	}
	if len(opts.Off) > 0 {
		kept := o.notes[:0]
		for _, n := range o.notes {
			if opts.on(n.Rule) {
				kept = append(kept, n)
			}
		}
		o.notes = kept
	}
	sort.SliceStable(o.notes, func(i, j int) bool { return o.notes[i].From < o.notes[j].From })
	if o.notes == nil {
		return []LintNote{}
	}
	return o.notes
}

func lintStatement(o *lintOut, toks []lintTok, ctx LintContext) {
	recipe := ctx == LintRecipe
	blocks := selectBlocks(toks)

	var lastTop *lintBlock
	for i := range blocks {
		b := blocks[i]
		if b.depth == 0 {
			lastTop = &blocks[i]
			if recipe {
				lintSelectStar(o, b)
			}
		}
		lintJoins(o, b)
		lintCommaJoin(o, b)
		lintSelectList(o, b)
		if recipe {
			lintDistinctJoin(o, b)
			lintLimitWithoutOrder(o, b)
		}
	}
	if recipe && lastTop != nil {
		lintOrderInOutput(o, *lastTop)
	}

	for i, t := range toks {
		switch {
		case t.lower == "not" && i+3 < len(toks) && toks[i+1].lower == "in" && toks[i+2].text == "(" && toks[i+3].lower == "select":
			o.add("not-in-null", "info",
				"NOT IN (SELECT …) ne rend aucune ligne dès que la sous-requête contient un NULL ; NOT EXISTS n'a pas ce piège.",
				t, toks[i+1])
		case t.lower == "union" && !(i+1 < len(toks) && (toks[i+1].lower == "all" || toks[i+1].lower == "distinct")):
			o.add("union-distinct", "info",
				"UNION retire les doublons, ce qui coûte un tri ; UNION ALL les garde. À choisir exprès (UNION DISTINCT le dit).",
				t, t)
		}
	}
	lintNullComparison(o, toks)
	lintWriteWithoutWhere(o, toks)
}

// lintSelectStar: the output of a recipe takes its schema from what it selects.
func lintSelectStar(o *lintOut, b lintBlock) {
	if h := b.head(); h < b.to && b.toks[h].text == "*" && b.toks[h].depth == b.depth {
		o.add("select-star", "info",
			"SELECT * en sortie : le schéma de la sortie suit celui des entrées sans qu'on le voie, et une colonne ajoutée en amont arrive sans prévenir.",
			b.toks[h], b.toks[h])
	}
}

var joinModifiers = wordSet("natural inner left right full outer cross asof semi anti")

// lintJoins pairs each JOIN with the ON, USING or MATCH_CONDITION that gives it
// a condition, last in first out: that is how a join nested in another reads.
// The joins left without one are the ones that pair every row with every row.
// A CROSS or NATURAL join says what it is, and a join to a LATERAL or a table
// function is correlated by its own arguments: neither is reported.
func lintJoins(o *lintOut, b lintBlock) {
	var pending []int
	report := func() {
		for _, p := range pending {
			first := p
			for first > b.from+1 && b.toks[first-1].depth == b.depth && joinModifiers[b.toks[first-1].lower] {
				first--
			}
			o.add("join-without-on", "warn",
				"JOIN sans ON ni USING : chaque ligne d'un côté est associée à chaque ligne de l'autre.",
				b.toks[first], b.toks[p])
		}
		pending = nil
	}
	for i := b.from + 1; i < b.to; i++ {
		t := b.toks[i]
		if t.depth != b.depth || t.kind != "word" {
			continue
		}
		switch {
		case t.lower == "join":
			exempt := false
			for k := i - 1; k > b.from && b.toks[k].depth == b.depth && joinModifiers[b.toks[k].lower]; k-- {
				if l := b.toks[k].lower; l == "cross" || l == "natural" {
					exempt = true
				}
			}
			if i+1 < b.to {
				switch b.toks[i+1].lower {
				case "lateral", "table", "flatten", "unnest":
					exempt = true
				}
			}
			if !exempt {
				pending = append(pending, i)
			}
		case t.lower == "on" || t.lower == "using" || t.lower == "match_condition":
			if n := len(pending); n > 0 {
				pending = pending[:n-1]
			}
		case fromEnds[t.lower]:
			report()
		}
	}
	report()
}

// lintCommaJoin: FROM a, b is a cross join whose condition, if any, is in the
// WHERE. Without a WHERE there is none. A comma before LATERAL or a table
// function is the idiom for unnesting, not a join of two tables.
func lintCommaJoin(o *lintOut, b lintBlock) {
	if b.find("where") >= 0 {
		return
	}
	from := -1
	for i := b.from + 1; i < b.to; i++ {
		t := b.toks[i]
		if t.depth == b.depth && t.lower == "from" && b.toks[i-1].lower != "distinct" {
			from = i
			break
		}
	}
	if from < 0 {
		return
	}
	for i := from + 1; i < b.to; i++ {
		t := b.toks[i]
		if t.depth != b.depth {
			continue
		}
		if fromEnds[t.lower] {
			return
		}
		if t.text != "," || i+1 >= b.to {
			continue
		}
		switch b.toks[i+1].lower {
		case "lateral", "table", "flatten", "unnest":
			continue
		}
		o.add("comma-join", "warn",
			"FROM a, b sans WHERE : chaque ligne d'une table est associée à chaque ligne de l'autre.", t, t)
	}
}

// lintDistinctJoin: DISTINCT over a join is most often there to take back the
// duplicates the join made.
func lintDistinctJoin(o *lintOut, b lintBlock) {
	if b.from+1 >= b.to || b.toks[b.from+1].lower != "distinct" || b.find("join") < 0 {
		return
	}
	o.add("distinct-join", "info",
		"SELECT DISTINCT avec JOIN : le DISTINCT retire aussi les doublons que la jointure a créés, ce qui cache une clé non unique d'un côté.",
		b.toks[b.from+1], b.toks[b.from+1])
}

// lintLimitWithoutOrder: which rows a LIMIT keeps is up to the database.
func lintLimitWithoutOrder(o *lintOut, b lintBlock) {
	if l := b.find("limit"); l >= 0 && b.find("order") < 0 {
		o.add("limit-without-order", "info",
			"LIMIT sans ORDER BY : les lignes gardées ne sont pas toujours les mêmes d'une exécution à l'autre.",
			b.toks[l], b.toks[l])
	}
}

// lintOrderInOutput: the last SELECT is what the recipe writes, and a table
// has no order.
func lintOrderInOutput(o *lintOut, b lintBlock) {
	at := b.find("order")
	if at < 0 || at+1 >= b.to || b.toks[at+1].lower != "by" {
		return
	}
	for _, w := range []string{"limit", "fetch"} {
		if b.find(w) >= 0 {
			return
		}
	}
	for i := b.from + 1; i < b.head(); i++ {
		if b.toks[i].lower == "top" {
			return
		}
	}
	o.add("order-in-output", "info",
		"ORDER BY final sans LIMIT : une table n'a pas d'ordre, et la base peut ne pas le garder en l'écrivant.",
		b.toks[at], b.toks[at+1])
}

// lintNullComparison: = NULL is unknown whatever the other side is, and a row
// whose condition is unknown is not kept. Only in a statement that reads: in
// an UPDATE or a SET, "x = NULL" is an assignment.
func lintNullComparison(o *lintOut, toks []lintTok) {
	switch toks[0].lower {
	case "select", "with", "delete":
	default:
		if toks[0].text != "(" {
			return
		}
	}
	for i, t := range toks {
		if t.kind != "op" || (t.text != "=" && t.text != "==" && t.text != "<>" && t.text != "!=") {
			continue
		}
		first, last := t, t
		switch {
		case i+1 < len(toks) && toks[i+1].lower == "null":
			last = toks[i+1]
		case i > 0 && toks[i-1].lower == "null":
			first = toks[i-1]
		default:
			continue
		}
		o.add("null-comparison", "warn",
			fmt.Sprintf("%s NULL n'est ni vrai ni faux, quel que soit l'autre côté : la ligne n'est jamais gardée. IS NULL / IS NOT NULL font la comparaison.", t.text),
			first, last)
	}
}

// lintWriteWithoutWhere: a DELETE or UPDATE with no condition touches every
// row. A WHERE inside a subquery does not count.
func lintWriteWithoutWhere(o *lintOut, toks []lintTok) {
	verb := toks[0].lower
	if verb != "delete" && verb != "update" {
		return
	}
	for _, t := range toks {
		if t.depth == 0 && t.lower == "where" {
			return
		}
	}
	o.add("write-without-where", "warn",
		strings.ToUpper(verb)+" sans WHERE : toutes les lignes de la table sont concernées.", toks[0], toks[0])
}

// lintBlanks marks what the formatter would take away: the blanks at the end
// of a line, and a tab — each only while the formatter is set to do it.
func lintBlanks(o *lintOut, s string, f FormatOptions) {
	at := 0
	toks := lexSQL(s)
	for i, t := range toks {
		start := at
		at += len(t.text)
		if t.kind != "space" {
			continue
		}
		tok := lintTok{at: start, end: at}
		if i+1 == len(toks) || toks[i+1].kind == "newline" {
			if !f.on("trailing-space") {
				continue
			}
			o.add("whitespace", "info", "Espaces en fin de ligne : « Formater » les retire.", tok, tok)
		} else if strings.Contains(t.text, "\t") && f.on("tabs") {
			o.add("whitespace", "info", "Tabulation : « Formater » la remplace par des espaces.", tok, tok)
		}
	}
}
