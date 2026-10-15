package main

// A dataset's rows, read the ways the client reads them: through the data
// endpoint — filter, columns, sampling — and as a table the client queries
// itself, with a WHERE, an ORDER BY and a COUNT it wrote.
//
// The demo has neither a formula engine nor a database. It reads back the
// exact shapes the client writes and evaluates them on the generated rows,
// with the client's own term semantics; anything else is refused the way the
// real thing refuses what it cannot parse. That is enough to see every path
// the panel has — and the refusal is one of them.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"dku/internal/dss"
)

// applyFilter is off for an instance that ignores the data endpoint's filter
// and sampling parameters and streams every row anyway — which the client
// has to catch.
var applyFilter = true

// numericDemo are the demo's types that the client compares as numbers.
var numericDemo = map[string]bool{"bigint": true, "int": true, "double": true}

// tableRows generates a dataset's rows. drift is the deployed instance's copy:
// a few rows gone, a few amounts changed, the rest identical.
func tableRows(cols []column, n int, seed string, drift bool) [][]string {
	out := make([][]string, 0, n)
	for row := 0; row < n; row++ {
		if drift && row%41 == 7 {
			continue
		}
		rec := make([]string, len(cols))
		for i, c := range cols {
			rec[i] = cell(c, row, seed)
			if drift && row%31 == 4 && c.Type == "double" {
				rec[i] = cell(c, row+1000, seed)
			}
		}
		out = append(out, rec)
	}
	return out
}

func filterRows(cols []column, rows [][]string, terms []dss.FilterTerm) [][]string {
	if len(terms) == 0 {
		return rows
	}
	at := map[string]int{}
	for i, c := range cols {
		at[c.Name] = i
	}
	var out [][]string
next:
	for _, rec := range rows {
		for _, t := range terms {
			if t.Op == "search" {
				found := false
				for i, c := range cols {
					if c.Type == "string" && strings.Contains(strings.ToLower(rec[i]), strings.ToLower(t.Value)) {
						found = true
					}
				}
				if !found {
					continue next
				}
				continue
			}
			i, ok := at[t.Column]
			if !ok || !t.Matches(rec[i], numericDemo[cols[i].Type]) {
				continue next
			}
		}
		out = append(out, rec)
	}
	return out
}

// dataEndpoint answers /datasets/{name}/data/: the rows, filtered, sampled
// and narrowed to the columns asked for, or a formula error.
func dataEndpoint(cols []column, q url.Values, seed string, drift bool) ([][]string, []string, string) {
	rows := tableRows(cols, demoRows, seed, drift)
	if f := q.Get("filter"); f != "" && applyFilter {
		terms, err := parseFilter(f)
		if err != nil {
			return nil, nil, err.Error()
		}
		rows = filterRows(cols, rows, terms)
	}
	if raw := q.Get("sampling"); raw != "" && applyFilter {
		var sampling struct {
			Method string `json:"samplingMethod"`
			Max    int    `json:"maxRecords"`
		}
		if json.Unmarshal([]byte(raw), &sampling) == nil && sampling.Method == "RANDOM_FIXED_NB" {
			rows = draw(rows, sampling.Max)
		}
	}
	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.Name
	}
	if list := q.Get("columns"); list != "" {
		keep := map[string]bool{}
		for _, c := range strings.Split(list, ",") {
			keep[c] = true
		}
		var idx []int
		var h []string
		for i, name := range header {
			if keep[name] {
				idx, h = append(idx, i), append(h, name)
			}
		}
		narrowed := make([][]string, len(rows))
		for r, rec := range rows {
			out := make([]string, len(idx))
			for j, i := range idx {
				out[j] = rec[i]
			}
			narrowed[r] = out
		}
		rows, header = narrowed, h
	}
	return rows, header, ""
}

var drawSeq int64

// draw picks n rows at random, a different draw each time it is asked.
func draw(rows [][]string, n int) [][]string {
	drawSeq++
	r := rand.New(rand.NewSource(drawSeq))
	out := append([][]string(nil), rows...)
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	if n < len(out) {
		out = out[:n]
	}
	return out
}

// ---- the formulas the client writes ----

const (
	fq = `"((?:[^"\\]|\\.)*)"` // a formula string
)

var formulaTerm = []struct {
	re *regexp.Regexp
	op string
}{
	{regexp.MustCompile(`^strval\(` + fq + `\) == ` + fq + `$`), "eq"},
	{regexp.MustCompile(`^strval\(` + fq + `\) != ` + fq + `$`), "ne"},
	{regexp.MustCompile(`^contains\(toLowercase\(strval\(` + fq + `\)\), ` + fq + `\)$`), "contains"},
	{regexp.MustCompile(`^startsWith\(strval\(` + fq + `\), ` + fq + `\)$`), "starts"},
	{regexp.MustCompile(`^isBlank\(strval\(` + fq + `\)\)$`), "empty"},
	{regexp.MustCompile(`^isNonBlank\(strval\(` + fq + `\)\)$`), "nonempty"},
	{regexp.MustCompile(`^numval\(` + fq + `\) (==|!=|>=|<=|>|<) (-?[0-9.e+]+)$`), "num"},
}

var numOps = map[string]string{"==": "eq", "!=": "ne", ">": "gt", ">=": "ge", "<": "lt", "<=": "le"}

func atomTerm(part string) (dss.FilterTerm, bool) {
	unquote := strings.NewReplacer(`\"`, `"`, `\\`, `\`)
	for _, f := range formulaTerm {
		m := f.re.FindStringSubmatch(part)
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
		return t, true
	}
	return dss.FilterTerm{}, false
}

func parseFilter(formula string) ([]dss.FilterTerm, error) {
	var terms []dss.FilterTerm
	for _, part := range splitTop(formula, " && ") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
			// A group of ORs: a search over the text columns, or a set of keys.
			var atoms []dss.FilterTerm
			for _, a := range splitTop(part[1:len(part)-1], " || ") {
				t, ok := atomTerm(strings.TrimSpace(a))
				if !ok {
					return nil, fmt.Errorf("Formula error: cannot parse %q", a)
				}
				atoms = append(atoms, t)
			}
			switch {
			case allOp(atoms, "contains"):
				terms = append(terms, dss.FilterTerm{Op: "search", Value: atoms[0].Value})
			case allOp(atoms, "eq"):
				in := dss.FilterTerm{Column: atoms[0].Column, Op: "in"}
				for _, a := range atoms {
					in.Values = append(in.Values, a.Value)
				}
				terms = append(terms, in)
			default:
				return nil, fmt.Errorf("Formula error: cannot parse %q", part)
			}
			continue
		}
		t, ok := atomTerm(part)
		if !ok {
			return nil, fmt.Errorf("Formula error: cannot parse %q", part)
		}
		terms = append(terms, t)
	}
	return terms, nil
}

func allOp(ts []dss.FilterTerm, op string) bool {
	for _, t := range ts {
		if t.Op != op {
			return false
		}
	}
	return len(ts) > 0
}

// splitTop splits on sep outside parentheses and quotes ("…" and '…').
func splitTop(s, sep string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && strings.HasPrefix(s[i:], sep):
			out = append(out, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	return append(out, s[start:])
}

// ---- the SQL the client writes on a table ----

const (
	ident = `"((?:[^"]|"")*)"`
	lit   = `'((?:[^']|'')*)'`
	num   = `(-?[0-9.e+]+)`
)

var (
	browseSelect = regexp.MustCompile(`(?s)^SELECT (\*|"[^\n]*")\nFROM ((?:"(?:[^"]|"")*"\.?)+)(?:\nWHERE (.*?))?(?:\nORDER BY (.*?))?\nLIMIT (\d+)$`)
	browseCount  = regexp.MustCompile(`(?s)^SELECT COUNT\(\*\) AS dku_lignes FROM ((?:"(?:[^"]|"")*"\.?)+)(?:\nWHERE (.*))?$`)
	identRe      = regexp.MustCompile(ident)
	orderBy      = regexp.MustCompile(`^CASE WHEN ` + ident + ` IS NULL THEN 1 ELSE 0 END, ` + ident + ` (ASC|DESC)$`)
	sqlTerm      = []struct {
		re *regexp.Regexp
		op string
	}{
		{regexp.MustCompile(`^` + ident + ` = ` + lit + `$`), "eq"},
		{regexp.MustCompile(`^\(` + ident + ` <> ` + lit + ` OR "(?:[^"]|"")*" IS NULL\)$`), "ne"},
		{regexp.MustCompile(`^\(` + ident + ` <> ` + num + ` OR "(?:[^"]|"")*" IS NULL\)$`), "ne"},
		{regexp.MustCompile(`^LOWER\(` + ident + `\) LIKE ` + lit + ` ESCAPE '!'$`), "contains"},
		{regexp.MustCompile(`^` + ident + ` LIKE ` + lit + ` ESCAPE '!'$`), "starts"},
		{regexp.MustCompile(`^\(` + ident + ` IS NULL OR "(?:[^"]|"")*" = ''\)$`), "empty"},
		{regexp.MustCompile(`^` + ident + ` IS NULL$`), "empty"},
		{regexp.MustCompile(`^\(` + ident + ` IS NOT NULL AND "(?:[^"]|"")*" <> ''\)$`), "nonempty"},
		{regexp.MustCompile(`^` + ident + ` IS NOT NULL$`), "nonempty"},
		{regexp.MustCompile(`^` + ident + ` (=|>=|<=|>|<) ` + num + `$`), "num"},
		{regexp.MustCompile(`^` + ident + ` IN \((.*)\)$`), "in"},
	}
	sqlNum = map[string]string{"=": "eq", ">": "gt", ">=": "ge", "<": "lt", "<=": "le"}
)

func unIdent(s string) string { return strings.ReplaceAll(s, `""`, `"`) }
func unLit(s string) string   { return strings.ReplaceAll(s, `''`, `'`) }
func unLike(s string) string {
	return strings.NewReplacer("!!", "!", "!%", "%", "!_", "_").Replace(s)
}

func parseWhere(where string) ([]dss.FilterTerm, error) {
	var terms []dss.FilterTerm
	for _, part := range splitTop(where, " AND ") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "(LOWER(") {
			var needle string
			for _, a := range splitTop(part[1:len(part)-1], " OR ") {
				m := sqlTerm[3].re.FindStringSubmatch(strings.TrimSpace(a))
				if m == nil {
					return nil, fmt.Errorf("SQL compilation error: syntax error near %q", a)
				}
				needle = unLike(strings.TrimSuffix(strings.TrimPrefix(unLit(m[2]), "%"), "%"))
			}
			terms = append(terms, dss.FilterTerm{Op: "search", Value: needle})
			continue
		}
		var term *dss.FilterTerm
		for _, f := range sqlTerm {
			m := f.re.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			t := dss.FilterTerm{Column: unIdent(m[1]), Op: f.op}
			switch f.op {
			case "num":
				t.Op, t.Value = sqlNum[m[2]], m[3]
			case "contains":
				t.Value = unLike(strings.TrimSuffix(strings.TrimPrefix(unLit(m[2]), "%"), "%"))
			case "starts":
				t.Value = unLike(strings.TrimSuffix(unLit(m[2]), "%"))
			case "in":
				for _, v := range splitTop(m[2], ", ") {
					t.Values = append(t.Values, unLit(strings.TrimSuffix(strings.TrimPrefix(v, "'"), "'")))
				}
			case "eq", "ne":
				t.Value = unLit(m[2])
			}
			term = &t
			break
		}
		if term == nil {
			return nil, fmt.Errorf("SQL compilation error: syntax error near %q", part)
		}
		terms = append(terms, *term)
	}
	return terms, nil
}

// tableOf finds the dataset a FROM names, by its table: the last identifier.
func tableOf(p *project, from string) (string, bool) {
	ids := identRe.FindAllStringSubmatch(from, -1)
	if len(ids) == 0 {
		return "", false
	}
	want := unIdent(ids[len(ids)-1][1])
	for name := range p.nodes {
		if _, ok := p.datasetIdx[name]; !ok {
			continue
		}
		params, _ := p.datasetDef(name)["params"].(map[string]any)
		if t, _ := params["table"].(string); t == want {
			return name, true
		}
	}
	return "", false
}

// browse answers a read or a count the client wrote on one table. ok is
// false for any other query, which the recipe path then reads.
func (q *queryAPI) browse(p *project, projectKey, sql string) (*demoQuery, string, bool) {
	if m := browseCount.FindStringSubmatch(sql); m != nil {
		name, found := tableOf(p, m[1])
		if !found {
			return nil, "SQL compilation error: Object does not exist or not authorized.", true
		}
		cols := p.tableColumns(name)
		rows := tableRows(cols, demoRows, projectKey+"."+name, q.drift)
		if m[2] != "" {
			terms, err := parseWhere(m[2])
			if err != nil {
				return nil, err.Error(), true
			}
			rows = filterRows(cols, rows, terms)
		}
		return &demoQuery{cols: []column{{Name: "dku_lignes", Type: "bigint"}}, out: [][]string{{strconv.Itoa(len(rows))}}}, "", true
	}
	m := browseSelect.FindStringSubmatch(sql)
	if m == nil {
		return nil, "", false
	}
	name, found := tableOf(p, m[2])
	if !found {
		return nil, "SQL compilation error: Object does not exist or not authorized.", true
	}
	cols := p.tableColumns(name)
	rows := tableRows(cols, demoRows, projectKey+"."+name, q.drift)
	if m[3] != "" {
		terms, err := parseWhere(m[3])
		if err != nil {
			return nil, err.Error(), true
		}
		rows = filterRows(cols, rows, terms)
	}
	switch order := m[4]; {
	case order == "RANDOM()":
		rows = draw(rows, len(rows))
	case order != "":
		o := orderBy.FindStringSubmatch(order)
		if o == nil {
			return nil, "SQL compilation error: syntax error near ORDER BY", true
		}
		col := unIdent(o[1])
		k := -1
		for i, c := range cols {
			if c.Name == col {
				k = i
			}
		}
		if k < 0 {
			return nil, "SQL compilation error: invalid identifier '" + col + "'", true
		}
		numeric := numericDemo[cols[k].Type]
		desc := o[3] == "DESC"
		sort.SliceStable(rows, func(a, b int) bool {
			x, y := rows[a][k], rows[b][k]
			if (x == "") != (y == "") {
				return y == "" // NULLs last, both ways
			}
			if numeric {
				fx, _ := strconv.ParseFloat(x, 64)
				fy, _ := strconv.ParseFloat(y, 64)
				if desc {
					return fx > fy
				}
				return fx < fy
			}
			if desc {
				return x > y
			}
			return x < y
		})
	}
	if n, err := strconv.Atoi(m[5]); err == nil && n < len(rows) {
		rows = rows[:n]
	}
	if m[1] != "*" {
		var keep []int
		var kept []column
		for _, id := range identRe.FindAllStringSubmatch(m[1], -1) {
			for i, c := range cols {
				if c.Name == unIdent(id[1]) {
					keep, kept = append(keep, i), append(kept, c)
				}
			}
		}
		narrowed := make([][]string, len(rows))
		for r, rec := range rows {
			out := make([]string, len(keep))
			for j, i := range keep {
				out[j] = rec[i]
			}
			narrowed[r] = out
		}
		rows, cols = narrowed, kept
	}
	if rows == nil {
		rows = [][]string{}
	}
	return &demoQuery{cols: cols, out: rows}, "", true
}
