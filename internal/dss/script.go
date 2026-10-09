package dss

import (
	"regexp"
	"strings"
)

// A recipe's text with several statements is a script, and DSS runs it in one
// session: the SET, the USE, the temporary table an early statement builds are
// what the last one reads. Running only the chosen statement answers a
// different question than the recipe does, so a script is sent whole.
//
// What a script may do is its author's to say, so nothing is refused. What is
// not a read, a setting of the session or a temporary table is *named* instead,
// and the caller asks before sending it: it can change data that outlives the
// session.

var (
	createTemp = regexp.MustCompile(`(?is)^create\s+(?:or\s+replace\s+)?(?:(?:local|global|volatile)\s+)?temp(?:orary)?\s+table\s+(?:if\s+not\s+exists\s+)?("(?:[^"]|"")+"|[\w$.]+)(.*)$`)
	dropTable  = regexp.MustCompile(`(?is)^drop\s+table\s+(?:if\s+exists\s+)?("(?:[^"]|"")+"|[\w$.]+)\s*(?:cascade|restrict)?\s*$`)
)

// tempName is how a table name is compared: unquoted, in lower case, since a
// script that creates "Tmp" and drops tmp is talking of one table on the
// engines that fold case, and the other engines refuse the DROP themselves.
func tempName(s string) string { return strings.ToLower(unquoteIdent(s)) }

// sessionStatement says whether a statement is one that cannot change anything
// beyond the session: a read (SHOW and DESCRIBE are reads of the catalogue), a
// setting of the session, a temporary table, or the drop of a temporary table
// this same script created. temps is the set of
// those, and grows here.
func sessionStatement(stmt string, temps map[string]bool) bool {
	blank := strings.TrimSpace(blankLiterals(stmt))
	hit := func(text string) bool { return writeWords.MatchString(text) }
	switch {
	case hasWordPrefix(stmt, "select"), hasWordPrefix(stmt, "with"), hasWordPrefix(stmt, "set"), hasWordPrefix(stmt, "use"),
		hasWordPrefix(stmt, "show"), hasWordPrefix(stmt, "describe"), hasWordPrefix(stmt, "desc"),
		hasWordPrefix(stmt, "explain"), hasWordPrefix(stmt, "list"):
		return !hit(blank)
	case hasWordPrefix(stmt, "alter"):
		rest := strings.TrimSpace(blank[len("alter"):])
		return hasWordPrefix(rest, "session") && !hit(rest)
	case hasWordPrefix(stmt, "create"):
		m := createTemp.FindStringSubmatch(strings.TrimSpace(stmt))
		if m == nil || hit(blankLiterals(m[2])) {
			return false
		}
		temps[tempName(m[1])] = true
		return true
	case hasWordPrefix(stmt, "drop"):
		m := dropTable.FindStringSubmatch(strings.TrimSpace(stmt))
		return m != nil && temps[tempName(m[1])]
	}
	return false
}

// PrepareScript makes a recipe's text into what is sent in one go: the
// statements as they are, the last — which is what the recipe returns — limited
// as PrepareQuery does when it is a read. Writes are the statements that do
// more than touch the session, in order; the caller says so before sending.
func PrepareScript(steps []Statement, dbType string, limit int) (prepared PreparedQuery, writes []Statement, err error) {
	temps := map[string]bool{}
	var parts []string
	for _, st := range steps[:len(steps)-1] {
		if !sessionStatement(st.SQL, temps) {
			writes = append(writes, st)
		}
		parts = append(parts, st.SQL)
	}
	last := steps[len(steps)-1]
	if sessionStatement(last.SQL, temps) && last.Read {
		if prepared, err = PrepareQuery(last.SQL, dbType, limit); err != nil {
			return PreparedQuery{}, nil, err
		}
	} else {
		// Nothing to bound: what it returns, if anything, is a count.
		if !sessionStatement(last.SQL, temps) {
			writes = append(writes, last)
		}
		prepared = PreparedQuery{SQL: last.SQL, Bounded: true}
	}
	prepared.SQL = strings.Join(append(parts, prepared.SQL), ";\n")
	return prepared, writes, nil
}
