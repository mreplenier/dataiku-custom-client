package dss

import (
	"strings"
	"testing"
)

func lintInputs() []InputSchema {
	cols := func(names ...string) []Column {
		var out []Column
		for _, n := range names {
			out = append(out, Column{Name: n, Type: "string"})
		}
		return out
	}
	return []InputSchema{
		{Dataset: "clients", Columns: cols("ID", "NAME", "CITY", "CREATED_AT")},
		{Dataset: "orders", Columns: cols("ID", "CLIENT_ID", "AMOUNT")},
	}
}

func columnsOf(sql string) map[string][]string {
	out := map[string][]string{}
	for _, n := range LintSQL(sql, LintRecipe, lintInputs(), LintOptions{}) {
		out[n.Rule] = append(out[n.Rule], sql[n.From:n.To])
	}
	return out
}

func TestLintSQLNamesAColumnTheTablesDoNotHave(t *testing.T) {
	cases := map[string][]string{
		"SELECT nme FROM clients":                                                          {"nme"},
		"SELECT c.nme FROM clients c":                                                      {"nme"},
		"SELECT name FROM clients WHERE citty = 'x'":                                       {"citty"},
		"SELECT name FROM clients ORDER BY nope":                                           {"nope"},
		"SELECT c.name FROM clients c JOIN orders o ON o.cid = c.id":                       {"cid"},
		"SELECT name FROM clients GROUP BY name HAVING sum(amount) > 1":                    {"amount"},
		"WITH b AS (SELECT id, name FROM clients) SELECT city FROM b":                      {"city"},
		"SELECT * FROM (SELECT id FROM clients) s WHERE s.name = 'x'":                      {"name"},
		"SELECT id FROM clients WHERE id IN (SELECT client_id FROM orders WHERE amnt > 1)": {"amnt"},
		"SELECT name FROM clients; SELECT zip FROM clients":                                {"zip"},
	}
	for sql, want := range cases {
		got := columnsOf(sql)["unknown-column"]
		if len(got) != len(want) || (len(want) > 0 && got[0] != want[0]) {
			t.Errorf("%q : %q, attendu %q", sql, got, want)
		}
	}
}

func TestLintSQLSuggestsTheColumnItIsASlipOf(t *testing.T) {
	notes := LintSQL("SELECT nme FROM clients", LintRecipe, lintInputs(), LintOptions{})
	if len(notes) != 1 || notes[0].Level != "warn" || !strings.Contains(notes[0].Message, "« NAME »") {
		t.Errorf("%+v", notes)
	}
}

// A word is reported only when it can be nothing else, and a FROM the scope
// cannot follow is not checked at all.
func TestLintSQLLeavesWhatItCannotReadAlone(t *testing.T) {
	quiet := []string{
		"SELECT name, upper(city) AS u FROM clients ORDER BY u",
		"SELECT name total FROM clients ORDER BY total",
		"SELECT c.name FROM clients c JOIN orders o ON o.client_id = c.id WHERE o.amount > 0",
		"SELECT CAST(created_at AS DATE) d, created_at::date e FROM clients",
		"SELECT date_part(year, created_at) y, datediff(day, created_at, current_date) FROM clients",
		"SELECT name FROM clients WHERE created_at > DATEADD(month, -1, CURRENT_TIMESTAMP)",
		"SELECT name FROM unknown_table WHERE nope = 1",
		"SELECT name FROM clients c, LATERAL FLATTEN(input => c.name) f WHERE f.value = 1",
		"SELECT * FROM clients PIVOT (sum(amount) FOR city IN ('a'))",
		"SELECT x.name FROM other x",
		"SELECT name FROM clients WHERE city = ${city} AND ${col} = 1",
		"SELECT name, 'nope' AS s, \"NAME\" FROM clients -- nope",
		"SELECT name:field.sub::string FROM clients",
		"SELECT c.name, o.amount FROM clients c JOIN orders o USING (id)",
		"SELECT id FROM clients WHERE EXISTS (SELECT 1 FROM orders o WHERE o.client_id = clients.id)",
		"SELECT row_number() OVER (PARTITION BY city ORDER BY created_at DESC NULLS LAST) rn FROM clients QUALIFY rn = 1",
		"SELECT * FROM clients c WHERE c.name IN (SELECT name FROM clients)",
		"WITH RECURSIVE r (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 3) SELECT n FROM r",
		"SELECT name FROM clients LIMIT 10",
	}
	for _, sql := range quiet {
		if got := columnsOf(sql)["unknown-column"]; len(got) != 0 {
			t.Errorf("%q : %q", sql, got)
		}
	}
	// No input, no judgement.
	if n := LintSQL("SELECT nope FROM clients", LintRecipe, nil, LintOptions{}); len(n) != 0 {
		t.Errorf("sans entrées : %+v", n)
	}
}

func BenchmarkLintColumns(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 3000; i++ {
		sb.WriteString("SELECT c.name, o.amount FROM clients c JOIN orders o ON o.client_id = c.id WHERE c.city = 'x';\n")
	}
	script, inputs := sb.String(), lintInputs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		LintSQL(script, LintRecipe, inputs, LintOptions{})
	}
}
