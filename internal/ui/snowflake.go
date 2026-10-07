package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/snowflake"
)

// snowRunner answers a DSS connection's queries from Snowflake directly.
type snowRunner struct {
	c   *snowflake.Client
	err error // why there is no client: said on every query, never skipped
}

func (r *snowRunner) Rows(ctx context.Context, sql string, limit int) ([]string, [][]string, bool, []dss.Column, error) {
	if r.err != nil {
		return nil, nil, false, nil, r.err
	}
	header, rows, more, cols, err := r.c.Query(ctx, sql, limit)
	if err != nil {
		return nil, nil, false, nil, err
	}
	schema := make([]dss.Column, len(cols))
	for i, c := range cols {
		schema[i] = dss.Column{Name: c.Name, Type: c.Type}
	}
	return header, rows, more, schema, nil
}

func (r *snowRunner) Describe() string {
	if r.c != nil {
		return "Snowflake direct (" + r.c.Account() + ")"
	}
	return "Snowflake direct"
}

// snowflakeRoute is the routing every DSS client gets: the queries of the
// Snowflake connections named in the settings go to Snowflake, the rest to
// DSS. A direct connection that cannot be built — no token — answers with
// that reason rather than quietly handing the query back to DSS: the person
// asked for these reads to bypass DSS, and a silent fallback would read
// through other rights than the ones they set up.
func (s *Server) snowflakeRoute(cfg config.Snowflake) func(dss.QueryTarget) dss.DirectRunner {
	if !cfg.Enabled() {
		return nil
	}
	var once sync.Once
	var runner *snowRunner
	return func(t dss.QueryTarget) dss.DirectRunner {
		if !strings.EqualFold(t.Type, "Snowflake") || !slices.ContainsFunc(cfg.Connections, func(c string) bool {
			return strings.EqualFold(strings.TrimSpace(c), t.Connection)
		}) {
			return nil
		}
		once.Do(func() { runner = s.newSnowRunner(cfg) })
		return runner
	}
}

func (s *Server) newSnowRunner(cfg config.Snowflake) *snowRunner {
	token, _, err := cfg.ResolveToken(s.secrets())
	if err != nil {
		return &snowRunner{err: err}
	}
	c, err := snowflake.New(snowflake.Config{
		Account: cfg.Account, Warehouse: cfg.Warehouse, Role: cfg.Role,
		Database: cfg.Database, Schema: cfg.Schema,
	}, token)
	return &snowRunner{c: c, err: err}
}

// SnowflakeTest is who Snowflake says the token is, and with what.
type SnowflakeTest struct {
	User      string `json:"user"`
	Role      string `json:"role"`
	Warehouse string `json:"warehouse"`
}

// handleSnowflakeTest checks the form's values — not the saved ones — by
// asking Snowflake who it is talking to. A read of three session functions,
// nothing else.
func (s *Server) handleSnowflakeTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var in snowflakeUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	token := ""
	if in.Token != nil {
		token = strings.TrimSpace(*in.Token)
	}
	if token == "" {
		s.mu.Lock()
		saved := s.cfg.Snowflake
		s.mu.Unlock()
		t, _, err := saved.ResolveToken(s.secrets())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		token = t
	}
	c, err := snowflake.New(snowflake.Config{
		Account: in.Account, Warehouse: in.Warehouse, Role: in.Role, Database: in.Database, Schema: in.Schema,
	}, token)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	_, rows, _, _, err := c.Query(ctx, "SELECT CURRENT_USER(), CURRENT_ROLE(), CURRENT_WAREHOUSE()", 1)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: err.Error()})
		return
	}
	if len(rows) != 1 || len(rows[0]) < 3 {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "Snowflake a répondu sans dire qui il voyait"})
		return
	}
	writeJSON(w, http.StatusOK, &SnowflakeTest{User: rows[0][0], Role: rows[0][1], Warehouse: rows[0][2]})
}
