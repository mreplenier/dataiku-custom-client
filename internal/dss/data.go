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
	Terms []FilterTerm `json:"terms"`

	// Ignored counts the rows returned that do not pass the filter: an
	// instance that did not apply it. The rows are then shown for what they
	// are — unfiltered.
	Ignored int `json:"ignored,omitempty"`
}

// ReadSource is where the rows were read, and exactly what was sent there.
type ReadSource struct {
	// Kind is "dss" — the dataset's data endpoint — or "sql", a query on the
	// dataset's table through DSS's query API.
	Kind       string `json:"kind"`
	Connection string `json:"connection,omitempty"`
	Type       string `json:"type,omitempty"`
	SQL        string `json:"sql,omitempty"`
	Formula    string `json:"formula,omitempty"`
	// Direct is what answered the query instead of DSS, when it was not DSS.
	Direct   string `json:"direct,omitempty"`
	Sampling string `json:"sampling,omitempty"`

	// Fallback is why a read that could have gone to the database did not.
	Fallback string `json:"fallback,omitempty"`
	// Why is said of every read that went through DSS although a direct
	// connection is set up: the panel names it even when no filter was asked
	// for, since the person expects these reads to bypass DSS.
	Why string `json:"why,omitempty"`
}

// DatasetRead is a read of a dataset, as the panel shows it.
type DatasetRead struct {
	*DataSample
	Source ReadSource `json:"source"`

	// AllColumns is the whole schema, for choosing the columns to show:
	// Columns holds only the ones read.
	AllColumns []SampleColumn `json:"allColumns"`

	// Sorted is the order the database applied to the whole dataset; Random
	// says the rows were drawn at random. Neither is set when not applied.
	Sorted *SortKey `json:"sorted,omitempty"`
	Random bool     `json:"random,omitempty"`

	// Queryable says the table can be asked directly — sorted, counted,
	// sampled by the database; QueryNote is why not, when it cannot.
	Queryable bool   `json:"queryable"`
	QueryNote string `json:"queryNote,omitempty"`
}

// samplingRandom is DSS's sampling method for "n rows at random", in the
// shape its own Python client sends.
const samplingRandom = "RANDOM_FIXED_NB"

// DatasetSample reads a dataset through DSS's data endpoint: the first rows,
// those that pass filter — evaluated by DSS on the whole dataset — or rows
// drawn at random. Only the columns asked for are streamed, plus those the
// filter needs to be checked.
func (c *Client) DatasetSample(ctx context.Context, projectKey, name string, schema []Column, limit int, spec ReadSpec) (*DatasetRead, error) {
	if limit <= 0 {
		limit = SampleLimit
	}
	if spec.Sort != nil {
		return nil, fmt.Errorf("l'endpoint de données de DSS ne trie pas")
	}
	var formula string
	if len(spec.Filter) > 0 {
		var err error
		if formula, err = FilterFormula(spec.Filter, schema); err != nil {
			return nil, err
		}
	}
	src := ReadSource{Kind: "dss", Formula: formula}
	q := url.Values{"format": {"tsv-excel-header"}}
	if formula != "" {
		q.Set("filter", formula)
	}
	read := readColumns(spec, schema)
	if len(spec.Columns) > 0 {
		q.Set("columns", strings.Join(read, ","))
	}
	if spec.Random {
		src.Sampling = fmt.Sprintf(`{"samplingMethod":%q,"maxRecords":%d}`, samplingRandom, limit+1)
		q.Set("sampling", src.Sampling)
	}
	header, rows, more, err := c.dataRows(ctx, projectKey, name, q, limit)
	if err != nil {
		return nil, err
	}
	out := finishRead(header, rows, more, limit, schema, spec, src)
	if spec.Random {
		// A sampling parameter an instance ignored gives the first rows,
		// which would then be shown as drawn at random. The first rows are
		// read again — a hundred, cheap — and compared.
		head := q
		head.Del("sampling")
		hh, hrows, hmore, herr := c.dataRows(ctx, projectKey, name, head, limit)
		switch {
		case herr != nil:
			out.Notes = append([]string{"Tirées au hasard par DSS (non vérifié : la relecture des premières lignes a échoué)."}, out.Notes...)
			out.Random = true
		case !hmore:
			out.Notes = append([]string{"Le dataset tient en moins de lignes que l'aperçu : l'échantillon est le dataset entier."}, out.Notes...)
		case sameRows(hh, hrows, header, rows):
			out.Notes = append([]string{"DSS a rendu les premières lignes : cette instance n'a pas appliqué l'échantillonnage demandé."}, out.Notes...)
		default:
			out.Random = true
			out.Notes = append([]string{"Tirées au hasard par DSS parmi tout le dataset : un autre tirage donnera d'autres lignes."}, out.Notes...)
		}
	}
	return out, nil
}

// dataRows streams the data endpoint and hangs up after limit+1 rows.
func (c *Client) dataRows(ctx context.Context, projectKey, name string, q url.Values, limit int) ([]string, [][]string, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name) + "/data/"
	var header []string
	var rows [][]string
	var more bool
	err := c.stream(ctx, http.MethodGet, path, q, nil, func(r io.Reader) error {
		var err error
		header, rows, more, err = readTSV(r, true, limit)
		return err
	})
	return header, rows, more, err
}

// DatasetTableSample reads a dataset by querying its table. It refuses, with
// the reason, what the plan cannot write — the caller then reads through DSS.
func (c *Client) DatasetTableSample(ctx context.Context, projectKey string, p *TablePlan, limit int, spec ReadSpec) (*DatasetRead, error) {
	if limit <= 0 {
		limit = SampleLimit
	}
	read := readColumns(spec, p.schema)
	if len(spec.Columns) == 0 {
		read = nil
	}
	sql, err := p.Select(spec, read, limit)
	if err != nil {
		return nil, err
	}
	header, rows, more, _, err := c.queryRows(ctx, projectKey, p.Target, sql, limit)
	if err != nil {
		return nil, err
	}
	src := ReadSource{Kind: "sql", Connection: p.Target.Connection, Type: p.Target.Type, SQL: sql, Direct: c.DirectName(p.Target)}
	out := finishRead(header, rows, more, limit, p.schema, spec, src)
	out.Queryable = true
	out.Sorted = spec.Sort
	out.Random = spec.Random
	if spec.Random {
		out.Notes = append([]string{"Tirées au hasard par la base parmi les lignes qui passent le filtre : un autre tirage donnera d'autres lignes."}, out.Notes...)
	}
	return out, nil
}

// readColumns is what a read must stream: the columns shown, plus those the
// filter names — a filter is checked on the rows that come back, and cannot
// be checked on a column that did not.
func readColumns(spec ReadSpec, schema []Column) []string {
	if len(spec.Columns) == 0 {
		out := make([]string, len(schema))
		for i, c := range schema {
			out[i] = c.Name
		}
		return out
	}
	want := map[string]bool{}
	for _, c := range spec.Columns {
		want[c] = true
	}
	for _, t := range spec.Filter {
		if t.Op == "search" {
			for _, c := range schema {
				if strings.EqualFold(c.Type, "string") {
					want[c.Name] = true
				}
			}
			continue
		}
		want[t.Column] = true
	}
	var out []string
	for _, c := range schema {
		if want[c.Name] {
			out = append(out, c.Name)
		}
	}
	return out
}

// finishRead checks the rows against the filter, drops the columns that were
// read only for that check, and says what the rows are.
func finishRead(header []string, rows [][]string, more bool, limit int, schema []Column, spec ReadSpec, src ReadSource) *DatasetRead {
	// Checked before buildSample cuts the long values: a « contient » can
	// match past the cut.
	ignored := 0
	if len(spec.Filter) > 0 {
		ignored = unfiltered(header, schema, rows, spec.Filter)
	}
	if len(spec.Columns) > 0 {
		header, rows = project(header, rows, spec.Columns)
	}
	sample := buildSample(header, schema, rows, more, limit)
	sample.Operators = FilterOperators()
	out := &DatasetRead{DataSample: sample, Source: src}
	for _, c := range schema {
		out.AllColumns = append(out.AllColumns, SampleColumn{Name: c.Name, Type: c.Type, Numeric: numericType(c.Type)})
	}
	where := "évalué par DSS"
	if src.Kind == "sql" {
		where = "évalué par la base"
	}
	var first string
	switch {
	case spec.Random:
		// Said by the caller, who knows whether the draw was applied.
	case len(spec.Filter) == 0 && spec.Sort == nil && src.Kind == "sql":
		first = "Les premières lignes, dans l'ordre où la base les rend : ce n'est pas un échantillon."
	case len(spec.Filter) == 0 && spec.Sort == nil:
		first = "Les premières lignes, dans l'ordre où DSS les lit : ce n'est pas un échantillon."
	case len(spec.Filter) == 0:
		first = "Les premières lignes de tout le dataset dans cet ordre, triées par la base."
	}
	if len(spec.Filter) > 0 {
		out.Filter = &SampleFilter{Terms: spec.Filter, Ignored: ignored}
		switch {
		case ignored > 0:
			verb := "ne le passe pas"
			if ignored > 1 {
				verb = "ne le passent pas"
			}
			first = fmt.Sprintf("Le filtre n'a pas été appliqué : %d ligne%s sur %d %s. Ces lignes ne sont pas filtrées.",
				ignored, plural(ignored), len(rows), verb)
		case spec.Random:
		case len(rows) == 0:
			first = "Aucune ligne du dataset ne passe ce filtre, " + where + " sur toutes."
		case more:
			first = "Les premières lignes qui passent le filtre, " + where + " sur tout le dataset."
			if src.Kind == "dss" {
				first += " Pour en trouver cent, DSS a pu en lire beaucoup plus."
			}
		default:
			first = "Toutes les lignes du dataset qui passent le filtre, " + where + "."
		}
	}
	if first != "" {
		out.Notes = append([]string{first}, out.Notes...)
	}
	return out
}

// project keeps the named columns, in the header's order.
func project(header []string, rows [][]string, keep []string) ([]string, [][]string) {
	want := map[string]bool{}
	for _, k := range keep {
		want[k] = true
	}
	var idx []int
	var h []string
	for i, name := range header {
		if want[name] {
			idx = append(idx, i)
			h = append(h, name)
		}
	}
	out := make([][]string, len(rows))
	for r, row := range rows {
		rec := make([]string, len(idx))
		for j, i := range idx {
			rec[j] = at(row, i)
		}
		out[r] = rec
	}
	return h, out
}

// sameRows says two reads returned the same rows in the same order.
func sameRows(ha []string, a [][]string, hb []string, b [][]string) bool {
	if len(a) != len(b) || strings.Join(ha, "\t") != strings.Join(hb, "\t") {
		return false
	}
	for i := range a {
		if strings.Join(a[i], "\t") != strings.Join(b[i], "\t") {
			return false
		}
	}
	return true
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

	// Direct names what answered instead of DSS, when the connection's
	// queries are sent straight to its database. Empty through DSS.
	Direct string `json:"direct,omitempty"`
}

// DirectRunner reads a query's rows from a database without going through
// DSS: the same question, asked of the warehouse itself.
type DirectRunner interface {
	Rows(ctx context.Context, sql string, limit int) (header []string, rows [][]string, more bool, schema []Column, err error)
	// Describe is what the panel says the rows were read from.
	Describe() string
}

// SetDirect routes the queries of some connections straight to their
// database. route answers nil for a connection DSS keeps answering for.
// Every read that goes through DSS's query API — a dataset's rows, a count,
// a table's columns, a recipe run — follows it, so the choice is made once,
// here, and never per feature.
func (c *Client) SetDirect(route func(QueryTarget) DirectRunner) {
	c.direct = route
}

func (c *Client) directFor(target QueryTarget) DirectRunner {
	if c.direct == nil {
		return nil
	}
	return c.direct(target)
}

// HasDirect says some connection is set to be read directly, whichever it is.
func (c *Client) HasDirect() bool { return c.direct != nil }

// DirectName is what answers a target's queries instead of DSS, if anything.
func (c *Client) DirectName(target QueryTarget) string {
	if r := c.directFor(target); r != nil {
		return r.Describe()
	}
	return ""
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

// Statement is one of the several a recipe's text holds.
type Statement struct {
	Index   int    `json:"index"` // 1-based, what a request names
	Preview string `json:"preview"`
	// Read says it starts as a read; the others (SET, CREATE TEMP TABLE…) are
	// never run here, and the one that follows them may depend on what they did.
	Read bool   `json:"read"`
	SQL  string `json:"-"`
}

// SplitStatements cuts a recipe's text at its top-level semicolons, comments
// and empty parts out. A single statement comes back as a list of one.
func SplitStatements(sql string) []Statement {
	var out []Statement
	for _, part := range splitTopLevel(strings.TrimSpace(stripComments(sql)), ';') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		preview := strings.Join(strings.Fields(part), " ")
		if r := []rune(preview); len(r) > 140 {
			preview = string(r[:140]) + "…"
		}
		out = append(out, Statement{
			Index: len(out) + 1, Preview: preview, SQL: part,
			Read: hasWordPrefix(part, "select") || hasWordPrefix(part, "with"),
		})
	}
	return out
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
	dialect := dialectOf(dbType)
	// A derived table has no order: SQL lets the database drop an ORDER BY
	// inside one, and Snowflake does, so the wrapped query came back in
	// whatever order its partitions finished. An ordered query is bounded in
	// place instead, the limit after its ORDER BY; one that already says how
	// many rows it wants is sent as it is, its own limit standing.
	if orderBy && (dialect == "limit" || dialect == "fetch") {
		if lastTopLevel(clean, "limit") >= 0 || lastTopLevel(clean, "fetch") >= 0 || lastTopLevel(clean, "offset") >= 0 {
			return PreparedQuery{SQL: clean, Bounded: true}, nil
		}
		if dialect == "fetch" {
			return PreparedQuery{SQL: fmt.Sprintf("%s\nFETCH FIRST %d ROWS ONLY", clean, n), Bounded: true}, nil
		}
		return PreparedQuery{SQL: fmt.Sprintf("%s\nLIMIT %d", clean, n), Bounded: true}, nil
	}
	switch dialect {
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
	header, rows, more, schema, err := c.queryRows(ctx, projectKey, target, q.SQL, limit)
	if err != nil {
		return nil, err
	}
	sample := buildSample(header, schema, rows, more, limit)
	target.Direct = c.DirectName(target)
	return &QueryResult{DataSample: sample, Sent: q, Target: target, ElapsedMS: time.Since(start).Milliseconds()}, nil
}

// queryRows is the three calls of a query, and its first rows as read.
func (c *Client) queryRows(ctx context.Context, projectKey string, target QueryTarget, sql string, limit int) (header []string, rows [][]string, more bool, schema []Column, err error) {
	if r := c.directFor(target); r != nil {
		return r.Rows(ctx, sql, limit)
	}
	var started struct {
		QueryID string   `json:"queryId"`
		Schema  []Column `json:"schema"`
	}
	body := map[string]any{
		"query":      sql,
		"connection": target.Connection,
		"type":       "sql",
		"projectKey": projectKey,
	}
	if err := c.post(ctx, "/sql/queries/", nil, body, &started); err != nil {
		return nil, nil, false, nil, err
	}
	if started.QueryID == "" {
		return nil, nil, false, nil, fmt.Errorf("DSS n'a pas rendu d'identifiant pour la requête")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	err = c.stream(streamCtx, http.MethodGet, "/sql/queries/"+escape(started.QueryID)+"/stream",
		url.Values{"format": {"tsv-excel-header"}}, nil, func(r io.Reader) error {
			var err error
			header, rows, more, err = readTSV(r, true, limit)
			return err
		})
	cancel()
	if err != nil {
		return nil, nil, false, nil, err
	}
	finish := c.get(ctx, "/sql/queries/"+escape(started.QueryID)+"/finish-streaming", url.Values{"type": {"sql"}}, nil)
	if finish != nil && !more {
		return nil, nil, false, nil, finish
	}
	if len(header) == 0 {
		for _, col := range started.Schema {
			header = append(header, col.Name)
		}
	}
	return header, rows, more, started.Schema, nil
}
