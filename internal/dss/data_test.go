package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"dku/internal/config"
)

func TestTSVIsReadExcelStyleAndStopsAtTheLimit(t *testing.T) {
	tsv := "id\tlibelle\n1\t\"avec\ttab\"\n2\t\"sur\ndeux lignes\"\n3\tx\n"
	header, rows, more, err := readTSV(strings.NewReader(tsv), true, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(header) != 2 || len(rows) != 2 || !more {
		t.Fatalf("header=%v rows=%v more=%v", header, rows, more)
	}
	if rows[0][1] != "avec\ttab" || rows[1][1] != "sur\ndeux lignes" {
		t.Fatalf("quoted values: %q", rows)
	}
	_, rows, more, _ = readTSV(strings.NewReader(tsv), true, 3)
	if len(rows) != 3 || more {
		t.Fatalf("exactly the limit is not more: rows=%d more=%v", len(rows), more)
	}
}

func TestASampleSaysWhatItsCellsCannotTell(t *testing.T) {
	long := strings.Repeat("é", cellLimit)
	s := buildSample([]string{"a", "b"}, []Column{{Name: "a", Type: "bigint"}}, [][]string{{"1", ""}, {"2", long}}, false, 10)
	if !s.Columns[0].Numeric || s.Columns[1].Numeric {
		t.Fatalf("columns = %+v", s.Columns)
	}
	joined := strings.Join(s.Notes, " ")
	if !strings.Contains(joined, "NULL") || !strings.Contains(joined, "coupées") {
		t.Fatalf("notes = %v", s.Notes)
	}
	if !strings.HasSuffix(s.Rows[1][1], "…") || !strings.HasPrefix(s.Rows[1][1], "é") {
		t.Fatalf("cut value = %q", s.Rows[1][1])
	}
}

func TestAQueryIsBoundedInItsDialect(t *testing.T) {
	cases := []struct{ db, want string }{
		{"Snowflake", "SELECT * FROM (\nSELECT a FROM t\n) dku_apercu LIMIT 11"},
		{"Oracle", "SELECT * FROM (\nSELECT a FROM t\n) WHERE ROWNUM <= 11"},
		{"SQLServer", "SELECT TOP 11 * FROM (\nSELECT a FROM t\n) dku_apercu"},
		{"DB2", "SELECT * FROM (\nSELECT a FROM t\n) dku_apercu FETCH FIRST 11 ROWS ONLY"},
	}
	for _, c := range cases {
		got, err := PrepareQuery("-- commentaire\nSELECT a FROM t;\n", c.db, 10)
		if err != nil || !got.Bounded || got.SQL != c.want {
			t.Errorf("%s: got %+v, %v", c.db, got, err)
		}
	}
}

func TestAnOrderedQueryIsBoundedInPlace(t *testing.T) {
	// Wrapped in a derived table, the ORDER BY is the database's to drop.
	sql := "SELECT s, count(*) FROM t GROUP BY ALL ORDER BY count(*) DESC"
	cases := []struct{ db, want string }{
		{"Snowflake", sql + "\nLIMIT 11"},
		{"DB2", sql + "\nFETCH FIRST 11 ROWS ONLY"},
	}
	for _, c := range cases {
		got, err := PrepareQuery(sql+";", c.db, 10)
		if err != nil || !got.Bounded || got.SQL != c.want {
			t.Errorf("%s: got %+v, %v", c.db, got, err)
		}
	}
	// Its own limit stands; one inside a window does not count as top level.
	if got, _ := PrepareQuery(sql+" LIMIT 5", "Snowflake", 10); got.SQL != sql+" LIMIT 5" {
		t.Errorf("own limit: got %q", got.SQL)
	}
	windowed := "SELECT a, row_number() OVER (ORDER BY b) FROM t"
	if got, _ := PrepareQuery(windowed, "Snowflake", 10); !strings.HasPrefix(got.SQL, "SELECT * FROM (") {
		t.Errorf("window order: got %q", got.SQL)
	}
}

func TestAQueryThatCannotBeBoundedSaysWhy(t *testing.T) {
	got, err := PrepareQuery("WITH x AS (SELECT 1 a) SELECT a FROM x", "SQLServer", 10)
	if err != nil || got.Bounded || got.Why == "" {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, _ = PrepareQuery("SELECT 1", "Teradatum", 10)
	if got.Bounded || !strings.Contains(got.Why, "Teradatum") {
		t.Fatalf("unknown dialect: %+v", got)
	}
}

func TestOnlyASingleReadIsRun(t *testing.T) {
	for _, sql := range []string{
		"DELETE FROM t",
		"SELECT 1; DROP TABLE t",
		"WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d",
		"",
	} {
		if _, err := PrepareQuery(sql, "PostgreSQL", 10); err == nil {
			t.Errorf("%q should be refused", sql)
		}
	}
	// A word that only appears as data or as a quoted name is not a write.
	if _, err := PrepareQuery(`SELECT "update" FROM t WHERE s = 'DELETE; DROP'`, "PostgreSQL", 10); err != nil {
		t.Errorf("literals are data: %v", err)
	}
}

func TestTheQueryRunsWhereItsInputsLive(t *testing.T) {
	def := func(typ, conn, table string) map[string]any {
		return map[string]any{"type": typ, "params": map[string]any{"connection": conn, "table": table}}
	}
	defs := map[string]map[string]any{
		"a":   def("Snowflake", "sf", "A"),
		"b":   def("Snowflake", "sf", "B"),
		"c":   def("PostgreSQL", "pg", "C"),
		"f":   {"type": "Filesystem", "params": map[string]any{"connection": "fs", "path": "/x"}},
		"out": def("Snowflake", "sf", "OUT"),
	}
	got, err := QueryTargetOf([]string{"a", "b"}, []string{"out"}, defs)
	if err != nil || got.Connection != "sf" || got.Type != "Snowflake" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := QueryTargetOf([]string{"a", "c"}, nil, defs); err == nil || !strings.Contains(err.Error(), "pas de connexion unique") {
		t.Fatalf("two connections: %v", err)
	}
	if _, err := QueryTargetOf([]string{"f"}, nil, defs); err == nil || !strings.Contains(err.Error(), "Filesystem") {
		t.Fatalf("not a database: %v", err)
	}
}

func TestRecipeRolesAreAllRead(t *testing.T) {
	var recipe map[string]any
	json.Unmarshal([]byte(`{"inputs":{"main":{"items":[{"ref":"a"}]},"right":{"items":[{"ref":"b"}]}},"outputs":{"main":{"items":[{"ref":"o"}]}}}`), &recipe)
	in := RecipeInputs(recipe)
	if len(in) != 2 || RecipeOutputs(recipe)[0] != "o" {
		t.Fatalf("inputs=%v", in)
	}
}

func TestRunQueryStartsStreamsAndFinishes(t *testing.T) {
	var finished int32
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/public/api/sql/queries/" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&sent)
			fmt.Fprint(w, `{"queryId":"q1","schema":[{"name":"n","type":"bigint"}]}`)
		case r.URL.Path == "/public/api/sql/queries/q1/stream":
			fmt.Fprint(w, "n\n1\n2\n3\n")
		case r.URL.Path == "/public/api/sql/queries/q1/finish-streaming":
			atomic.AddInt32(&finished, 1)
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
	q, _ := PrepareQuery("SELECT n FROM t", "PostgreSQL", 2)
	res, err := c.RunQuery(context.Background(), "P", QueryTarget{Connection: "pg", Type: "PostgreSQL"}, q, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || !res.More || !res.Columns[0].Numeric {
		t.Fatalf("res = %+v", res.DataSample)
	}
	if sent["connection"] != "pg" || !strings.Contains(sent["query"].(string), "LIMIT 3") {
		t.Fatalf("sent = %v", sent)
	}
	if atomic.LoadInt32(&finished) != 1 {
		t.Fatal("finish-streaming was not asked")
	}
}

// A dataset whose schema DSS never computed declares no column; the table is
// asked for its own, and the plan reads through them from then on.
func TestTableColumnsAsksTheTable(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/public/api/sql/queries/" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&sent)
			fmt.Fprint(w, `{"queryId":"q1","schema":[{"name":"id","type":"bigint"},{"name":"pays","type":"string"}]}`)
		case r.URL.Path == "/public/api/sql/queries/q1/stream":
			fmt.Fprint(w, "id\tpays\n1\tFR\n")
		case r.URL.Path == "/public/api/sql/queries/q1/finish-streaming":
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
	plan, why := PlanTable(map[string]any{
		"type":   "PostgreSQL",
		"params": map[string]any{"connection": "pg", "schema": "s", "table": "t"},
	}, VarSources{})
	if plan == nil {
		t.Fatal(why)
	}
	cols, err := c.TableColumns(context.Background(), "P", plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 || cols[1].Name != "pays" || cols[0].Type != "bigint" {
		t.Errorf("colonnes = %+v", cols)
	}
	if q, _ := sent["query"].(string); !strings.Contains(q, `FROM "s"."t"`) {
		t.Errorf("requête = %q", q)
	}
	// The plan now filters against the table's columns.
	if _, err := plan.Where([]FilterTerm{{Column: "pays", Op: "eq", Value: "FR"}}); err != nil {
		t.Errorf("filtre refusé : %v", err)
	}
}
