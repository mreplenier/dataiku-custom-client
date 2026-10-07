package dss

import (
	"fmt"
	"regexp"
	"strings"
)

// A recipe's text with several statements is a script, and DSS runs it in one
// session: the SET, the USE, the temporary table an early statement builds are
// what the last one reads. Running only the chosen statement answers a
// different question than the recipe does, so a script is sent whole — but
// only after every statement has been read and found to write nothing that
// outlives the session. One that does is named and nothing is sent.

var (
	createTemp = regexp.MustCompile(`(?is)^create\s+(?:or\s+replace\s+)?(?:(?:local|global|volatile)\s+)?temp(?:orary)?\s+table\s+(?:if\s+not\s+exists\s+)?("(?:[^"]|"")+"|[\w$.]+)(.*)$`)
	dropTable  = regexp.MustCompile(`(?is)^drop\s+table\s+(?:if\s+exists\s+)?("(?:[^"]|"")+"|[\w$.]+)\s*(?:cascade|restrict)?\s*$`)
)

// tempName is how a table name is compared: unquoted, in lower case, since a
// script that creates "Tmp" and drops tmp is talking of one table on the
// engines that fold case, and the other engines refuse the DROP themselves.
func tempName(s string) string { return strings.ToLower(unquoteIdent(s)) }

// sessionStatement says whether a statement that is not the last may be run:
// a read, a setting of the session, a temporary table, or the drop of a
// temporary table this same script created. temps is the set of those, and
// grows here. The reason comes back when not.
func sessionStatement(stmt string, temps map[string]bool) (ok bool, why string) {
	blank := strings.TrimSpace(blankLiterals(stmt))
	hit := func(text string) string { return strings.ToUpper(writeWords.FindString(text)) }
	switch {
	case hasWordPrefix(stmt, "select"), hasWordPrefix(stmt, "with"):
		if m := hit(blank); m != "" {
			return false, "contient " + m
		}
		return true, ""
	case hasWordPrefix(stmt, "set"), hasWordPrefix(stmt, "use"):
		if m := hit(blank); m != "" {
			return false, "contient " + m
		}
		return true, ""
	case hasWordPrefix(stmt, "alter"):
		rest := strings.TrimSpace(blank[len("alter"):])
		if !hasWordPrefix(rest, "session") {
			return false, "modifie autre chose que la session"
		}
		if m := hit(rest); m != "" {
			return false, "contient " + m
		}
		return true, ""
	case hasWordPrefix(stmt, "create"):
		m := createTemp.FindStringSubmatch(strings.TrimSpace(stmt))
		if m == nil {
			return false, "crée un objet qui n'est pas une table temporaire"
		}
		if w := hit(blankLiterals(m[2])); w != "" {
			return false, "contient " + w
		}
		temps[tempName(m[1])] = true
		return true, ""
	case hasWordPrefix(stmt, "drop"):
		if m := dropTable.FindStringSubmatch(strings.TrimSpace(stmt)); m != nil && temps[tempName(m[1])] {
			return true, ""
		}
		return false, "supprime autre chose qu'une table temporaire créée plus haut dans ce texte"
	}
	return false, "n'est ni une lecture, ni un réglage de session, ni une table temporaire"
}

// PrepareScript makes a recipe's text of several statements into what is sent
// in one go: the statements before the last as they are, the last — which is
// what the recipe returns — limited as PrepareQuery does. It refuses, naming
// the statement, when any would write beyond the session or when the last is
// not a read; nothing has been sent by then.
func PrepareScript(steps []Statement, dbType string, limit int) (PreparedQuery, error) {
	temps := map[string]bool{}
	var parts []string
	for _, st := range steps[:len(steps)-1] {
		if ok, why := sessionStatement(st.SQL, temps); !ok {
			return PreparedQuery{}, fmt.Errorf("l'instruction %d (« %s ») %s : rien n'a été lancé, seuls les réglages de session, les tables temporaires et les lectures s'exécutent ici", st.Index, st.Preview, why)
		}
		parts = append(parts, st.SQL)
	}
	last := steps[len(steps)-1]
	prepared, err := PrepareQuery(last.SQL, dbType, limit)
	if err != nil {
		return PreparedQuery{}, fmt.Errorf("la dernière instruction, celle qui donne le résultat : %w", err)
	}
	prepared.SQL = strings.Join(append(parts, prepared.SQL), ";\n")
	return prepared, nil
}
