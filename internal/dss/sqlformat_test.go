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
	got, n := FormatSQL(in, FormatOptions{Keywords: KeywordsUpper})
	want := "SELECT \"Select\", COUNT(*) AS n, 'from x'\n" +
		"FROM ${projectKey}_t -- select from\n" +
		"    WHERE date = 'a''b' AND FIRST_VALUE(x) OVER () IS NOT NULL\n"
	if got != want {
		t.Errorf("formaté :\n%q\nattendu :\n%q", got, want)
	}
	if n == 0 {
		t.Error("aucun changement compté")
	}
	if again, n := FormatSQL(got, FormatOptions{Keywords: KeywordsUpper}); again != got || n != 0 {
		t.Errorf("le formatage n'est pas stable : %d changements", n)
	}
	lower, _ := FormatSQL(got, FormatOptions{Keywords: KeywordsLower})
	if !strings.HasPrefix(lower, "select \"Select\", count(*) as n") {
		t.Errorf("minuscules : %q", lower)
	}
}

// Joined back, the tokens are the text, whatever it holds.
func TestLexSQLIsLossless(t *testing.T) {
	for _, s := range []string{"", "'unterminated", "/* open", "${x", `"a""b" -- c`, "é ü\n\t", "$$ open", "a $$ x $$ b"} {
		var b strings.Builder
		for _, tok := range lexSQL(s) {
			b.WriteString(tok.text)
		}
		if b.String() != s {
			t.Errorf("%q devient %q", s, b.String())
		}
	}
}
