package dss

import (
	"strings"
	"testing"
)

func sourcesOf(t *testing.T, sql, column string) string {
	t.Helper()
	q := ReadQueryColumns(sql)
	if !q.Parsed {
		t.Fatalf("illisible : %s", q.Reason)
	}
	for _, c := range q.Columns {
		if c.Name == column {
			var out []string
			for _, s := range c.Sources {
				if s.Qualifier != "" {
					out = append(out, s.Qualifier+"."+s.Column)
				} else {
					out = append(out, s.Column)
				}
			}
			return strings.Join(out, ",")
		}
	}
	t.Fatalf("pas de colonne %s", column)
	return ""
}

// A function of several columns reads all of them, and nothing the function
// itself is made of.
func TestAnExpressionReadsEveryColumnAndNothingElse(t *testing.T) {
	cases := []struct{ sql, column, want string }{
		{`SELECT ROUND(SUM(montant) / NULLIF(COUNT(client_id), 0), 2) AS panier FROM T`, "panier", "montant,client_id"},
		{`SELECT COALESCE(a.x, b.y, 0) AS z FROM A a JOIN B b ON a.k = b.k`, "z", "a.x,b.y"},
		{`SELECT y::varchar AS b FROM T`, "b", "y"},
		{`SELECT z::NUMBER(38, 0) + w AS c FROM T`, "c", "z,w"},
		{`SELECT CAST(x AS VARCHAR) AS a FROM T`, "a", "x"},
		{`SELECT DATE_TRUNC(month, d) AS m FROM T`, "m", "d"},
		{`SELECT ${DB}.${SCHEMA}.BLANK_STRING_TO_NULL(numero) AS n FROM T`, "n", "numero"},
		{`SELECT CASE WHEN d = $partition THEN x END AS v FROM T`, "v", "d,x"},
		{`SELECT EXTRACT(YEAR FROM d) AS y FROM T`, "y", "d"},
		{`SELECT DATEDIFF(day, debut, fin) AS n FROM T`, "n", "debut,fin"},
		// Past the first argument a date part's name is a column's.
		{`SELECT DATEADD(day, jour, d) AS n FROM T`, "n", "jour,d"},
		{`SELECT payload:client_id::string AS c FROM T`, "c", "payload"},
		{`SELECT CASE WHEN statut = 'X' THEN montant ELSE 0 END AS m FROM T`, "m", "statut,montant"},
		{`SELECT SUM(x) OVER (PARTITION BY a ORDER BY b) AS cum FROM T`, "cum", "x,a,b"},
	}
	for _, c := range cases {
		if got := sourcesOf(t, c.sql, c.column); got != c.want {
			t.Errorf("%s\n  lit %q, attendait %q", c.sql, got, c.want)
		}
	}
}

func TestAnExpressionSaysWhatKindOfComputationItIs(t *testing.T) {
	cases := []struct{ expr, want string }{
		{`SUM(x)`, "agg"},
		{`ROUND(AVG(x), 2)`, "agg"},
		{`SUM(x) OVER (PARTITION BY a)`, "window"},
		{`ROW_NUMBER() OVER (ORDER BY a)`, "window"},
		{`CASE WHEN a THEN b ELSE c END`, "case"},
		{`CASE WHEN a THEN SUM(b) END`, "agg"},
		{`CAST(x AS VARCHAR)`, "cast"},
		{`x::varchar`, "cast"},
		{`x::number(38, 2)`, "cast"},
		{`COALESCE(a, b)`, "func"},
		{`CAST(COALESCE(a, b) AS VARCHAR)`, "func"},
		{`a + b`, "expr"},
		{`a || '-' || b`, "expr"},
	}
	for _, c := range cases {
		if got := exprKind(c.expr, scanExpression(c.expr)); got != c.want {
			t.Errorf("%s : %q, attendait %q", c.expr, got, c.want)
		}
	}
}

// A query inside the expression is read as its own query: its columns are the
// expression's, through the tables it reads.
func TestAScalarSubqueryIsFollowed(t *testing.T) {
	q := ReadQueryColumns(`SELECT montant * (SELECT MAX(taux) FROM fx) AS ttc FROM T`)
	got := q.Columns[0]
	if len(got.Sources) != 2 || got.Sources[0].Column != "montant" || got.Sources[1] != (ColumnRef{Qualifier: "fx", Column: "taux"}) {
		t.Errorf("sources = %+v", got.Sources)
	}
	if got.Unread != "" {
		t.Errorf("rien n'était illisible : %q", got.Unread)
	}
}

func TestASubqueryThatCannotBeReadIsSaid(t *testing.T) {
	q := ReadQueryColumns(`SELECT (SELECT * FROM fx) AS v, a FROM T`)
	if !strings.Contains(q.Columns[0].Unread, "sous-requête") {
		t.Errorf("la sous-requête illisible n'est pas dite : %+v", q.Columns[0])
	}
}

// The computation lives in the CTE and the final SELECT only renames it: the
// expression to show is the one that computed it.
func TestAColumnRecopiedFromACTEKeepsItsComputation(t *testing.T) {
	q := ReadQueryColumns(`WITH base AS (SELECT SUM(m) AS total FROM t) SELECT total AS ca FROM base`)
	got := q.Columns[0]
	if !got.Derived || got.Expr != "SUM(m)" || got.Kind != "agg" {
		t.Errorf("ca = %+v", got)
	}
}

func TestAColumnWrappingAComputedCTEColumnSaysWhatWasInside(t *testing.T) {
	q := ReadQueryColumns(`WITH base AS (SELECT SUM(m) AS total FROM t) SELECT ROUND(total, 2) AS ca FROM base`)
	got := q.Columns[0]
	if got.Expr != "ROUND(total, 2)" || got.Inner != "SUM(m)" || got.Kind != "func" {
		t.Errorf("ca = %+v", got)
	}
}
