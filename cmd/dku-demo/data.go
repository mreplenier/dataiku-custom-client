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
	"unicode/utf8"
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
	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.Name
	}
	writeRows(w, header, tableRows(cols, n, seed, false))
}

func writeRows(w io.Writer, header []string, rows [][]string) {
	tw := csv.NewWriter(w)
	tw.Comma = '\t'
	tw.Write(header)
	for _, rec := range rows {
		tw.Write(rec)
	}
	tw.Flush()
}

// ---- the query API ----

// wrapped is the client's "at most n rows" in the dialect of a Snowflake
// table, which is what the demo's derived datasets are.
var wrapped = regexp.MustCompile(`(?s)^SELECT \* FROM \(\n(.*)\n\) dku_apercu LIMIT (\d+)$`)
var fromTable = regexp.MustCompile(`(?i)\bFROM\s+"([^"]+)"`)
var fromQualified = regexp.MustCompile(`(?i)\bFROM\s+((?:"[^"]+"\.?)+)`)

type demoQuery struct {
	cols []column
	rows int
	seed string

	// out, when set, is the answer already computed: a read of a table the
	// client wrote itself.
	out [][]string
}

// queryAPI serves /sql/queries/ for one instance.
type queryAPI struct {
	mu       sync.Mutex
	projects map[string]*project
	queries  map[string]*demoQuery
	seq      int
	drift    bool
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
		if dq.out != nil {
			header := make([]string, len(dq.cols))
			for i, c := range dq.cols {
				header[i] = c.Name
			}
			writeRows(w, header, dq.out)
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
	if msg := misspelt(sql); msg != "" {
		return nil, msg
	}
	if dq, msg, ok := q.browse(p, projectKey, sql); ok {
		return dq, msg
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
		// The same, as someone writes it by hand: database, schema and table.
		if cols == nil {
			if m := fromQualified.FindStringSubmatch(inner); m != nil {
				if name, found := tableOf(p, m[1]); found {
					cols = p.columnsOf(name)
				}
			}
		}
	}
	if len(cols) == 0 {
		return nil, "SQL compilation error: les colonnes du résultat n'ont pas pu être déterminées"
	}
	return &demoQuery{cols: cols, rows: rows, seed: inner}, ""
}

// misspeltWord is a keyword typed wrong, the slip a real compiler is most
// often asked about.
var misspeltWord = regexp.MustCompile(`(?i)\b(?:FORM|SELCT|SLECT|WEHRE|WHRE|GROPU|ODER|JION)\b`)

// misspelt answers a misspelt keyword as Snowflake does: the line and the
// column of the word in the text it received — the wrapped one, comments out
// and variables replaced — so that the client has to read the place back onto
// what was typed.
func misspelt(sql string) string {
	loc := misspeltWord.FindStringIndex(sql)
	if loc == nil {
		return ""
	}
	before := sql[:loc[0]]
	line := strings.Count(before, "\n") + 1
	col := utf8.RuneCountInString(before[strings.LastIndex(before, "\n")+1:])
	return fmt.Sprintf("SQL compilation error:\nsyntax error line %d at position %d unexpected '%s'.", line, col, sql[loc[0]:loc[1]])
}

// roleOf is a recipe's inputs or outputs as DSS groups them: one role, "main".
func roleOf(refs []string) map[string]any {
	items := make([]any, 0, len(refs))
	for _, ref := range refs {
		items = append(items, map[string]any{"ref": ref})
	}
	return map[string]any{"main": map[string]any{"items": items}}
}
