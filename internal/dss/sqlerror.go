package dss

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrorPlace is where a database's error points, in the text that was typed.
//
// A database speaks of the text it received, and that is not the text on
// screen: the variables are replaced, the comments are out, and the query sits
// inside the wrapper that limits its rows — or is one statement of a script
// joined to the others. The place it names is read back through each of those
// steps, and where one of them cannot be crossed the answer says so instead of
// marking the nearest word.
type ErrorPlace struct {
	Marks []ErrorMark `json:"marks,omitempty"`
	// Note says what the marks are, or — with none — where the reading
	// stopped.
	Note string `json:"note"`
}

// ErrorMark is a stretch of the typed text, in UTF-16 units as the page
// indexes its strings (see LintNote).
type ErrorMark struct {
	Line int `json:"line"`
	From int `json:"from"`
	To   int `json:"to"`
}

// RunText is what a run sent, with what it takes to read it back.
type RunText struct {
	Typed       string
	Vars        VarSources
	Substituted string // Typed with its variables replaced, as the run did it
	SQL         string // what went to the database
	// Sent are the statements of Substituted that SQL holds, in order,
	// 0-based: all of them for a script, the chosen one otherwise.
	Sent []int
}

var (
	// Snowflake: "syntax error line 3 at position 12 unexpected 'FORM'." The
	// line is 1-based, the position a 0-based column in characters.
	posLineAt = regexp.MustCompile(`(?i)\bline (\d+) at position (\d+)`)
	// BigQuery: "… at [3:13]", both 1-based.
	posBracket = regexp.MustCompile(`at \[(\d+):(\d+)\]`)
	// PostgreSQL and those built on it: "Position: 45", 1-based characters
	// into the whole query.
	posAbsolute = regexp.MustCompile(`(?i)\bposition: ?(\d+)`)

	// What the place holds, when the message says: a check that the place was
	// read right, and the length of the mark.
	quotedToken = []*regexp.Regexp{
		regexp.MustCompile(`unexpected '((?:[^']|'')*)'`),
		regexp.MustCompile(`at or near "((?:[^"]|"")*)"`),
	}
	// Names the message is about. Without a position, they are looked for in
	// the text.
	quotedName = []*regexp.Regexp{
		regexp.MustCompile(`(?i)invalid identifier '((?:[^']|'')+)'`),
		regexp.MustCompile(`(?i)(?:object|table|view|schema|database) '((?:[^']|'')+)' does not exist`),
		regexp.MustCompile(`(?i)(?:column|relation|table) "((?:[^"]|"")+)" does not exist`),
	}
)

// LocateError reads a database's error message for the place it names, and
// finds that place in what was typed. Nil when the message names no place at
// all: the message is then all there is to say.
func LocateError(rt RunText, message string) *ErrorPlace {
	token, name := "", ""
	for _, re := range quotedToken {
		if m := re.FindStringSubmatch(message); m != nil {
			token = strings.NewReplacer("''", "'", `""`, `"`).Replace(m[1])
			break
		}
	}
	for _, re := range quotedName {
		if m := re.FindStringSubmatch(message); m != nil {
			name = strings.NewReplacer("''", "'", `""`, `"`).Replace(m[1])
			break
		}
	}
	look := token
	if look == "" {
		look = name
	}

	// Each reading of the position is a candidate: a script's line may count
	// from the start of the whole text or of the statement that failed, and
	// the message does not say which.
	var cands []int
	switch {
	case posLineAt.MatchString(message):
		m := posLineAt.FindStringSubmatch(message)
		line, _ := strconv.Atoi(m[1])
		col, _ := strconv.Atoi(m[2])
		cands = lineCandidates(rt, line, col)
	case posBracket.MatchString(message):
		m := posBracket.FindStringSubmatch(message)
		line, _ := strconv.Atoi(m[1])
		col, _ := strconv.Atoi(m[2])
		cands = lineCandidates(rt, line, col-1)
	case posAbsolute.MatchString(message):
		m := posAbsolute.FindStringSubmatch(message)
		n, _ := strconv.Atoi(m[1])
		if n >= 1 && n-1 <= utf8.RuneCountInString(rt.SQL) {
			cands = []int{len(string([]rune(rt.SQL)[:n-1]))}
		}
	default:
		if name == "" {
			return nil
		}
		return findName(rt.Typed, name)
	}
	if len(cands) == 0 {
		return &ErrorPlace{Note: "La position donnée par la base est hors du texte envoyé : elle n'est pas marquée."}
	}

	sm, why := readBack(rt)
	if sm == nil {
		return &ErrorPlace{Note: why}
	}
	type hit struct {
		mark ErrorMark
		note string
	}
	var hits []hit
	seen := map[[2]int]bool{}
	mismatch, outside := false, false
	for _, p := range cands {
		end, ok := spanAt(rt.SQL, p, look)
		if !ok {
			mismatch = true
			continue
		}
		mark, note, ok := sm.mark(p, end)
		if !ok {
			outside = true
			continue
		}
		if key := [2]int{mark.From, mark.To}; !seen[key] {
			seen[key] = true
			hits = append(hits, hit{mark, note})
		}
	}
	switch {
	case len(hits) == 1:
		note := fmt.Sprintf("Ligne %d", hits[0].mark.Line)
		if hits[0].note != "" {
			note += ", " + hits[0].note
		}
		return &ErrorPlace{Marks: []ErrorMark{hits[0].mark}, Note: note + "."}
	case len(hits) > 1:
		return &ErrorPlace{Note: "La base donne une ligne sans dire de quelle instruction du script elle compte : plusieurs places sont possibles, aucune n'est marquée."}
	case outside:
		return &ErrorPlace{Note: "La base désigne ce que dku ajoute autour de la requête pour en limiter les lignes, pas le texte tapé : rien n'est marqué."}
	case mismatch:
		return &ErrorPlace{Note: fmt.Sprintf("À la position donnée par la base, le texte envoyé ne porte pas « %s » : la place n'est pas marquée.", look)}
	}
	return nil
}

// lineCandidates turns a line and a 0-based column into offsets of SQL: from
// its start, and from the start of each statement it holds when there are
// several.
func lineCandidates(rt RunText, line, col int) []int {
	bases := []int{0}
	if len(rt.Sent) > 1 {
		if starts, ok := statementStarts(rt); ok {
			bases = append(bases, starts[1:]...)
		}
	}
	var out []int
	for _, base := range bases {
		at := base
		for l := 1; l < line; l++ {
			nl := strings.IndexByte(rt.SQL[at:], '\n')
			if nl < 0 {
				at = -1
				break
			}
			at += nl + 1
		}
		if at < 0 {
			continue
		}
		if p, ok := runeOffset(rt.SQL, at, col); ok {
			out = append(out, p)
		}
	}
	return out
}

// runeOffset is the byte offset `n` characters after `from`, staying on its
// line.
func runeOffset(s string, from, n int) (int, bool) {
	if n < 0 {
		return 0, false
	}
	at := from
	for k := 0; k < n; k++ {
		if at >= len(s) || s[at] == '\n' {
			return 0, false
		}
		_, size := utf8.DecodeRuneInString(s[at:])
		at += size
	}
	return at, at <= len(s)
}

// spanAt is where the mark that starts at p ends. With the words the message
// quotes, they must be there — in any case, and with or without the double
// quotes of a quoted name, since Snowflake reports names upper-cased and
// bare — or the place was not read right. Without them, the mark is the word
// at p.
func spanAt(s string, p int, look string) (int, bool) {
	if look == "<EOF>" {
		return p, strings.TrimSpace(s[p:]) == "" || strings.HasPrefix(strings.TrimSpace(s[p:]), ")")
	}
	if look != "" {
		i := p
		for _, r := range look {
			for i < len(s) && s[i] == '"' && r != '"' {
				i++
			}
			c, size := utf8.DecodeRuneInString(s[i:])
			if i >= len(s) || !strings.EqualFold(string(c), string(r)) {
				return 0, false
			}
			i += size
		}
		if i < len(s) && s[i] == '"' {
			i++
		}
		return i, true
	}
	if p >= len(s) {
		return p, true
	}
	i := p
	for i < len(s) && (isIdentByte(s[i]) || s[i] >= utf8.RuneSelf) {
		i++
	}
	if i == p {
		_, size := utf8.DecodeRuneInString(s[p:])
		i += size
	}
	return i, true
}

// sentMap is the way back from SQL to the typed text.
type sentMap struct {
	rt     RunText
	typed  *lintText
	sqlAt  []int // where each sent statement starts in SQL
	sqlEnd []int
	cutAt  []int // and in the comment-free text
	// from is, for each byte of the comment-free text, its offset in Typed;
	// a byte of a variable's value holds -1-k, k the index in vars.
	from []int
	vars [][2]int
}

// readBack rebuilds what was sent from what was typed, keeping where every
// byte came from, and checks the rebuilt text against the real one: a step
// of the run that this does not reproduce shows up as a difference, and the
// answer is then that the place cannot be read back — never a mark that is
// off by what that step changed.
func readBack(rt RunText) (*sentMap, string) {
	const lost = "Le texte envoyé ne se relit pas sur le texte tapé : la place n'est pas marquée."
	var sub strings.Builder
	var from []int
	var vars [][2]int
	at := 0
	for _, m := range varPattern.FindAllStringIndex(rt.Typed, -1) {
		for i := at; i < m[0]; i++ {
			from = append(from, i)
		}
		sub.WriteString(rt.Typed[at:m[0]])
		// One occurrence expanded alone is what the run made of it: the
		// later passes of Substitute only ever work inside a value.
		value, _, missing := Substitute(rt.Typed[m[0]:m[1]], rt.Vars)
		if len(missing) > 0 {
			return nil, lost
		}
		k := len(vars)
		vars = append(vars, [2]int{m[0], m[1]})
		for range len(value) {
			from = append(from, -1-k)
		}
		sub.WriteString(value)
		at = m[1]
	}
	for i := at; i < len(rt.Typed); i++ {
		from = append(from, i)
	}
	sub.WriteString(rt.Typed[at:])
	if sub.String() != rt.Substituted {
		return nil, lost
	}
	cut, idx := stripCommentsAt(rt.Substituted, true)
	sm := &sentMap{rt: rt, typed: newLintText(rt.Typed), vars: vars, from: make([]int, len(cut))}
	for i, j := range idx {
		sm.from[i] = from[j]
	}

	stmts := SplitStatements(rt.Substituted)
	cutStarts := make([]int, len(stmts))
	pos := 0
	for k, st := range stmts {
		i := strings.Index(cut[pos:], st.SQL)
		if i < 0 {
			return nil, lost
		}
		cutStarts[k] = pos + i
		pos += i + len(st.SQL)
	}
	pos = 0
	for _, k := range rt.Sent {
		if k < 0 || k >= len(stmts) {
			return nil, lost
		}
		i := strings.Index(rt.SQL[pos:], stmts[k].SQL)
		if i < 0 {
			return nil, lost
		}
		sm.sqlAt = append(sm.sqlAt, pos+i)
		sm.sqlEnd = append(sm.sqlEnd, pos+i+len(stmts[k].SQL))
		sm.cutAt = append(sm.cutAt, cutStarts[k])
		pos += i + len(stmts[k].SQL)
	}
	return sm, ""
}

// statementStarts is where each sent statement starts in SQL, as the database
// counts it: after the join of the one before, so with the wrapper of the
// last one included.
func statementStarts(rt RunText) ([]int, bool) {
	sm, _ := readBack(rt)
	if sm == nil {
		return nil, false
	}
	starts := []int{0}
	for k := 1; k < len(sm.sqlAt); k++ {
		j := strings.Index(rt.SQL[sm.sqlEnd[k-1]:], ";\n")
		if j < 0 {
			return nil, false
		}
		starts = append(starts, sm.sqlEnd[k-1]+j+2)
	}
	return starts, true
}

// mark is the stretch of Typed that bytes [p, end) of SQL came from. A
// stretch that falls in a variable's value is the variable, said; one that
// falls outside every statement is the wrapper's, and not marked.
func (sm *sentMap) mark(p, end int) (ErrorMark, string, bool) {
	k := -1
	for i := range sm.sqlAt {
		if p >= sm.sqlAt[i] && p <= sm.sqlEnd[i] {
			k = i
			break
		}
		// Past the end with only blanks between: the wrapper's closing
		// parenthesis, where a query that stops short is found out. It is
		// the query's end that is wrong, not the wrapper.
		if p > sm.sqlEnd[i] && strings.TrimSpace(sm.rt.SQL[sm.sqlEnd[i]:p]) == "" {
			k, p, end = i, sm.sqlEnd[i], sm.sqlEnd[i]
			break
		}
	}
	if k < 0 {
		return ErrorMark{}, "", false
	}
	// A place at the very end of a statement — where Snowflake puts an
	// unexpected end — is about what comes last in it.
	atEnd := p == sm.sqlEnd[k]
	if atEnd {
		if p == sm.sqlAt[k] {
			return ErrorMark{}, "", false
		}
		p--
		for p > sm.sqlAt[k] && (sm.rt.SQL[p] == ' ' || sm.rt.SQL[p] == '\n') {
			p--
		}
		start := p
		for start > sm.sqlAt[k] && isIdentByte(sm.rt.SQL[start-1]) {
			start--
		}
		p, end = start, p+1
	}
	if end > sm.sqlEnd[k] {
		end = sm.sqlEnd[k]
	}
	if end <= p {
		end = p + 1
	}
	a := sm.from[sm.cutAt[k]+(p-sm.sqlAt[k])]
	b := sm.from[sm.cutAt[k]+(end-1-sm.sqlAt[k])]
	note := ""
	switch {
	case a < 0 || b < 0:
		// In a value: the variable is what the text holds there.
		v := a
		if v >= 0 {
			v = b
		}
		span := sm.vars[-1-v]
		a, b = span[0], span[1]-1
		note = "dans la valeur de " + sm.rt.Typed[span[0]:span[1]]
	case b < a:
		return ErrorMark{}, "", false
	case atEnd:
		note = "à la fin de l'instruction, qui s'arrête avant d'être complète"
	}
	return ErrorMark{
		Line: sm.typed.line(a),
		From: sm.typed.off(a),
		To:   sm.typed.off(b + 1),
	}, note, true
}

// findName marks every place the typed text writes a name, when the message
// gives the name and no position. Every one of them: the database did not
// say which, and they are the same name.
func findName(typed, name string) *ErrorPlace {
	// Only where code is: a name in a comment or a string is not what failed.
	var code strings.Builder
	for _, t := range lexSQL(typed) {
		if t.kind == "comment" || t.kind == "string" {
			code.WriteString(strings.Repeat(" ", len(t.text)))
		} else {
			code.WriteString(t.text)
		}
	}
	s := code.String()
	x := newLintText(typed)
	var marks []ErrorMark
	for p := 0; p < len(s); p++ {
		if p > 0 && (isIdentByte(s[p-1]) || s[p-1] >= utf8.RuneSelf || s[p-1] == '.') {
			continue
		}
		end, ok := spanAt(s, p, name)
		if !ok || (end < len(s) && (isIdentByte(s[end]) || s[end] >= utf8.RuneSelf)) {
			continue
		}
		marks = append(marks, ErrorMark{Line: x.line(p), From: x.off(p), To: x.off(end)})
		p = end - 1
	}
	if len(marks) == 0 {
		return &ErrorPlace{Note: fmt.Sprintf("« %s » ne figure pas tel quel dans le texte tapé, et la base ne donne pas de position : rien n'est marqué.", name)}
	}
	if len(marks) == 1 {
		return &ErrorPlace{Marks: marks, Note: fmt.Sprintf("Ligne %d : la base ne donne pas de position, « %s » n'est écrit qu'à cet endroit.", marks[0].Line, name)}
	}
	return &ErrorPlace{Marks: marks, Note: fmt.Sprintf("La base ne donne pas de position : les %d endroits où « %s » est écrit sont marqués.", len(marks), name)}
}
