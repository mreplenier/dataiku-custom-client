package dss

import (
	"reflect"
	"strings"
	"testing"
)

func tableDef(typ string, params map[string]any) map[string]any {
	cols := []any{
		map[string]any{"name": "statut", "type": "string"},
		map[string]any{"name": "montant", "type": "double"},
		map[string]any{"name": "date_effet", "type": "date"},
	}
	return map[string]any{"type": typ, "params": params, "schema": map[string]any{"columns": cols}}
}

func TestATableReadIsWrittenInItsDialect(t *testing.T) {
	src := VarSources{Project: "P", Standard: map[string]any{"env": "dev"}}
	spec := ReadSpec{
		Filter: []FilterTerm{{Column: "statut", Op: "contains", Value: "50%_O'K"}, {Column: "montant", Op: "ne", Value: "3"}},
		Sort:   &SortKey{Column: "montant", Desc: true},
	}
	cases := []struct{ typ, want string }{
		{"Snowflake", `SELECT "statut"
FROM "DB"."S_dev"."T"
WHERE LOWER("statut") LIKE '%50!%!_o''k%' ESCAPE '!' AND ("montant" <> 3 OR "montant" IS NULL)
ORDER BY CASE WHEN "montant" IS NULL THEN 1 ELSE 0 END, "montant" DESC
LIMIT 11`},
		{"SQLServer", `SELECT TOP 11 "statut"
FROM "DB"."S_dev"."T"
WHERE LOWER("statut") LIKE '%50!%!_o''k%' ESCAPE '!' AND ("montant" <> 3 OR "montant" IS NULL)
ORDER BY CASE WHEN "montant" IS NULL THEN 1 ELSE 0 END, "montant" DESC`},
		{"Oracle", `SELECT * FROM (
SELECT "statut"
FROM "S_dev"."T"
WHERE LOWER("statut") LIKE '%50!%!_o''k%' ESCAPE '!' AND ("montant" <> 3 OR "montant" IS NULL)
ORDER BY CASE WHEN "montant" IS NULL THEN 1 ELSE 0 END, "montant" DESC
) WHERE ROWNUM <= 11`},
	}
	for _, c := range cases {
		plan, why := PlanTable(tableDef(c.typ, map[string]any{"connection": "c", "catalog": "DB", "schema": "S_${env}", "table": "T"}), src)
		if plan == nil {
			t.Fatalf("%s: %s", c.typ, why)
		}
		got, err := plan.Select(spec, []string{"statut"}, 10)
		if err != nil || got != c.want {
			t.Errorf("%s: %v\ngot\n%s\nwant\n%s", c.typ, err, got, c.want)
		}
	}
}

func TestATableIsNotQueriedWhenTheSQLWouldBeAGuess(t *testing.T) {
	src := VarSources{Project: "P"}
	for _, def := range []map[string]any{
		tableDef("BigQuery", map[string]any{"connection": "c", "table": "T"}),
		tableDef("PostgreSQL", map[string]any{"connection": "c", "mode": "query", "query": "SELECT 1"}),
		tableDef("PostgreSQL", map[string]any{"connection": "c", "table": "T_${inconnue}"}),
		tableDef("Filesystem", map[string]any{"connection": "c", "path": "/x"}),
	} {
		if plan, why := PlanTable(def, src); plan != nil || why == "" {
			t.Errorf("%v: planned", def)
		}
	}
	plan, _ := PlanTable(tableDef("PostgreSQL", map[string]any{"connection": "c", "table": "T"}), src)
	for _, terms := range [][]FilterTerm{
		{{Column: "date_effet", Op: "eq", Value: "2024-01-01"}},
		{{Column: "statut", Op: "eq", Value: `a\b`}},
	} {
		if w, err := plan.Where(terms); err == nil {
			t.Errorf("%v: wrote %s", terms, w)
		}
	}
}

func TestOracleSaysEmptyAsNull(t *testing.T) {
	plan, _ := PlanTable(tableDef("Oracle", map[string]any{"connection": "c", "table": "T"}), VarSources{})
	w, _ := plan.Where([]FilterTerm{{Column: "statut", Op: "nonempty"}, {Column: "statut", Op: "in", Values: []string{"A", "B"}}})
	if w != `"statut" IS NOT NULL AND "statut" IN ('A', 'B')` {
		t.Fatalf("got %s", w)
	}
	c, _ := plan.Count([]FilterTerm{{Op: "search", Value: "x"}})
	if !strings.HasPrefix(c, `SELECT COUNT(*) AS dku_lignes FROM "T"`) || !strings.Contains(c, `(LOWER("statut") LIKE '%x%' ESCAPE '!')`) {
		t.Fatalf("count %s", c)
	}
}

func TestRowsAreComparedByKeyAndAMissingRowIsOnlySaidOnceAsked(t *testing.T) {
	h := []string{"id", "v", "seul_ici"}
	th := []string{"v", "id"}
	here := [][]string{{"1", "a", "x"}, {"2", "b", "x"}, {"3", "1.50", "x"}}
	there := [][]string{{"a", "1"}, {"B", "2"}, {"1.5", "3"}, {"z", "4"}}
	schema := []Column{{Name: "id", Type: "bigint"}, {Name: "v", Type: "string"}}
	askThere, askHere, err := MissingKeys(h, here, th, there, "id")
	if err != nil || len(askThere) != 0 || !reflect.DeepEqual(askHere, []string{"4"}) {
		t.Fatalf("ask there %v, here %v, %v", askThere, askHere, err)
	}
	d, err := CompareRows(h, here, th, there, "id", schema, false, true)
	if err != nil {
		t.Fatal(err)
	}
	// 1.50 and 1.5 differ as text: v is declared a string.
	if d.Same != 1 || d.Changed != 2 || d.Unknown != 1 || d.ThereOnly != 0 {
		t.Fatalf("%+v", d)
	}
	if !reflect.DeepEqual(d.OnlyHere, []string{"seul_ici"}) || !reflect.DeepEqual(d.Columns, []string{"id", "v"}) {
		t.Fatalf("columns %v / %v", d.Columns, d.OnlyHere)
	}
	d, _ = CompareRows(h, here, th, there, "id", schema, true, true)
	if d.ThereOnly != 1 || d.Unknown != 0 {
		t.Fatalf("asked: %+v", d)
	}
	if _, err := CompareRows(h, append(here, []string{"1", "dup", ""}), th, there, "id", schema, true, true); err == nil {
		t.Fatal("a duplicated key is accepted")
	}
}
