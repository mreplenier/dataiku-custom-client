package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"dku/internal/config"
	"dku/internal/dss"
)

// consoleServer is a server whose Snowflake reads the connection "wh" directly,
// and whose direct runner records what it is sent. Any other connection keeps
// going through DSS, as the real routing has it.
func consoleServer(t *testing.T, dbType string, sent *[]string, viaDSS *[]string, role ...config.Role) *Server {
	t.Helper()
	t.Setenv("DKU_SNOWFLAKE_TOKEN", "pat")
	srv := queryDSS(t, "SELECT 1", dbType, viaDSS)
	s := newTestServer(t, srv.URL)
	if len(role) > 0 {
		s.cfg.Instances[0].Role = role[0]
	}
	s.cfg.Snowflake = config.Snowflake{Account: "acme-prod", Role: "ANALYST", Warehouse: "WH", Connections: []string{"wh"}}
	c, err := s.client("dev")
	if err != nil {
		t.Fatal(err)
	}
	c.SetDirect(func(target dss.QueryTarget) dss.DirectRunner {
		if target.Connection != "wh" {
			return nil
		}
		return scriptRunner{sent}
	})
	return s
}

func getConsole(t *testing.T, s *Server, query string) ConsoleResponse {
	t.Helper()
	rec := request(t, s, "/api/console"+query)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp ConsoleResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	return resp
}

func TestTheConsoleSaysWhatIsMissingInsteadOfBeingThere(t *testing.T) {
	t.Setenv("DKU_SNOWFLAKE_TOKEN", "")
	s := newTestServer(t, "http://unused.invalid")
	if resp := getConsole(t, s, ""); resp.Ready || !strings.Contains(resp.Why, "compte") {
		t.Fatalf("no account: %+v", resp)
	}
	s.cfg.Snowflake = config.Snowflake{Account: "acme"}
	if resp := getConsole(t, s, ""); resp.Ready || !strings.Contains(resp.Why, "connexion") {
		t.Fatalf("no connection: %+v", resp)
	}
	s.cfg.Snowflake.Connections = []string{"wh"}
	if resp := getConsole(t, s, ""); resp.Ready || !strings.Contains(resp.Why, "jeton") {
		t.Fatalf("no token: %+v", resp)
	}
}

func TestTheConsoleKnowsWhoRunsAndWhichTablesItCanComplete(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)

	// Asked without a project it reads nothing from DSS.
	bare := getConsole(t, s, "")
	if !bare.Ready || bare.Connection != "wh" || bare.Role != "ANALYST" || bare.Account != "acme-prod" || len(bare.Inputs) != 0 {
		t.Fatalf("bare: %+v", bare)
	}
	resp := getConsole(t, s, "?project=P&connection=WH")
	if resp.Connection != "wh" || len(resp.Inputs) != 2 || resp.Inputs[0].Dataset != "out" || resp.Inputs[1].Table != `"SRC"` {
		t.Fatalf("with a project: %+v", resp)
	}
	var known bool
	for _, v := range resp.Known {
		known = known || v.Name == "d"
	}
	if !known {
		t.Fatalf("the project's variables are offered after ${: %+v", resp.Known)
	}
}

func TestTheConsoleRunsAReadWithItsVariablesAndTheLimit(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	rec := post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"SELECT n FROM src WHERE d <= '${d}'"}`)
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(sent) != 1 || len(via) != 0 || resp.QueryResult == nil {
		t.Fatalf("status %d sent %q via DSS %q: %s", rec.Code, sent, via, rec.Body)
	}
	if !strings.Contains(sent[0], "'2026-06-30'") || !strings.HasSuffix(sent[0], "LIMIT 101") {
		t.Fatalf("variables replaced and the read limited: %q", sent[0])
	}
}

func TestTheConsoleRunsTheCatalogueWithoutAskingAndWithoutWrapping(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	rec := post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"SHOW TABLES IN SCHEMA ANALYTICS.PUBLIC"}`)
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(sent) != 1 || resp.WillWrite != nil || resp.NeedsConfirm {
		t.Fatalf("status %d sent %q: %s", rec.Code, sent, rec.Body)
	}
	if sent[0] != "SHOW TABLES IN SCHEMA ANALYTICS.PUBLIC" {
		t.Fatalf("a SHOW cannot be a subquery, it is sent as typed: %q", sent[0])
	}
}

func TestTheConsoleNamesAWriteBeforeSendingAndSendsItWhenAskedAgain(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	rec := post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"DELETE FROM src WHERE n = 1"}`)
	var resp RunResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(sent) != 0 || len(resp.WillWrite) != 1 {
		t.Fatalf("the first press only says what it would do: status %d sent %q: %s", rec.Code, sent, rec.Body)
	}
	rec = post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"DELETE FROM src WHERE n = 1","writes":true}`)
	resp = RunResponse{}
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || len(sent) != 1 || !resp.Wrote || sent[0] != "DELETE FROM src WHERE n = 1" {
		t.Fatalf("the second runs it as written: status %d sent %q: %s", rec.Code, sent, rec.Body)
	}
}

func TestTheConsoleDoesNotWriteFromAnInstanceKeptReadOnly(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via, config.RoleAutomation)
	rec := post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"DROP TABLE src","writes":true}`)
	if rec.Code != http.StatusForbidden || len(sent) != 0 || !strings.Contains(rec.Body.String(), "lecture seule") {
		t.Fatalf("status %d sent %q: %s", rec.Code, sent, rec.Body)
	}
	// A read is not a write, wherever it comes from.
	rec = post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"SELECT n FROM src"}`)
	if rec.Code != http.StatusOK || len(sent) != 1 {
		t.Fatalf("a read from a read-only instance: status %d sent %q: %s", rec.Code, sent, rec.Body)
	}
}

func TestTheConsoleRefusesAConnectionThatIsNotReadDirectly(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	rec := post(t, s, "/api/console/run", `{"project":"P","connection":"other","sql":"SELECT 1"}`)
	if rec.Code != http.StatusUnprocessableEntity || len(sent)+len(via) != 0 || !strings.Contains(rec.Body.String(), "other") {
		t.Fatalf("status %d sent %q via %q: %s", rec.Code, sent, via, rec.Body)
	}
	rec = post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"  \n "}`)
	if rec.Code != http.StatusUnprocessableEntity || len(sent) != 0 {
		t.Fatalf("an empty text is not sent: status %d", rec.Code)
	}
	rec = post(t, s, "/api/console/run", `{"project":"P","connection":"wh","sql":"SELECT '${inconnue}'"}`)
	if rec.Code != http.StatusUnprocessableEntity || len(sent) != 0 || !strings.Contains(rec.Body.String(), "inconnue") {
		t.Fatalf("an unknown variable is not sent: status %d: %s", rec.Code, rec.Body)
	}
}

func TestTheConsoleGivesADatasetsTableAndRefusesWhatItCannotName(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	rec := request(t, s, "/api/console/table?project=P&name=src")
	var got ConsoleTable
	json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got.Connection != "wh" || got.SQL != "SELECT *\nFROM \"SRC\"" {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	rec = request(t, s, "/api/console/table?project=P&name=inconnu")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a dataset that cannot be read has no table: status %d: %s", rec.Code, rec.Body)
	}
	// Not read directly: the same dataset on another connection.
	s.cfg.Snowflake.Connections = []string{"autre"}
	rec = request(t, s, "/api/console/table?project=P&name=src")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "wh") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}

// failingRunner refuses like Snowflake, at the place of a word in what it is
// sent.
type failingRunner struct{ word string }

func (r failingRunner) Rows(_ context.Context, sql string, _ int) ([]string, [][]string, bool, []dss.Column, error) {
	p := strings.Index(sql, r.word)
	line := strings.Count(sql[:p], "\n") + 1
	col := p - (strings.LastIndex(sql[:p], "\n") + 1)
	return nil, nil, false, nil, fmt.Errorf("SQL compilation error:\nsyntax error line %d at position %d unexpected '%s'.", line, col, r.word)
}
func (failingRunner) Describe() string { return "Snowflake direct (test)" }

func TestAFailedRunSaysWhereInTheTypedTextTheErrorIs(t *testing.T) {
	var sent, via []string
	s := consoleServer(t, "Snowflake", &sent, &via)
	c, _ := s.client("dev")
	c.SetDirect(func(dss.QueryTarget) dss.DirectRunner { return failingRunner{"FORM"} })
	typed := "-- ventes\nSELECT n\nFORM src WHERE d <= '${d}'"
	body, _ := json.Marshal(map[string]string{"project": "P", "connection": "wh", "sql": typed})
	rec := post(t, s, "/api/console/run", string(body))
	var resp runError
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusBadGateway || resp.Place == nil || len(resp.Place.Marks) != 1 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if m := resp.Place.Marks[0]; typed[m.From:m.To] != "FORM" || m.Line != 3 {
		t.Fatalf("mark %+v in %q", m, typed)
	}
}
