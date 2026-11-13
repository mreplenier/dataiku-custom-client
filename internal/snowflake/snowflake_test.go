package snowflake

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A statement that runs past the request is polled by its handle; its rows
// come back typed in DSS's words, dates and timestamps written as dates.
func TestQueryPollsAndReadsRows(t *testing.T) {
	var sent map[string]any
	var auth, kind string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/statements":
			auth, kind = r.Header.Get("Authorization"), r.Header.Get("X-Snowflake-Authorization-Token-Type")
			json.NewDecoder(r.Body).Decode(&sent)
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"code":"333334","statementHandle":"h0","statementStatusUrl":"/api/v2/statements/h0"}`))
		case r.URL.Path == "/api/v2/statements/h0":
			w.Write([]byte(`{"code":"090001","statementHandle":"h0","statementHandles":["h2","h1"]}`))
		case r.URL.Path == "/api/v2/statements/h1":
			w.Write([]byte(`{"resultSetMetaData":{"numRows":3,"rowType":[
			  {"name":"ID","type":"fixed","scale":0},{"name":"D","type":"date"},
			  {"name":"TS","type":"timestamp_ntz"},{"name":"M","type":"fixed","scale":2}]},
			  "data":[["1","19723","1704067200.000000000","1.50"],["2",null,null,null],["3","0","0","0"]]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New(Config{Account: srv.URL, Warehouse: "WH", Role: "R"}, "pat")
	if err != nil {
		t.Fatal(err)
	}
	c.poll = time.Millisecond
	header, rows, more, cols, err := c.Query(context.Background(), "SELECT 1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer pat" || kind != "PROGRAMMATIC_ACCESS_TOKEN" || sent["warehouse"] != "WH" || sent["role"] != "R" {
		t.Errorf("requête : auth=%q kind=%q corps=%v", auth, kind, sent)
	}
	// Snowflake refuses this parameter in the payload: it goes as a statement.
	if params, _ := sent["parameters"].(map[string]any); params["QUOTED_IDENTIFIERS_IGNORE_CASE"] != nil {
		t.Errorf("the SQL API refuses that parameter in the payload: %v", sent["parameters"])
	}
	if stmt, _ := sent["statement"].(string); stmt != ignoreCase+"SELECT 1" ||
		sent["parameters"].(map[string]any)["MULTI_STATEMENT_COUNT"] != float64(0) {
		t.Errorf("quoted names must resolve case-insensitively, in the same session: %v", sent)
	}
	if strings.Join(header, ",") != "ID,D,TS,M" || !more || len(rows) != 2 {
		t.Fatalf("header=%v rows=%v more=%v", header, rows, more)
	}
	if rows[0][1] != "2024-01-01" || rows[0][2] != "2024-01-01 00:00:00" || rows[1][1] != "" {
		t.Errorf("valeurs = %v", rows)
	}
	if cols[0].Type != "bigint" || cols[1].Type != "date" || cols[3].Type != "double" {
		t.Errorf("types = %+v", cols)
	}
}

func TestARefusedStatementSaysWhy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"code":"002003","message":"SQL compilation error: Object 'X' does not exist"}`))
	}))
	defer srv.Close()
	c, _ := New(Config{Account: srv.URL}, "pat")
	_, _, _, _, err := c.Query(context.Background(), "SELECT * FROM X", 10)
	if err == nil || !strings.Contains(err.Error(), "002003") || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("erreur = %v", err)
	}
}

func TestTheAccountBecomesAURL(t *testing.T) {
	c, _ := New(Config{Account: "xy12345.eu-west-1"}, "pat")
	if c.base != "https://xy12345.eu-west-1.snowflakecomputing.com" {
		t.Errorf("base = %q", c.base)
	}
}

// A result larger than its first partition is read partition after partition,
// and a deadline on the caller becomes the statement's own timeout.
func TestALongResultIsReadAcrossItsPartitions(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&sent)
			w.Write([]byte(`{"statementHandle":"h0","statementHandles":["h0s","h1"]}`))
		case r.URL.Path == "/api/v2/statements/h1" && r.URL.Query().Get("partition") == "":
			w.Write([]byte(`{"resultSetMetaData":{"numRows":5,"rowType":[{"name":"N","type":"fixed"}],
			  "partitionInfo":[{"rowCount":2},{"rowCount":2},{"rowCount":1}]},"data":[["1"],["2"]]}`))
		case r.URL.Path == "/api/v2/statements/h1" && r.URL.Query().Get("partition") == "1":
			w.Write([]byte(`{"data":[["3"],["4"]]}`))
		case r.URL.Path == "/api/v2/statements/h1" && r.URL.Query().Get("partition") == "2":
			w.Write([]byte(`{"data":[["5"]]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, _ := New(Config{Account: srv.URL}, "pat")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	_, rows, more, _, err := c.Query(ctx, "SELECT n", -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || rows[4][0] != "5" || more {
		t.Fatalf("rows=%v more=%v", rows, more)
	}
	if to, _ := sent["timeout"].(float64); to < 500 || to > 600 {
		t.Errorf("timeout = %v, want the caller's ten minutes", sent["timeout"])
	}
	_, rows, more, _, _ = c.Query(context.Background(), "SELECT n", 3)
	if len(rows) != 3 || !more {
		t.Fatalf("limited: rows=%v more=%v", rows, more)
	}
}

// A caller who stops waiting stops the statement too.
func TestAStatementNobodyWaitsForIsCancelled(t *testing.T) {
	cancelled := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
			cancelled <- r.URL.Path
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"statementHandle":"h0"}`))
		default:
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"statementHandle":"h0"}`))
		}
	}))
	defer srv.Close()
	c, _ := New(Config{Account: srv.URL}, "pat")
	c.poll = 5 * time.Millisecond
	ctx, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if _, _, _, _, err := c.Query(ctx, "SELECT 1", 1); err == nil {
		t.Fatal("expected the deadline")
	}
	select {
	case p := <-cancelled:
		if p != "/api/v2/statements/h0/cancel" {
			t.Fatalf("cancelled %s", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the statement was left running")
	}
}
