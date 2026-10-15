package dss

import "testing"

func TestLintSQLSeesAForgottenComma(t *testing.T) {
	// A third word, a call after a name, or something after AS name: the alias
	// reading cannot hold.
	sure := map[string]string{
		"SELECT a b c FROM t":       "b c",
		"SELECT a, b AS x y FROM t": "x y",
		"SELECT a sum(b) FROM t":    "a sum",
		"SELECT a, 'x' y z FROM t":  "y z",
	}
	for sql, want := range sure {
		got := rulesOf(sql, LintRecipe)
		if len(got["missing-comma"]) != 1 {
			t.Errorf("%q : %v", sql, got)
			continue
		}
		for _, n := range LintSQL(sql, LintRecipe, nil, LintOptions{}) {
			if n.Rule == "missing-comma" && n.Level != "warn" {
				t.Errorf("%q : niveau %s, attendu warn", sql, n.Level)
			}
		}
		_ = want
	}

	// Two names on different lines are an alias to the database and a comma
	// to whoever wrote them: said, but quietly.
	got := LintSQL("SELECT\n  a\n  b,\n  c\nFROM t", LintRecipe, nil, LintOptions{})
	if len(got) != 1 || got[0].Rule != "missing-comma" || got[0].Level != "info" || got[0].Line != 2 {
		t.Errorf("deux noms sur deux lignes : %+v", got)
	}
}

func TestLintSQLLeavesAnAliasAlone(t *testing.T) {
	quiet := []string{
		"SELECT a b FROM t",
		"SELECT a AS b, c d FROM t",
		"SELECT t.a x, t.b y FROM t",
		"SELECT count(*) n, sum(x) OVER (PARTITION BY y) total FROM t",
		"SELECT CASE WHEN a THEN 1 ELSE 0 END\n  flag FROM t",
		"SELECT sum(x)\n  total FROM t",
		"SELECT x::varchar(10) v, y::date d FROM t",
		"SELECT DATE '2020-01-01' d, INTERVAL '1 day' i FROM t",
		"SELECT a * b c FROM t",
		"SELECT t.* FROM t",
		"SELECT a, b AS \"my col\" FROM t",
		"SELECT a, -- the key\n  b FROM t",
		"SELECT * EXCLUDE (a) FROM t",
		"SELECT x AT TIME ZONE 'UTC' ts FROM t",
		"SELECT v:a.b::string s FROM t",
	}
	for _, sql := range quiet {
		if got := rulesOf(sql, LintRecipe); len(got["missing-comma"]) != 0 {
			t.Errorf("%q : %v", sql, got)
		}
	}
}

func TestLintSQLSeesACommaTooMany(t *testing.T) {
	got := rulesOf("SELECT a, b,\nFROM t", LintRecipe)
	wantRule(t, got, "trailing-comma", ",")
	got = rulesOf("SELECT a,, b FROM t", LintRecipe)
	wantRule(t, got, "double-comma", ",,")
	if got := rulesOf("SELECT a, b FROM t WHERE x IN (1, 2,\n3)", LintRecipe); len(got) != 0 {
		t.Errorf("une liste valide : %v", got)
	}
}
