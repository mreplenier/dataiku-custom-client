package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"time"
)

// newSnowflake serves Snowflake's SQL API over the demo's tables, for the
// client's direct connection. It answers the same SELECTs the DSS query API
// answers — they are the same queries, sent elsewhere — in the shape the SQL
// API uses: typed metadata, rows as strings, dates as a count of days. The
// first statement of each kind runs "long", answering 202 and a handle, so
// that the polling is exercised too.
func newSnowflake(projects map[string]*project) *httptest.Server {
	queries := &queryAPI{projects: projects, queries: map[string]*demoQuery{}}
	pending := map[string]any{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer demo-pat" {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"code": "390303", "message": "Invalid OAuth access token."})
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/statements":
			var in struct {
				Statement  string         `json:"statement"`
				Parameters map[string]any `json:"parameters"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			// What the real API says of a session parameter in the payload.
			if _, bad := in.Parameters["QUOTED_IDENTIFIERS_IGNORE_CASE"]; bad {
				w.WriteHeader(http.StatusUnprocessableEntity)
				json.NewEncoder(w).Encode(map[string]string{"code": "391917", "message": "Invalid parameter. 'QUOTED_IDENTIFIERS_IGNORE_CASE' is not allowed or invalid for SQL API."})
				return
			}
			// A multi-statement request answers with one handle per statement,
			// the rows being the last one's.
			sql, multi, count := in.Statement, false, 1
			if rest, ok := strings.CutPrefix(sql, "ALTER SESSION SET QUOTED_IDENTIFIERS_IGNORE_CASE = TRUE; "); ok {
				sql, multi = rest, true
				// A script: the rows are the last statement's, and the ones
				// before it only have to be said to have run.
				var parts []string
				for _, p := range strings.Split(sql, ";\n") {
					if strings.TrimSpace(p) != "" {
						parts = append(parts, p)
					}
				}
				if len(parts) > 1 {
					sql, count = parts[len(parts)-1], len(parts)
				}
			}
			answer, status := statement(queries, sql)
			if st := strings.ToUpper(strings.TrimSpace(sql)); !strings.HasPrefix(st, "SELECT") && !strings.HasPrefix(st, "WITH") && !isCatalogue(st) {
				// Not a read: what Snowflake answers an INSERT or a CREATE, a
				// count, and nothing written anywhere here. A setting of the
				// session answers with a status line instead.
				n, msg, col := "1", "Statement executed successfully.", "number of rows inserted"
				if strings.HasPrefix(st, "USE ") || strings.HasPrefix(st, "SET ") || strings.HasPrefix(st, "ALTER SESSION") {
					n, col = msg, "status"
				}
				typ := "fixed"
				if col == "status" {
					typ = "text"
				}
				answer, status = map[string]any{"code": "090001",
					"resultSetMetaData": map[string]any{"numRows": 1, "rowType": []map[string]any{{"name": col, "type": typ, "scale": 0}}},
					"data":              [][]*string{{&n}}, "message": msg}, http.StatusOK
			}
			if status != http.StatusOK {
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(answer)
				return
			}
			// Long enough to be polled, once.
			handle := "demo-" + time.Now().Format("150405.000000000")
			queries.mu.Lock()
			if multi {
				handles := make([]string, count+1)
				for i := range handles {
					handles[i] = fmt.Sprintf("%s-%d", handle, i)
				}
				pending[handle] = map[string]any{"code": "090001", "statementHandle": handle,
					"statementHandles": handles}
				pending[handles[count]] = answer
			} else {
				pending[handle] = answer
			}
			queries.mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(map[string]string{"code": "333334", "statementHandle": handle,
				"statementStatusUrl": "/api/v2/statements/" + handle})
		case strings.HasPrefix(r.URL.Path, "/api/v2/statements/"):
			handle := strings.TrimPrefix(r.URL.Path, "/api/v2/statements/")
			queries.mu.Lock()
			answer, ok := pending[handle]
			delete(pending, handle)
			queries.mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(answer)
		default:
			http.NotFound(w, r)
		}
	}))
}

// statement answers one SELECT from whichever demo project holds its table.
func statement(q *queryAPI, sql string) (any, int) {
	// The settings' test: who the token is.
	if strings.Contains(strings.ToUpper(sql), "CURRENT_USER()") {
		u, r, wh := "DEMO_USER", "ANALYST", "DEMO_WH"
		return map[string]any{
			"code": "090001",
			"resultSetMetaData": map[string]any{"numRows": 1, "rowType": []map[string]any{
				{"name": "CURRENT_USER()", "type": "text"}, {"name": "CURRENT_ROLE()", "type": "text"},
				{"name": "CURRENT_WAREHOUSE()", "type": "text"}}},
			"data": [][]*string{{&u, &r, &wh}},
		}, http.StatusOK
	}
	if res, ok := catalogueAnswer(q, sql); ok {
		return res, http.StatusOK
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var dq *demoQuery
	msg := "SQL compilation error: Object does not exist or not authorized."
	for key := range q.projects {
		if found, m := q.plan(key, sql); found != nil {
			dq = found
			break
		} else if m != "" {
			msg = m
		}
	}
	if dq == nil {
		return map[string]string{"code": "002003", "message": msg}, http.StatusUnprocessableEntity
	}
	rows := dq.out
	if rows == nil {
		rows = tableRows(dq.cols, dq.rows, dq.seed, false)
	}
	rowType := make([]map[string]any, len(dq.cols))
	for i, c := range dq.cols {
		// Names as DSS created them: quoted, so in their own case.
		rowType[i] = map[string]any{"name": c.Name, "type": "text", "scale": 0}
		switch strings.ToLower(c.Type) {
		case "bigint", "int", "integer", "smallint", "tinyint":
			rowType[i]["type"] = "fixed"
		case "double", "float", "decimal":
			rowType[i]["type"] = "real"
		case "boolean":
			rowType[i]["type"] = "boolean"
		case "date":
			rowType[i]["type"] = "date"
		}
	}
	data := make([][]*string, 0, len(rows))
	for _, rec := range rows {
		out := make([]*string, len(rec))
		for i, v := range rec {
			if v == "" {
				continue
			}
			if i < len(dq.cols) && strings.EqualFold(dq.cols[i].Type, "date") {
				if t, err := time.Parse("2006-01-02", v[:min(10, len(v))]); err == nil {
					v = itoa(t.Unix() / 86400)
				}
			}
			s := v
			out[i] = &s
		}
		data = append(data, out)
	}
	return map[string]any{
		"code":              "090001",
		"resultSetMetaData": map[string]any{"numRows": len(data), "format": "jsonv2", "rowType": rowType},
		"data":              data,
	}, http.StatusOK
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// ---- what a console looks at before writing the query ----

var (
	showTables  = regexp.MustCompile(`(?is)^\s*SHOW\s+(?:TERSE\s+)?TABLES\b`)
	describeTbl = regexp.MustCompile(`(?is)^\s*DESC(?:RIBE)?\s+TABLE\s+(?:"?\w+"?\.)*"?(\w+)"?\s*;?\s*$`)
	// A SELECT of constants, as the client wraps it: `SELECT * FROM (\nSELECT 1 AS n\n) dku_apercu LIMIT 101`.
	constantSelect = regexp.MustCompile(`(?is)^SELECT \* FROM \(\nSELECT\s+([^\n]*?)\n\) dku_apercu LIMIT \d+$`)
	constantItem   = regexp.MustCompile(`(?is)^\s*(-?\d+(?:\.\d+)?|'[^']*'|CURRENT_(?:DATE|USER|ROLE|WAREHOUSE)\(\))\s+(?:AS\s+)?(\w+)\s*$`)
)

// isCatalogue says a statement is a look at what exists, which Snowflake answers
// with rows.
func isCatalogue(upper string) bool {
	return strings.HasPrefix(upper, "SHOW ") || strings.HasPrefix(upper, "DESC ") || strings.HasPrefix(upper, "DESCRIBE ")
}

type sfColumn struct{ name, typ string }

// sqlAnswer is a result set in the SQL API's shape: typed metadata and rows of
// strings.
func sqlAnswer(cols []sfColumn, rows [][]string) map[string]any {
	rowType := make([]map[string]any, len(cols))
	for i, c := range cols {
		rowType[i] = map[string]any{"name": c.name, "type": c.typ, "scale": 0}
	}
	data := make([][]*string, len(rows))
	for i, rec := range rows {
		out := make([]*string, len(rec))
		for j := range rec {
			v := rec[j]
			out[j] = &v
		}
		data[i] = out
	}
	return map[string]any{"code": "090001",
		"resultSetMetaData": map[string]any{"numRows": len(rows), "format": "jsonv2", "rowType": rowType},
		"data":              data}
}

// catalogueAnswer answers SHOW TABLES and DESCRIBE TABLE over the demo's
// Snowflake tables, and a SELECT of constants: what is worth typing in a console
// before there is anything to query.
func catalogueAnswer(q *queryAPI, sql string) (any, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case showTables.MatchString(sql):
		seen := map[string]bool{}
		var names []string
		for _, p := range q.projects {
			for name, n := range p.nodes {
				if n.DatasetType == "Snowflake" && !seen[strings.ToUpper(name)] && p.datasetIdx != nil {
					if _, ok := p.datasetIdx[name]; ok {
						seen[strings.ToUpper(name)] = true
						names = append(names, strings.ToUpper(name))
					}
				}
			}
		}
		sort.Strings(names)
		rows := make([][]string, len(names))
		for i, n := range names {
			rows[i] = []string{fmt.Sprintf("%d.000000000", time.Date(2026, 3, 2, 9, 14, 0, 0, time.UTC).Unix()), n, "ANALYTICS", "DKU", "TABLE", fmt.Sprint(1000 + 137*i)}
		}
		return sqlAnswer([]sfColumn{{"created_on", "timestamp_ltz"}, {"name", "text"}, {"database_name", "text"},
			{"schema_name", "text"}, {"kind", "text"}, {"rows", "fixed"}}, rows), true
	case describeTbl.MatchString(sql):
		want := strings.ToUpper(describeTbl.FindStringSubmatch(sql)[1])
		for _, p := range q.projects {
			for name, n := range p.nodes {
				if n.DatasetType != "Snowflake" || strings.ToUpper(name) != want {
					continue
				}
				var rows [][]string
				for _, c := range p.columnsOf(name) {
					typ := "VARCHAR(16777216)"
					switch strings.ToLower(c.Type) {
					case "bigint", "int", "integer", "smallint", "tinyint":
						typ = "NUMBER(38,0)"
					case "double", "float", "decimal":
						typ = "FLOAT"
					case "boolean":
						typ = "BOOLEAN"
					case "date":
						typ = "DATE"
					}
					rows = append(rows, []string{c.Name, typ, "COLUMN", "Y", "", "N", "N", "", "", "", ""})
				}
				return sqlAnswer([]sfColumn{{"name", "text"}, {"type", "text"}, {"kind", "text"}, {"null?", "text"},
					{"default", "text"}, {"primary key", "text"}, {"unique key", "text"}, {"check", "text"},
					{"expression", "text"}, {"comment", "text"}, {"policy name", "text"}}, rows), true
			}
		}
		return map[string]string{"code": "002003", "message": "SQL compilation error:\nTable '" + want + "' does not exist or not authorized."}, true
	}
	if m := constantSelect.FindStringSubmatch(sql); m != nil && !strings.Contains(strings.ToUpper(m[1]), " FROM ") {
		var cols []sfColumn
		var row []string
		for _, item := range strings.Split(m[1], ",") {
			it := constantItem.FindStringSubmatch(item)
			if it == nil {
				return nil, false
			}
			val, typ := it[1], "fixed"
			switch {
			case strings.HasPrefix(val, "'"):
				val, typ = strings.Trim(val, "'"), "text"
			case strings.HasPrefix(strings.ToUpper(val), "CURRENT_DATE"):
				val, typ = fmt.Sprint(time.Now().Unix()/86400), "date"
			case strings.HasPrefix(strings.ToUpper(val), "CURRENT_"):
				val, typ = "DEMO_USER", "text"
			}
			cols = append(cols, sfColumn{it[2], typ})
			row = append(row, val)
		}
		return sqlAnswer(cols, [][]string{row}), true
	}
	return nil, false
}
