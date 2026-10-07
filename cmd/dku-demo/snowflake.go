package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
			if st := strings.ToUpper(strings.TrimSpace(sql)); !strings.HasPrefix(st, "SELECT") && !strings.HasPrefix(st, "WITH") {
				// Not a read: what Snowflake answers an INSERT or a CREATE, a
				// count, and nothing written anywhere here.
				n, msg := "1", "Statement executed successfully."
				answer, status = map[string]any{"code": "090001",
					"resultSetMetaData": map[string]any{"numRows": 1, "rowType": []map[string]any{{"name": "number of rows inserted", "type": "fixed", "scale": 0}}},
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
