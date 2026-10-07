package dss

import (
	"strings"
	"testing"
)

// The formatter changes the case of SQL's words and the blanks at line ends,
// and nothing inside a string, a quoted name, a comment or a variable.
func TestFormatSQLTouchesOnlyWordsAndBlanks(t *testing.T) {
	in := "select \"Select\", count(*) as n, 'from x'  \t\n" +
		"from ${projectKey}_t -- select from  \n" +
		"\twhere date = 'a''b' and first_value(x) over () is not null\n\n\n"
	got, n := FormatSQL(in, KeywordsUpper)
	want := "SELECT \"Select\", COUNT(*) AS n, 'from x'\n" +
		"FROM ${projectKey}_t -- select from\n" +
		"    WHERE date = 'a''b' AND FIRST_VALUE(x) OVER () IS NOT NULL\n"
	if got != want {
		t.Errorf("formaté :\n%q\nattendu :\n%q", got, want)
	}
	if n == 0 {
		t.Error("aucun changement compté")
	}
	if again, n := FormatSQL(got, KeywordsUpper); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable : %d changements", n)
	}
	lower, _ := FormatSQL(got, KeywordsLower)
	if !strings.HasPrefix(lower, "select \"Select\", count(*) as n") {
		t.Errorf("minuscules : %q", lower)
	}
}

// Joined back, the tokens are the text, whatever it holds.
func TestLexSQLIsLossless(t *testing.T) {
	for _, s := range []string{"", "'unterminated", "/* open", "${x", `"a""b" -- c`, "é ü\n\t"} {
		var b strings.Builder
		for _, tok := range lexSQL(s) {
			b.WriteString(tok.text)
		}
		if b.String() != s {
			t.Errorf("%q devient %q", s, b.String())
		}
	}
}

func TestLintSQLPointsAtLines(t *testing.T) {
	sql := "WITH b AS (SELECT * FROM t)\nSELECT *\nFROM b\nJOIN c\nWHERE x NOT IN (SELECT y FROM d)\nORDER BY x"
	rules := map[string]int{}
	for _, n := range LintSQL(sql) {
		rules[n.Rule] = n.Line
	}
	for rule, line := range map[string]int{"select-star": 2, "join-without-on": 4, "not-in-null": 5, "order-in-output": 6} {
		if rules[rule] != line {
			t.Errorf("%s à la ligne %d, attendu %d (%v)", rule, rules[rule], line, rules)
		}
	}
	if notes := LintSQL("SELECT a FROM t JOIN u ON t.k = u.k\n"); len(notes) != 0 {
		t.Errorf("remarques sur une requête propre : %+v", notes)
	}
}
