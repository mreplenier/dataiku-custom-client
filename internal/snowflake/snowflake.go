// Package snowflake reads from Snowflake directly, over its SQL API.
//
// The SQL API (POST /api/v2/statements) is plain HTTPS and JSON, so this is
// net/http and nothing else: no driver, no dependency, and the same client
// shape as the DSS one beside it. A statement that finishes within the
// request comes back with its first partition of rows; one that does not is
// polled by its handle until it does.
//
// Nothing here decides what may be sent: the caller has read the statements
// and, when they can change more than the session, has asked first
// (dss.PrepareScript). A text of several statements is one request and so one
// session.
package snowflake

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Config is how to reach one Snowflake account.
type Config struct {
	// Account is the account identifier (xy12345.eu-west-1, orgname-account)
	// or the whole URL, for a proxy or a private link.
	Account   string
	Warehouse string
	Role      string
	Database  string
	Schema    string
	// TokenType is how Snowflake reads the bearer token:
	// PROGRAMMATIC_ACCESS_TOKEN (the default) or OAUTH.
	TokenType string
}

// Column is one column of a result, typed in DSS's words so that the rows read
// the same as when DSS read them.
type Column struct {
	Name string
	Type string
}

// Client sends statements to one account.
type Client struct {
	cfg   Config
	base  string
	token string
	http  *http.Client
	// poll is how long to wait between two asks about a running statement.
	poll time.Duration
}

// New builds a client. The token is a programmatic access token or an OAuth
// access token, as TokenType says.
func New(cfg Config, token string) (*Client, error) {
	if strings.TrimSpace(cfg.Account) == "" {
		return nil, fmt.Errorf("compte Snowflake non renseigné")
	}
	if token == "" {
		return nil, fmt.Errorf("aucun jeton Snowflake")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.Account), "/")
	if !strings.Contains(base, "://") {
		base = "https://" + base + ".snowflakecomputing.com"
	}
	if cfg.TokenType == "" {
		cfg.TokenType = "PROGRAMMATIC_ACCESS_TOKEN"
	}
	return &Client{cfg: cfg, base: base, token: token, http: &http.Client{Timeout: 2 * time.Minute}, poll: 500 * time.Millisecond}, nil
}

// Account is the account this client reads, as configured.
func (c *Client) Account() string { return c.cfg.Account }

// statementResponse is the SQL API's answer, finished or not.
type statementResponse struct {
	Code               string `json:"code"`
	Message            string `json:"message"`
	StatementHandle    string `json:"statementHandle"`
	StatementStatusURL string `json:"statementStatusUrl"`
	// StatementHandles is set once a multi-statement request has finished:
	// one handle per statement, in the order they were sent.
	StatementHandles  []string `json:"statementHandles"`
	ResultSetMetaData struct {
		NumRows int64 `json:"numRows"`
		RowType []struct {
			Name  string `json:"name"`
			Type  string `json:"type"`
			Scale int    `json:"scale"`
		} `json:"rowType"`
		// PartitionInfo lists the result's partitions; the response carries
		// the first one's rows, the others are asked for by number.
		PartitionInfo []struct {
			RowCount int64 `json:"rowCount"`
		} `json:"partitionInfo"`
	} `json:"resultSetMetaData"`
	Data [][]*string `json:"data"`
}

// ignoreCase precedes every statement sent: see Query.
const ignoreCase = "ALTER SESSION SET QUOTED_IDENTIFIERS_IGNORE_CASE = TRUE; "

// Query runs one statement, or a script sent in one request and so run in one
// session, and returns the first rows of the last statement: at most limit, and
// whether there were more. Values are written as DSS writes them: dates as
// dates, timestamps in ISO, NULL as an empty cell.
func (c *Client) Query(ctx context.Context, sql string, limit int) (header []string, rows [][]string, more bool, cols []Column, err error) {
	// DSS writes table names between double quotes, and a connection set up
	// not to be case sensitive resolves them as Snowflake does unquoted ones.
	// Quoted names must resolve the same way here, or "dev_DB" is looked up as
	// exactly that and is not DEV_DB. A name that exists in two cases fails
	// loudly as ambiguous rather than picking one.
	//
	// The SQL API refuses this parameter in the payload (error 391917), so it
	// is set by a first statement of the same request, which shares the
	// session with the query that follows. MULTI_STATEMENT_COUNT 0 leaves the
	// number of statements free, so a SQL text that holds several still runs.
	body := map[string]any{"statement": ignoreCase + sql, "timeout": statementTimeout(ctx),
		"parameters": map[string]any{"MULTI_STATEMENT_COUNT": 0}}
	for k, v := range map[string]string{"warehouse": c.cfg.Warehouse, "role": c.cfg.Role, "database": c.cfg.Database, "schema": c.cfg.Schema} {
		if v != "" {
			body[k] = v
		}
	}
	resp, err := c.do(ctx, http.MethodPost, "/api/v2/statements", body)
	if err != nil {
		return nil, nil, false, nil, err
	}
	// Still running: asked again by its handle until it is not.
	for resp.ResultSetMetaData.RowType == nil && len(resp.StatementHandles) == 0 && resp.StatementHandle != "" {
		select {
		case <-ctx.Done():
			// Left running, a statement keeps its warehouse busy until its
			// own timeout, long after nobody waits for it.
			c.cancel(resp.StatementHandle)
			return nil, nil, false, nil, ctx.Err()
		case <-time.After(c.poll):
		}
		if resp, err = c.do(ctx, http.MethodGet, "/api/v2/statements/"+resp.StatementHandle, nil); err != nil {
			return nil, nil, false, nil, err
		}
	}
	// The rows are the last statement's: the session setting comes first.
	handle := resp.StatementHandle
	if n := len(resp.StatementHandles); n > 0 {
		handle = resp.StatementHandles[n-1]
		if resp, err = c.do(ctx, http.MethodGet, "/api/v2/statements/"+handle, nil); err != nil {
			return nil, nil, false, nil, err
		}
	}

	meta := resp.ResultSetMetaData
	for _, rt := range meta.RowType {
		header = append(header, rt.Name)
		cols = append(cols, Column{Name: rt.Name, Type: dssType(rt.Type, rt.Scale)})
	}
	data := resp.Data
	for part := 1; ; part++ {
		for _, raw := range data {
			if limit >= 0 && len(rows) == limit {
				more = true
				break
			}
			row := make([]string, len(raw))
			for i, v := range raw {
				if v != nil && i < len(meta.RowType) {
					row[i] = display(*v, meta.RowType[i].Type)
				}
			}
			rows = append(rows, row)
		}
		// A large result comes in partitions, and only the first is in the
		// answer: the others are read while rows are still wanted, so that a
		// long answer is never taken for a short one.
		if more || part >= len(meta.PartitionInfo) || handle == "" {
			break
		}
		next, err := c.do(ctx, http.MethodGet, "/api/v2/statements/"+handle+"?partition="+strconv.Itoa(part), nil)
		if err != nil {
			return nil, nil, false, nil, err
		}
		data = next.Data
	}
	if meta.NumRows > int64(len(rows)) {
		more = true
	}
	return header, rows, more, cols, nil
}

// statementTimeout is how long Snowflake may run a statement: as long as the
// caller waits, when it says, and otherwise under the two minutes a preview is
// given.
func statementTimeout(ctx context.Context) int {
	if deadline, ok := ctx.Deadline(); ok {
		if secs := int(time.Until(deadline).Seconds()) - 5; secs > 0 {
			return secs
		}
		return 1
	}
	return 110
}

// cancel asks Snowflake to stop a statement nobody is waiting for any more.
// Best effort: the caller has already given up.
func (c *Client) cancel(handle string) {
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	_, _ = c.do(ctx, http.MethodPost, "/api/v2/statements/"+handle+"/cancel", map[string]any{})
}

// Error is what Snowflake said about a statement it refused or failed.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Snowflake %s : %s", e.Code, e.Message)
	}
	return fmt.Sprintf("Snowflake (HTTP %d) : %s", e.Status, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*statementResponse, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", c.cfg.TokenType)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dku")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Snowflake injoignable : %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	var out statementResponse
	_ = json.Unmarshal(raw, &out)
	switch {
	case res.StatusCode == http.StatusOK || res.StatusCode == http.StatusAccepted:
		return &out, nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, &Error{Status: res.StatusCode, Code: out.Code, Message: nonEmpty(out.Message, "jeton refusé ou sans droit — Réglages → Snowflake direct")}
	default:
		return nil, &Error{Status: res.StatusCode, Code: out.Code, Message: nonEmpty(out.Message, strings.TrimSpace(string(raw)))}
	}
}

// dssType names a Snowflake column type the way DSS would show it.
func dssType(t string, scale int) string {
	switch strings.ToLower(t) {
	case "fixed":
		if scale > 0 {
			return "double"
		}
		return "bigint"
	case "real":
		return "double"
	case "text":
		return "string"
	case "boolean":
		return "boolean"
	case "date", "timestamp_ntz", "timestamp_ltz", "timestamp_tz":
		return "date"
	}
	return "string"
}

// display writes a value as text. The SQL API sends dates as a count of days
// and timestamps as seconds since the epoch, which is not what anyone reading
// a table expects; everything else is already text.
func display(v, t string) string {
	switch strings.ToLower(t) {
	case "date":
		if days, err := strconv.ParseInt(v, 10, 64); err == nil {
			return time.Unix(days*86400, 0).UTC().Format("2006-01-02")
		}
	case "timestamp_ntz", "timestamp_ltz":
		if ts, ok := epoch(v); ok {
			return ts.UTC().Format("2006-01-02 15:04:05")
		}
	case "timestamp_tz":
		// "seconds.fraction offset", the offset in minutes plus 1440.
		parts := strings.Fields(v)
		if ts, ok := epoch(parts[0]); ok {
			if len(parts) == 2 {
				if off, err := strconv.Atoi(parts[1]); err == nil {
					return ts.In(time.FixedZone("", (off-1440)*60)).Format("2006-01-02 15:04:05 -07:00")
				}
			}
			return ts.UTC().Format("2006-01-02 15:04:05")
		}
	}
	return v
}

func epoch(v string) (time.Time, bool) {
	sec, frac, _ := strings.Cut(v, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	var ns int64
	if frac != "" {
		frac = (frac + "000000000")[:9]
		ns, _ = strconv.ParseInt(frac, 10, 64)
	}
	return time.Unix(s, ns), true
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
