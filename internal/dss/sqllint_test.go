package dss

import (
	"strings"
	"testing"
)

// rulesOf is what a lint found, as rule → the text of each range it points at.
func rulesOf(sql string, ctx LintContext) map[string][]string {
	out := map[string][]string{}
	for _, n := range LintSQL(sql, ctx, nil, LintOptions{}) {
		// The range is in UTF-16 units; the tests that read it back use ASCII
		// except where they say otherwise.
		out[n.Rule] = append(out[n.Rule], sql[n.From:n.To])
	}
	return out
}

func wantRule(t *testing.T, got map[string][]string, rule string, texts ...string) {
	t.Helper()
	if strings.Join(got[rule], "|") != strings.Join(texts, "|") {
		t.Errorf("%s : %q, attendu %q (%v)", rule, got[rule], texts, got)
	}
}

func TestLintSQLPointsAtTheWords(t *testing.T) {
	sql := "WITH b AS (SELECT * FROM t)\nSELECT *\nFROM b\nLEFT JOIN c\nWHERE x NOT IN (SELECT y FROM d)\nORDER BY x"
	got := rulesOf(sql, LintRecipe)
	wantRule(t, got, "select-star", "*")
	wantRule(t, got, "join-without-on", "LEFT JOIN")
	wantRule(t, got, "not-in-null", "NOT IN")
	wantRule(t, got, "order-in-output", "ORDER BY")
	for _, n := range LintSQL(sql, LintRecipe, nil, LintOptions{}) {
		want := map[string]int{"select-star": 2, "join-without-on": 4, "not-in-null": 5, "order-in-output": 6}[n.Rule]
		if want != n.Line {
			t.Errorf("%s à la ligne %d, attendu %d", n.Rule, n.Line, want)
		}
	}
	if notes := LintSQL("SELECT a FROM t JOIN u ON t.k = u.k\n", LintRecipe, nil, LintOptions{}); len(notes) != 0 {
		t.Errorf("remarques sur une requête propre : %+v", notes)
	}
}

// What is in a string, a comment or a variable is not SQL, and the ON of a
// subquery is not the ON of the join beside it.
func TestLintSQLReadsTokensNotText(t *testing.T) {
	quiet := []string{
		"SELECT 'a JOIN b' AS s, \"JOIN\" FROM t -- JOIN x\n",
		"SELECT a FROM t /* JOIN u */ WHERE a NOT IN (1, 2)",
		"// SELECT * FROM x JOIN y\nSELECT a FROM t",
		"SELECT $$ select * from a join b $$ AS body FROM t",
		"SELECT a FROM t CROSS JOIN u",
		"SELECT a FROM t NATURAL JOIN u",
		"SELECT a FROM t, LATERAL FLATTEN(input => t.v) f",
		"SELECT a FROM t JOIN LATERAL FLATTEN(input => t.v) f",
		"SELECT a FROM t JOIN u USING (k)",
		"SELECT a FROM t, u WHERE t.k = u.k",
		"SELECT a FROM t ASOF JOIN u MATCH_CONDITION (t.ts >= u.ts)",
		"SELECT a FROM t UNION ALL SELECT a FROM u",
		"SELECT a FROM t UNION DISTINCT SELECT a FROM u",
		"SELECT a FROM t WHERE a IS DISTINCT FROM b AND c IS NULL",
		"SELECT EXTRACT(year FROM d), TRIM(BOTH ' ' FROM e) FROM t",
		"UPDATE t SET a = NULL WHERE k = 1",
		"SELECT a FROM t WHERE a = ${x} -- = NULL\n",
	}
	for _, sql := range quiet {
		if notes := LintSQL(sql, LintRecipe, nil, LintOptions{}); len(notes) != 0 {
			t.Errorf("%q : %+v", sql, notes)
		}
	}

	// A condition inside a subquery does not give the join one; the ON that
	// follows does.
	sql := "SELECT a FROM t JOIN (SELECT k FROM u JOIN v ON u.k = v.k) w"
	wantRule(t, rulesOf(sql, LintRecipe), "join-without-on", "JOIN")
	if got := rulesOf("SELECT a FROM t JOIN (SELECT k FROM u JOIN v ON u.k = v.k) w ON w.k = t.k", LintRecipe); len(got) != 0 {
		t.Errorf("la jointure a son ON : %v", got)
	}
	// Nested joins pair last in, first out.
	if got := rulesOf("SELECT a FROM t JOIN u JOIN v ON v.k = u.k ON u.k = t.k", LintRecipe); len(got) != 0 {
		t.Errorf("jointures imbriquées : %v", got)
	}
}

func TestLintSQLNewRules(t *testing.T) {
	got := rulesOf("SELECT a FROM t WHERE b = NULL OR NULL <> c", LintConsole)
	wantRule(t, got, "null-comparison", "= NULL", "NULL <>")

	wantRule(t, rulesOf("DELETE FROM t", LintConsole), "write-without-where", "DELETE")
	wantRule(t, rulesOf("UPDATE t SET a = 1", LintConsole), "write-without-where", "UPDATE")
	if got := rulesOf("DELETE FROM t WHERE k IN (SELECT k FROM u WHERE z)", LintConsole); len(got) != 0 {
		t.Errorf("un DELETE avec WHERE : %v", got)
	}
	// The WHERE of a subquery is not the statement's.
	wantRule(t, rulesOf("DELETE FROM t USING (SELECT k FROM u WHERE z) x", LintConsole), "write-without-where", "DELETE")

	wantRule(t, rulesOf("SELECT a FROM t, u", LintConsole), "comma-join", ",")
	wantRule(t, rulesOf("SELECT a FROM t LIMIT 5", LintRecipe), "limit-without-order", "LIMIT")
	wantRule(t, rulesOf("SELECT DISTINCT a FROM t JOIN u ON u.k = t.k", LintRecipe), "distinct-join", "DISTINCT")
	wantRule(t, rulesOf("SELECT a FROM t UNION SELECT a FROM u", LintRecipe), "union-distinct", "UNION")
}

// A console query is read once on screen: what warns about an output table
// does not apply.
func TestLintSQLContext(t *testing.T) {
	sql := "SELECT * FROM t ORDER BY a LIMIT 10  \n"
	if got := rulesOf(sql, LintConsole); len(got) != 0 {
		t.Errorf("console : %v", got)
	}
	got := rulesOf(sql, LintRecipe)
	wantRule(t, got, "select-star", "*")
	wantRule(t, got, "whitespace", "  ")
}

// Every statement of a script is read for itself.
func TestLintSQLStatements(t *testing.T) {
	sql := "SELECT a FROM t ORDER BY a LIMIT 3;\nSELECT * FROM u ORDER BY b;\nSELECT c FROM v"
	var lines []int
	for _, n := range LintSQL(sql, LintRecipe, nil, LintOptions{}) {
		if n.Rule == "select-star" || n.Rule == "order-in-output" {
			lines = append(lines, n.Line)
		}
	}
	if len(lines) != 2 || lines[0] != 2 || lines[1] != 2 {
		t.Errorf("lignes %v", lines)
	}
}

// The page indexes its strings in UTF-16 units: an accent before the words, a
// character outside the BMP, and the range still lands on them.
func TestLintSQLOffsetsAreUTF16(t *testing.T) {
	sql := "-- année 😀\nSELECT a FROM t JOIN u"
	units := []rune(sql)
	var join LintNote
	for _, n := range LintSQL(sql, LintRecipe, nil, LintOptions{}) {
		if n.Rule == "join-without-on" {
			join = n
		}
	}
	// 12 runes before "SELECT" on line 1, "-- année 😀\n" being 12 runes and 13 units.
	at := strings.Index(sql, "JOIN")
	wantFrom := len([]rune(sql[:at])) + 1 // the emoji is two units
	if join.From != wantFrom || join.To != wantFrom+4 || join.Line != 2 {
		t.Errorf("From %d To %d Line %d, attendu %d–%d ligne 2 (%d runes)", join.From, join.To, join.Line, wantFrom, wantFrom+4, len(units))
	}
}

// An accent in a name keeps the name whole: "éon" holds no ON.
func TestLintSQLWordsKeepTheirAccents(t *testing.T) {
	if got := rulesOf("SELECT a FROM t JOIN u éon", LintRecipe); len(got["join-without-on"]) != 1 {
		t.Errorf("%v", got)
	}
}

// A generated recipe is a long text, and the reading runs as the typing
// settles: it has to stay linear in what it reads.
func BenchmarkLintSQL(b *testing.B) {
	var parts []string
	for i := 0; i < 3000; i++ {
		parts = append(parts, "SELECT a, b FROM t JOIN u ON u.k = t.k WHERE a = 1  ")
	}
	script := strings.Join(parts, ";\n")
	union := strings.Join(parts[:600], "\nUNION ALL\n")
	b.Run("script", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			LintSQL(script, LintRecipe, nil, LintOptions{})
		}
	})
	b.Run("union", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			LintSQL(union, LintRecipe, nil, LintOptions{})
		}
	})
}
