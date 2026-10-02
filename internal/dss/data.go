package dss

// Looking at rows: the first lines of a dataset, and the first lines a recipe's
// query returns.
//
// Both come back from DSS as a stream, not as JSON, and both can be enormous —
// a dataset is read whole unless the reader stops, and a query computes
// whatever it computes. So this file reads a bounded number of rows and then
// hangs up, and it is careful to say what that means: rows shown in the order
// DSS streams them are the *first* rows, not a sample, and a query that could
// not be bounded on the database side ran whole even if only a hundred of its
// rows were read.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// SampleLimit is how many rows a preview shows. Enough to see what the data
// looks like, few enough that a panel of them stays a panel.
const SampleLimit = 100

// cellLimit is where a value is cut. A free-text column of a real instance can
// hold a whole document per row, and a preview is for recognising values.
const cellLimit = 400

// maxStream bounds what is read from a stream, rows or no rows.
const maxStream = 16 << 20

// SampleColumn is one column of a preview.
type SampleColumn struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`

	// Numeric aligns the column right. Decided here from the declared type, so
	// that the page does not have to know DSS's type names.
	Numeric bool `json:"numeric,omitempty"`
}

// DataSample is a bounded read of rows, with what it covers.
type DataSample struct {
	Columns []SampleColumn `json:"columns"`
	Rows    [][]string     `json:"rows"`

	// More says there were rows past the last one shown. False means every row
	// is on screen, which is a statement about the data and is only made when
	// the stream actually ended.
	More  bool `json:"more"`
	Limit int  `json:"limit"`

	// Notes are what the reader should know to read the rows right: that they
	// are the first ones and not a sample, that an empty cell may be a NULL,
	// that a long value was cut.
	Notes []string `json:"notes,omitempty"`

	// Profiles and Orders are one per column, in Columns' order: what the rows
	// read show of each, and the two orders each sorts them in.
	Profiles []ColumnProfile `json:"profiles"`
	Orders   []ColumnOrder   `json:"orders"`

	// Cut lists the cells, as [row, column], whose value was cut. Filtering
	// on what such a cell shows would be filtering on another value.
	Cut [][2]int `json:"cut,omitempty"`

	// Filter is what the rows were read through, when they were; Operators
	// is what a column of each kind can be filtered with, set only where a
	// filter can be sent — a dataset, not a query's result.
	Filter    *SampleFilter         `json:"filter,omitempty"`
	Operators map[string][]FilterOp `json:"operators,omitempty"`
}

// SampleFilter is a filter as it was sent, and what came of it.
type SampleFilter struct {
	Terms   []FilterTerm `json:"terms"`
	Formula string       `json:"formula"`

	// Ignored counts the rows DSS returned that do not pass the filter: an
	// instance that does not apply it. The rows are then shown for what they
	// are — unfiltered.
	Ignored int `json:"ignored,omitempty"`
}

// DatasetSample reads the first rows of a dataset, with its declared types —
// the first that pass filter, when there is one, evaluated by DSS on the whole
// dataset.
func (c *Client) DatasetSample(ctx context.Context, projectKey, name string, schema []Column, limit int, filter []FilterTerm) (*DataSample, error) {
	if limit <= 0 {
		limit = SampleLimit
	}
	var formula string
	if len(filter) > 0 {
		var err error
		if formula, err = FilterFormula(filter, schema); err != nil {
			return nil, err
		}
	}
	// One more than shown: the only way to know there are more rows without
	// reading all of them.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	q := url.Values{"format": {"tsv-excel-header"}}
	if formula != "" {
		q.Set("filter", formula)
	}
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name) + "/data/"
	var header []string
	var rows [][]string
	var more bool
	err := c.stream(ctx, http.MethodGet, path, q, nil, func(r io.Reader) error {
		var err error
		header, rows, more, err = readTSV(r, true, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	// Checked before buildSample cuts the long values: a « contient » can
	// match past the cut.
	ignored := 0
	if formula != "" {
		ignored = unfiltered(header, schema, rows, filter)
	}
	out := buildSample(header, schema, rows, more, limit)
	out.Operators = FilterOperators()
	first := "Les premières lignes, dans l'ordre où DSS les lit : ce n'est pas un échantillon."
	if formula != "" {
		out.Filter = &SampleFilter{Terms: filter, Formula: formula, Ignored: ignored}
		switch {
		case ignored > 0:
			verb := "ne le passe pas"
			if ignored > 1 {
				verb = "ne le passent pas"
			}
			first = fmt.Sprintf("DSS n'a pas appliqué le filtre : %d ligne%s sur %d %s. Ces lignes sont les premières du dataset, non filtrées.",
				ignored, plural(ignored), len(rows), verb)
		case len(rows) == 0:
			first = "Aucune ligne du dataset ne passe ce filtre : DSS l'a évalué sur toutes."
		case more:
			first = "Les premières lignes qui passent le filtre, évalué par DSS sur tout le dataset. Pour en trouver cent, DSS a pu en lire beaucoup plus."
		default:
			first = "Toutes les lignes du dataset qui passent le filtre, évalué par DSS sur tout le dataset."
		}
	}
	out.Notes = append([]string{first}, out.Notes...)
	return out, nil
}

// buildSample puts the header, the declared types and the rows together.
func buildSample(header []string, schema []Column, rows [][]string, more bool, limit int) *DataSample {
	types := map[string]string{}
	for _, c := range schema {
		types[c.Name] = c.Type
	}
	out := &DataSample{Rows: rows, More: more, Limit: limit, Columns: make([]SampleColumn, 0, len(header))}
	for _, h := range header {
		t := types[h]
		out.Columns = append(out.Columns, SampleColumn{Name: h, Type: t, Numeric: numericType(t)})
	}
	if out.Rows == nil {
		out.Rows = [][]string{}
	}
	out.Profiles = make([]ColumnProfile, len(out.Columns))
	out.Orders = make([]ColumnOrder, len(out.Columns))
	for j, c := range out.Columns {
		out.Profiles[j], out.Orders[j] = profileColumn(out.Rows, j, c.Numeric)
	}
	cut := false
	empty := false
	for r, row := range out.Rows {
		for i, v := range row {
			if len(v) > cellLimit {
				row[i] = truncateRunes(v, cellLimit) + "…"
				out.Cut = append(out.Cut, [2]int{r, i})
				cut = true
			}
			if v == "" {
				empty = true
			}
		}
	}
	if empty {
		out.Notes = append(out.Notes, "Une cellule vide peut être une chaîne vide ou un NULL : l'export de DSS ne les distingue pas.")
	}
	if cut {
		out.Notes = append(out.Notes, fmt.Sprintf("Les valeurs de plus de %d caractères sont coupées.", cellLimit))
	}
	return out
}

func truncateRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Back to the start of a rune: a cut in the middle of an é is a byte
	// sequence the page would draw as a replacement character.
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

func numericType(t string) bool {
	switch strings.ToLower(t) {
	case "tinyint", "smallint", "int", "bigint", "float", "double", "decimal", "number", "numeric", "integer", "real":
		return true
	}
	return false
}

// readTSV reads DSS's "tsv-excel" export: tab-separated, quoted like Excel does
// when a value holds a tab, a newline or a quote. It reads at most limit rows
// and reports whether another one followed.
func readTSV(r io.Reader, withHeader bool, limit int) (header []string, rows [][]string, more bool, err error) {
	cr := csv.NewReader(io.LimitReader(r, maxStream))
	cr.Comma = '\t'
	cr.LazyQuotes = true
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = false
	if withHeader {
		header, err = cr.Read()
		if errors.Is(err, io.EOF) {
			return nil, nil, false, nil
		}
		if err != nil {
			return nil, nil, false, fmt.Errorf("en-tête illisible : %w", err)
		}
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return header, rows, false, nil
		}
		if err != nil {
			return header, rows, false, fmt.Errorf("ligne %d illisible : %w", len(rows)+1, err)
		}
		if len(rows) == limit {
			return header, rows, true, nil
		}
		rows = append(rows, rec)
	}
}

// stream sends a request and hands the body to read, which may stop early:
// the connection is closed when read returns, which is how a stream of a
// million rows is left after a hundred. Same concurrency lanes as do; no
// retries, since a stream half-read cannot be resumed.
func (c *Client) stream(ctx context.Context, method, path string, query url.Values, body any, read func(io.Reader) error) error {
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return fmt.Errorf("dss: encoding body for %s %s: %w", method, path, err)
		}
	}
	if isBackground(ctx) {
		select {
		case c.bg <- struct{}{}:
			defer func() { <-c.bg }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if encoded != nil {
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return fmt.Errorf("dss: building request %s %s: %w", method, path, err)
	}
	req.SetBasicAuth(c.apiKey, "")
	if encoded != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("dss: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return &APIError{Status: resp.StatusCode, Method: method, Path: path, Message: errorMessage(payload)}
	}
	return read(resp.Body)
}

// ---- running a recipe's query ----

// QueryTarget is where a SQL recipe runs: the connection its inputs share, and
// what kind of database that is.
type QueryTarget struct {
	Connection string `json:"connection"`
	Type       string `json:"type"`
}

// recipeRefs lists the datasets a recipe definition names in a role block,
// every role included: a join's second input is in "main" on some versions
// and in a role of its own on others.
func recipeRefs(recipe map[string]any, block string) []string {
	roles, _ := recipe[block].(map[string]any)
	var out []string
	for _, role := range roles {
		r, _ := role.(map[string]any)
		items, _ := r["items"].([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			if ref := firstString(m, "ref"); ref != "" {
				out = append(out, ref)
			}
		}
	}
	return out
}

// RecipeInputs and RecipeOutputs read a recipe definition's datasets.
func RecipeInputs(recipe map[string]any) []string  { return recipeRefs(recipe, "inputs") }
func RecipeOutputs(recipe map[string]any) []string { return recipeRefs(recipe, "outputs") }

// QueryTargetOf works out where a recipe's query runs, from the definitions
// of its inputs — or of its output, for a query that reads no dataset DSS
// knows. It refuses rather than picks: inputs on two connections, or on one
// that is not a database, have no single place to run.
func QueryTargetOf(inputs, outputs []string, defs map[string]map[string]any) (QueryTarget, error) {
	names := inputs
	if len(names) == 0 {
		names = outputs
	}
	if len(names) == 0 {
		return QueryTarget{}, fmt.Errorf("la recipe ne déclare ni entrée ni sortie : aucune connexion où l'exécuter")
	}
	var target QueryTarget
	var first string
	for _, name := range names {
		def := defs[name]
		if def == nil {
			return QueryTarget{}, fmt.Errorf("définition de %s illisible : sa connexion est inconnue", name)
		}
		params, _ := def["params"].(map[string]any)
		conn := firstString(params, "connection")
		typ := firstString(def, "type")
		if conn == "" || firstString(params, "table") == "" {
			return QueryTarget{}, fmt.Errorf("%s est sur une connexion %s, pas dans une base : la requête ne peut pas s'exécuter telle quelle", name, nonEmpty(typ, "inconnue"))
		}
		if first == "" {
			first, target = name, QueryTarget{Connection: conn, Type: typ}
			continue
		}
		if conn != target.Connection {
			return QueryTarget{}, fmt.Errorf("%s est sur %s et %s sur %s : pas de connexion unique où exécuter la requête", first, target.Connection, name, conn)
		}
	}
	return target, nil
}

// writeWords are what a query that only reads never says. A sql_query recipe
// is a SELECT by contract, and this client runs nothing else: a preview that
// could delete rows is not a preview.
var writeWords = regexp.MustCompile(`(?i)\b(insert|update|delete|merge|drop|create|alter|truncate|grant|revoke|call|exec|execute|copy|unload|put)\b`)

// PreparedQuery is a recipe's query as it will be sent.
type PreparedQuery struct {
	SQL string `json:"sql"`

	// Bounded says the database is told to stop at the limit. When it is not,
	// the query runs whole and only its first rows are read — which on a large
	// join is the whole cost for a hundred rows, and is asked about first.
	Bounded bool   `json:"bounded"`
	Why     string `json:"why,omitempty"`
}

// PrepareQuery makes a recipe's (substituted) SQL into what is sent: comments
// out, the trailing semicolon out, refused if it is not a single read, and
// wrapped in the dialect's way of saying "at most n rows" when there is one.
func PrepareQuery(sql, dbType string, limit int) (PreparedQuery, error) {
	clean := strings.TrimSpace(stripComments(sql))
	for strings.HasSuffix(clean, ";") {
		clean = strings.TrimSpace(strings.TrimSuffix(clean, ";"))
	}
	if clean == "" {
		return PreparedQuery{}, fmt.Errorf("la requête est vide")
	}
	statements := 0
	for _, part := range splitTopLevel(clean, ';') {
		if strings.TrimSpace(part) != "" {
			statements++
		}
	}
	if statements > 1 {
		return PreparedQuery{}, fmt.Errorf("plusieurs instructions séparées par « ; » : seule une requête de lecture s'exécute ici")
	}
	if !hasWordPrefix(clean, "select") && !hasWordPrefix(clean, "with") {
		return PreparedQuery{}, fmt.Errorf("la requête ne commence ni par SELECT ni par WITH : seule une lecture s'exécute ici")
	}
	if m := writeWords.FindString(blankLiterals(clean)); m != "" {
		return PreparedQuery{}, fmt.Errorf("la requête contient %s : seule une lecture s'exécute ici", strings.ToUpper(m))
	}

	n := limit + 1 // one more than shown, to know whether there are more
	body := "SELECT * FROM (\n" + clean + "\n) dku_apercu"
	orderBy := firstTopLevel(clean, "order by") >= 0
	with := hasWordPrefix(clean, "with")
	switch dialectOf(dbType) {
	case "limit":
		return PreparedQuery{SQL: fmt.Sprintf("%s LIMIT %d", body, n), Bounded: true}, nil
	case "fetch":
		return PreparedQuery{SQL: fmt.Sprintf("%s FETCH FIRST %d ROWS ONLY", body, n), Bounded: true}, nil
	case "rownum":
		return PreparedQuery{SQL: fmt.Sprintf("SELECT * FROM (\n%s\n) WHERE ROWNUM <= %d", clean, n), Bounded: true}, nil
	case "top":
		// SQL Server takes neither a WITH nor an ORDER BY inside a derived
		// table. Rewriting either is rewriting the query, so it is sent as it
		// is, and said.
		if with || orderBy {
			return PreparedQuery{SQL: clean, Why: "sur " + dbType + ", une requête avec WITH ou ORDER BY ne se limite pas sans être réécrite"}, nil
		}
		return PreparedQuery{SQL: fmt.Sprintf("SELECT TOP %d * FROM (\n%s\n) dku_apercu", n, clean), Bounded: true}, nil
	}
	return PreparedQuery{SQL: clean, Why: "la façon de limiter une requête sur " + nonEmpty(dbType, "cette base") + " n'est pas connue ici"}, nil
}

// dialectOf is how a database says "the first n rows", by DSS dataset type.
func dialectOf(dbType string) string {
	switch strings.ToLower(dbType) {
	case "postgresql", "snowflake", "redshift", "greenplum", "mysql", "vertica", "bigquery",
		"athena", "databricks", "trino", "presto", "sparksql", "saphana", "exasol", "netezza", "singlestore":
		return "limit"
	case "db2":
		return "fetch"
	case "oracle":
		return "rownum"
	case "sqlserver", "synapse", "teradata":
		return "top"
	}
	return ""
}

// blankLiterals replaces what is inside strings and quoted names with spaces,
// so that a word search sees only the query's own words: a status called
// 'DELETE' is data.
func blankLiterals(sql string) string {
	b := []byte(sql)
	sc := &scanner{s: sql}
	for sc.i < len(sql) {
		at := sc.i
		wasIn := sc.inString || sc.inQuoted
		sc.step()
		if wasIn || sc.inString || sc.inQuoted {
			b[at] = ' '
		}
	}
	return string(b)
}

// QueryResult is a recipe's query, run.
type QueryResult struct {
	*DataSample
	Sent      PreparedQuery `json:"sent"`
	Target    QueryTarget   `json:"target"`
	ElapsedMS int64         `json:"elapsedMs"`
}

// RunQuery sends a prepared query to a connection and reads its first rows.
//
// DSS's query API is three calls: start, stream, and a last one that reports
// a failure that happened after the first rows were sent. When the stream was
// left early the last call is asked anyway and a complaint from it about the
// stream being cut is not a failure of the query.
func (c *Client) RunQuery(ctx context.Context, projectKey string, target QueryTarget, q PreparedQuery, limit int) (*QueryResult, error) {
	start := time.Now()
	var started struct {
		QueryID string   `json:"queryId"`
		Schema  []Column `json:"schema"`
	}
	body := map[string]any{
		"query":      q.SQL,
		"connection": target.Connection,
		"type":       "sql",
		"projectKey": projectKey,
	}
	if err := c.post(ctx, "/sql/queries/", nil, body, &started); err != nil {
		return nil, err
	}
	if started.QueryID == "" {
		return nil, fmt.Errorf("DSS n'a pas rendu d'identifiant pour la requête")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	var header []string
	var rows [][]string
	var more bool
	err := c.stream(streamCtx, http.MethodGet, "/sql/queries/"+escape(started.QueryID)+"/stream",
		url.Values{"format": {"tsv-excel-header"}}, nil, func(r io.Reader) error {
			var err error
			header, rows, more, err = readTSV(r, true, limit)
			return err
		})
	cancel()
	if err != nil {
		return nil, err
	}
	finish := c.get(ctx, "/sql/queries/"+escape(started.QueryID)+"/finish-streaming", url.Values{"type": {"sql"}}, nil)
	if finish != nil && !more {
		return nil, finish
	}
	if len(header) == 0 {
		for _, col := range started.Schema {
			header = append(header, col.Name)
		}
	}
	sample := buildSample(header, started.Schema, rows, more, limit)
	return &QueryResult{DataSample: sample, Sent: q, Target: target, ElapsedMS: time.Since(start).Milliseconds()}, nil
}
