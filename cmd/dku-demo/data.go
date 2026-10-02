package main

// Rows, demo side: a dataset's content, and what a query returns.
//
// Both are generated, and generated from the same place — the column's name
// and type — so that a query run on `agences` and the preview of `agences` show
// the same kind of values. They are deterministic: the same dataset shows the
// same rows every time, which is what lets a screenshot be compared with the
// next one.
//
// The query API is DSS's three calls — start, stream, finish — and the demo
// reads the SQL it is sent the way the schema question does: the last SELECT
// list names the columns. A query whose columns it cannot read is refused with
// a database's kind of message, which is the failure path the editor has to
// show.

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
)

// demoRows is how many rows a demo table holds.
const demoRows = 240

var pools = map[string][]string{
	"statut":           {"ACTIF", "ACTIF", "ACTIF", "RESILIE", "SUSPENDU", ""},
	"segment":          {"PARTICULIER", "PROFESSIONNEL", "ENTREPRISE", "AGRICOLE"},
	"region":           {"Île-de-France", "Bretagne", "Occitanie", "Grand Est", "Normandie"},
	"libelle_garantie": {"Dommages collision", "Bris de glace", "Vol", "Incendie", "Responsabilité civile"},
	"libelle_agence":   {"PARIS OPERA", "RENNES CENTRE", "TOULOUSE CAPITOLE", "NANCY STANISLAS", "CAEN PORT"},
	"nom_client":       {"Martin", "Bernard", "Dubois", "Thomas", "Robert", "Richard", "Petit"},
	"devise":           {"EUR", "EUR", "EUR", "USD", "CHF"},
	"pays":             {"FR", "FR", "BE", "ES", "DE"},
}

// cell is one value of a generated table.
func cell(c column, row int, seed string) string {
	r := newRNG(seed + ":" + c.Name + ":" + strconv.Itoa(row))
	switch c.Type {
	case "bigint":
		if strings.HasSuffix(c.Name, "_id") {
			return strconv.Itoa(100000 + row*7 + r.next(7))
		}
		return strconv.Itoa(r.next(100000))
	case "int":
		return strconv.Itoa(r.next(12))
	case "double":
		return fmt.Sprintf("%.2f", float64(r.next(250000))/100)
	case "date":
		d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, (row*3+r.next(30))%900)
		return d.Format("2006-01-02")
	}
	if pool, ok := pools[c.Name]; ok {
		return pool[r.next(len(pool))]
	}
	if rest, ok := strings.CutPrefix(c.Name, "code_"); ok && rest != "" {
		return strings.ToUpper(rest[:min(2, len(rest))]) + fmt.Sprintf("%03d", r.next(60))
	}
	return strings.ToUpper(c.Name) + "_" + strconv.Itoa(row+1)
}

// writeTSV writes rows in DSS's tsv-excel shape, header first.
func writeTSV(w io.Writer, cols []column, n int, seed string) {
	writeFilteredTSV(w, cols, n, seed, nil)
}

// writeFilteredTSV writes the rows among the first n that pass every term,
// the way DSS evaluates its filter parameter: on the whole table, while it
// streams.
func writeFilteredTSV(w io.Writer, cols []column, n int, seed string, terms []dss.FilterTerm) {
	tw := csv.NewWriter(w)
	tw.Comma = '\t'
	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.Name
	}
	tw.Write(header)
	at := map[string]int{}
	for i, c := range cols {
		at[c.Name] = i
	}
rows:
	for row := 0; row < n; row++ {
		rec := make([]string, len(cols))
		for i, c := range cols {
			rec[i] = cell(c, row, seed)
		}
		for _, t := range terms {
			i, ok := at[t.Column]
			if !ok || !t.Matches(rec[i], numericDemo[cols[i].Type]) {
				continue rows
			}
		}
		tw.Write(rec)
	}
	tw.Flush()
}

// formulaTerm reads back each kind of term the client writes. The demo has
// no formula engine: anything else is refused the way DSS refuses a formula
// it cannot parse, which is the path the panel has to show.
var formulaTerm = []struct {
	re *regexp.Regexp
	op string
}{
	{regexp.MustCompile(`^strval\("((?:[^"\\]|\\.)*)"\) == "((?:[^"\\]|\\.)*)"$`), "eq"},
	{regexp.MustCompile(`^strval\("((?:[^"\\]|\\.)*)"\) != "((?:[^"\\]|\\.)*)"$`), "ne"},
	{regexp.MustCompile(`^contains\(toLowercase\(strval\("((?:[^"\\]|\\.)*)"\)\), "((?:[^"\\]|\\.)*)"\)$`), "contains"},
	{regexp.MustCompile(`^startsWith\(strval\("((?:[^"\\]|\\.)*)"\), "((?:[^"\\]|\\.)*)"\)$`), "starts"},
	{regexp.MustCompile(`^isBlank\(strval\("((?:[^"\\]|\\.)*)"\)\)$`), "empty"},
	{regexp.MustCompile(`^isNonBlank\(strval\("((?:[^"\\]|\\.)*)"\)\)$`), "nonempty"},
	{regexp.MustCompile(`^numval\("((?:[^"\\]|\\.)*)"\) (==|!=|>=|<=|>|<) (-?[0-9.e+]+)$`), "num"},
}

// applyFilter is off for an instance that ignores the data endpoint's filter
// parameter and streams every row anyway — which the client has to catch.
var applyFilter = true

// numericDemo are the demo's types that the client compares as numbers.
var numericDemo = map[string]bool{"bigint": true, "int": true, "double": true}

var numOps = map[string]string{"==": "eq", "!=": "ne", ">": "gt", ">=": "ge", "<": "lt", "<=": "le"}

func parseFilter(formula string) ([]dss.FilterTerm, error) {
	unquote := strings.NewReplacer(`\"`, `"`, `\\`, `\`)
	var terms []dss.FilterTerm
	for _, part := range strings.Split(formula, " && ") {
		var term *dss.FilterTerm
		for _, f := range formulaTerm {
			m := f.re.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				continue
			}
			t := dss.FilterTerm{Column: unquote.Replace(m[1]), Op: f.op}
			switch {
			case f.op == "num":
				t.Op, t.Value = numOps[m[2]], m[3]
			case len(m) > 2:
				t.Value = unquote.Replace(m[2])
			}
			term = &t
			break
		}
		if term == nil {
			return nil, fmt.Errorf("Formula error: cannot parse %q", part)
		}
		terms = append(terms, *term)
	}
	return terms, nil
}

// ---- the query API ----

// wrapped is the client's "at most n rows" in the dialect of a Snowflake
// table, which is what the demo's derived datasets are.
var wrapped = regexp.MustCompile(`(?s)^SELECT \* FROM \(\n(.*)\n\) dku_apercu LIMIT (\d+)$`)
var fromTable = regexp.MustCompile(`(?i)\bFROM\s+"([^"]+)"`)

type demoQuery struct {
	cols []column
	rows int
	seed string
}

// queryAPI serves /sql/queries/ for one instance.
type queryAPI struct {
	mu       sync.Mutex
	projects map[string]*project
	queries  map[string]*demoQuery
	seq      int
}

func (q *queryAPI) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/public/api/sql/queries/")
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case path == "" && r.Method == http.MethodPost:
		var in struct {
			Query      string `json:"query"`
			Connection string `json:"connection"`
			ProjectKey string `json:"projectKey"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		dq, msg := q.plan(in.ProjectKey, in.Query)
		if dq == nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"message": msg, "errorType": "java.sql.SQLException"})
			return
		}
		q.seq++
		id := fmt.Sprintf("demo_query_%d", q.seq)
		q.queries[id] = dq
		schema := make([]map[string]string, len(dq.cols))
		for i, c := range dq.cols {
			schema[i] = map[string]string{"name": c.Name, "type": c.Type}
		}
		json.NewEncoder(w).Encode(map[string]any{"queryId": id, "schema": schema})
	case strings.HasSuffix(path, "/stream"):
		dq := q.queries[strings.TrimSuffix(path, "/stream")]
		if dq == nil {
			http.NotFound(w, r)
			return
		}
		writeTSV(w, dq.cols, dq.rows, dq.seed)
	case strings.HasSuffix(path, "/finish-streaming"):
		delete(q.queries, strings.TrimSuffix(path, "/finish-streaming"))
		w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

// plan works out what a query returns, or the message a database would give
// for one it cannot run.
func (q *queryAPI) plan(projectKey, sql string) (*demoQuery, string) {
	p := q.projects[projectKey]
	if p == nil {
		return nil, "projet inconnu : " + projectKey
	}
	if strings.Contains(sql, "${") {
		return nil, "SQL compilation error: syntax error unexpected '$'"
	}
	rows := demoRows
	inner := sql
	if m := wrapped.FindStringSubmatch(sql); m != nil {
		inner = m[1]
		if n, err := strconv.Atoi(m[2]); err == nil && n < rows {
			rows = n
		}
	}
	cols := outputColumns("\n" + inner)
	if cols == nil {
		// SELECT * FROM one table: that table's columns.
		if m := fromTable.FindStringSubmatch(inner); m != nil {
			for ref := range p.nodes {
				if table(ref) == m[1] {
					cols = p.columnsOf(ref)
					break
				}
			}
		}
	}
	if len(cols) == 0 {
		return nil, "SQL compilation error: les colonnes du résultat n'ont pas pu être déterminées"
	}
	return &demoQuery{cols: cols, rows: rows, seed: inner}, ""
}

// roleOf is a recipe's inputs or outputs as DSS groups them: one role, "main".
func roleOf(refs []string) map[string]any {
	items := make([]any, 0, len(refs))
	for _, ref := range refs {
		items = append(items, map[string]any{"ref": ref})
	}
	return map[string]any{"main": map[string]any{"items": items}}
}
