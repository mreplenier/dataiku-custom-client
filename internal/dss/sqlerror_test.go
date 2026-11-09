package dss

import (
	"fmt"
	"strings"
	"testing"
)

// sentFor prepares a text the way a run does (ui.runText): variables
// replaced, then one statement wrapped, or every statement of a script.
func sentFor(t *testing.T, typed string, vars map[string]any, script bool) RunText {
	t.Helper()
	src := VarSources{Local: vars}
	text, _, missing := Substitute(typed, src)
	if len(missing) > 0 {
		t.Fatalf("missing %v", missing)
	}
	stmts := SplitStatements(text)
	rt := RunText{Typed: typed, Vars: src, Substituted: text}
	var prepared PreparedQuery
	var err error
	if script {
		prepared, _, err = PrepareScript(stmts, "Snowflake", SampleLimit)
		for i := range stmts {
			rt.Sent = append(rt.Sent, i)
		}
	} else {
		prepared, err = PrepareQuery(text, "Snowflake", SampleLimit)
		rt.Sent = []int{0}
	}
	if err != nil {
		t.Fatal(err)
	}
	rt.SQL = prepared.SQL
	return rt
}

// snowflakeAt writes Snowflake's message for the first occurrence of word in
// what was sent.
func snowflakeAt(sent, word string) string {
	p := strings.Index(sent, word)
	line := strings.Count(sent[:p], "\n") + 1
	col := p - (strings.LastIndex(sent[:p], "\n") + 1)
	return fmt.Sprintf("SQL compilation error:\nsyntax error line %d at position %d unexpected '%s'.", line, col, word)
}

func marked(typed string, place *ErrorPlace) []string {
	var out []string
	u := []rune(typed) // the texts here have no character outside the BMP
	for _, m := range place.Marks {
		out = append(out, string(u[m.From:m.To]))
	}
	return out
}

func TestAnErrorInTheWrappedQueryIsMarkedOnTheTypedWord(t *testing.T) {
	typed := "-- les comptes\n/* sur\n deux lignes */\nSELECT id\nFORM comptes\nWHERE d = '${jour}'"
	rt := sentFor(t, typed, map[string]any{"jour": "2026-01-01"}, false)
	place := LocateError(rt, snowflakeAt(rt.SQL, "FORM"))
	if got := marked(typed, place); len(got) != 1 || got[0] != "FORM" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
	if place.Marks[0].Line != 5 || !strings.HasPrefix(place.Note, "Ligne 5") {
		t.Fatalf("line %d, note %q", place.Marks[0].Line, place.Note)
	}
}

func TestAnErrorAfterAVariableKeepsItsPlace(t *testing.T) {
	typed := "SELECT ${cols}, montant FORM t"
	rt := sentFor(t, typed, map[string]any{"cols": "a, b, c, d"}, false)
	place := LocateError(rt, snowflakeAt(rt.SQL, "FORM"))
	if got := marked(typed, place); len(got) != 1 || got[0] != "FORM" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
}

func TestAnErrorInAValueMarksTheVariableAndSaysSo(t *testing.T) {
	typed := "SELECT a FROM ${table} WHERE x = 1"
	rt := sentFor(t, typed, map[string]any{"table": "db.sch.t ORDRE"}, false)
	place := LocateError(rt, snowflakeAt(rt.SQL, "ORDRE"))
	if got := marked(typed, place); len(got) != 1 || got[0] != "${table}" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
	if !strings.Contains(place.Note, "dans la valeur de ${table}") {
		t.Fatalf("note %q", place.Note)
	}
}

// Typed short, the query is found out at the wrapper's closing parenthesis.
// That is the query's end, not something dku wrote.
func TestAQueryThatStopsShortIsMarkedAtItsEnd(t *testing.T) {
	typed := "SELECT a, b\nFROM comptes WHERE"
	rt := sentFor(t, typed, nil, false)
	p := strings.LastIndex(rt.SQL, ")")
	line := strings.Count(rt.SQL[:p], "\n") + 1
	msg := fmt.Sprintf("syntax error line %d at position 0 unexpected ')'.", line)
	place := LocateError(rt, msg)
	if got := marked(typed, place); len(got) != 1 || got[0] != "WHERE" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
	if !strings.Contains(place.Note, "fin de l'instruction") {
		t.Fatalf("note %q", place.Note)
	}
}

func TestTheWrapperItselfIsNotMarked(t *testing.T) {
	rt := sentFor(t, "SELECT a FROM t", nil, false)
	place := LocateError(rt, "syntax error line 1 at position 0 unexpected 'SELECT'.")
	// Line 1 of what was sent is the wrapper's "SELECT * FROM (".
	if len(place.Marks) != 0 || !strings.Contains(place.Note, "autour de la requête") {
		t.Fatalf("%+v", place)
	}
}

// A script's line may count from the start of the text or of the statement;
// the word the message quotes is what tells them apart.
func TestAScriptsLineIsReadAgainstTheWordQuoted(t *testing.T) {
	typed := "CREATE TEMP TABLE x AS SELECT 1 AS a;\nSELECT a\nFORM x;"
	rt := sentFor(t, typed, nil, true)
	second := strings.Index(rt.SQL, ";\n") + 2
	inStatement := snowflakeAt(rt.SQL[second:], "FORM")
	whole := snowflakeAt(rt.SQL, "FORM")
	if inStatement == whole {
		t.Fatal("the two readings should differ")
	}
	for _, msg := range []string{inStatement, whole} {
		place := LocateError(rt, msg)
		if got := marked(typed, place); len(got) != 1 || got[0] != "FORM" {
			t.Fatalf("%s: marks %v, note %q", msg, got, place.Note)
		}
	}
}

func TestAPlaceThatDoesNotHoldTheQuotedWordIsNotMarked(t *testing.T) {
	rt := sentFor(t, "SELECT a\nFROM t", nil, false)
	place := LocateError(rt, "syntax error line 2 at position 0 unexpected 'WHERE'.")
	if len(place.Marks) != 0 || !strings.Contains(place.Note, "ne porte pas « WHERE »") {
		t.Fatalf("%+v", place)
	}
}

func TestAPostgresPositionCountsCharacters(t *testing.T) {
	typed := "SELECT 'année', colonne_absente FROM t"
	rt := sentFor(t, typed, nil, false)
	n := len([]rune(rt.SQL[:strings.Index(rt.SQL, "colonne_absente")])) + 1
	msg := fmt.Sprintf("ERROR: column \"colonne_absente\" does not exist\n  Position: %d", n)
	place := LocateError(rt, msg)
	if got := marked(typed, place); len(got) != 1 || got[0] != "colonne_absente" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
}

// Snowflake upper-cases the names it reports and drops their quotes.
func TestAnIdentifierIsFoundWhateverItsCase(t *testing.T) {
	typed := "SELECT c.\"Montant\"\nFROM comptes c"
	rt := sentFor(t, typed, nil, false)
	p := strings.Index(rt.SQL, "c.\"Montant\"")
	line := strings.Count(rt.SQL[:p], "\n") + 1
	col := p - (strings.LastIndex(rt.SQL[:p], "\n") + 1)
	msg := fmt.Sprintf("SQL compilation error: error line %d at position %d\ninvalid identifier 'C.MONTANT'", line, col)
	place := LocateError(rt, msg)
	if got := marked(typed, place); len(got) != 1 || got[0] != "c.\"Montant\"" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
}

func TestANameWithoutPositionIsMarkedWhereverItIsWritten(t *testing.T) {
	typed := "SELECT * FROM db.sch.ventes v -- db.sch.ventes\nJOIN DB.SCH.VENTES w ON 1 = 1 WHERE x = 'db.sch.ventes'"
	place := LocateError(RunText{Typed: typed}, "SQL compilation error:\nObject 'DB.SCH.VENTES' does not exist or not authorized.")
	if got := marked(typed, place); len(got) != 2 {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
	if place := LocateError(RunText{Typed: typed}, "Object 'DB.SCH.ACHATS' does not exist or not authorized."); len(place.Marks) != 0 {
		t.Fatalf("%+v", place)
	}
}

func TestAMessageWithoutPlaceSaysNothing(t *testing.T) {
	if place := LocateError(RunText{Typed: "SELECT 1"}, "Warehouse 'X' cannot be resumed."); place != nil {
		t.Fatalf("%+v", place)
	}
}

func TestAnAccentBeforeTheErrorCountsInUTF16(t *testing.T) {
	typed := "-- l'année écoulée\nSELECT 'é'\nFORM t"
	rt := sentFor(t, typed, nil, false)
	place := LocateError(rt, snowflakeAt(rt.SQL, "FORM"))
	if got := marked(typed, place); len(got) != 1 || got[0] != "FORM" {
		t.Fatalf("marks %v, note %q", got, place.Note)
	}
}
