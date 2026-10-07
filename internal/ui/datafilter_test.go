package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dku/internal/config"
	"dku/internal/dss"
)

// dataDSS serves one dataset, d, with a schema, and its rows — filtered by
// the one formula it knows, the way a DSS that applies the parameter does.
func dataDSS(t *testing.T, sent *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/datasets/d/data/"):
			*sent = r.URL.Query().Get("filter")
			if *sent == `strval("statut") == "ACTIF"` {
				w.Write([]byte("statut\tmontant\nACTIF\t3\n"))
				return
			}
			w.Write([]byte("statut\tmontant\nACTIF\t3\nRESILIE\t10\n"))
		case strings.HasSuffix(r.URL.Path, "/datasets/d"):
			w.Write([]byte(`{"name":"d","type":"PostgreSQL","params":{"connection":"pg","table":"D"},
			  "schema":{"columns":[{"name":"statut","type":"string"},{"name":"montant","type":"double"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func dataURL(filter string) string {
	spec := filter
	if strings.HasPrefix(filter, "[") {
		spec = `{"filter":` + filter + `}`
	}
	return "/api/dataset/data?instance=dev&project=P&name=d&spec=" + url.QueryEscape(spec)
}

// The page sends terms; the formula is written here and goes to DSS, and the
// rows come back with what each column offers to filter with.
func TestTheRowsAreReadThroughAFilterWrittenInGo(t *testing.T) {
	var sent string
	s := newTestServer(t, dataDSS(t, &sent).URL)
	rec := request(t, s, dataURL(`[{"column":"statut","op":"eq","value":"ACTIF"}]`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got dss.DatasetRead
	json.Unmarshal(rec.Body.Bytes(), &got)
	if sent != `strval("statut") == "ACTIF"` || got.DataSample == nil || len(got.Rows) != 1 || got.Filter == nil || got.Filter.Ignored != 0 {
		t.Fatalf("sent %q, got %+v", sent, got)
	}
	if len(got.Operators["num"]) == 0 || len(got.Profiles) != 2 || len(got.Orders) != 2 {
		t.Fatalf("operators=%v profiles=%d orders=%d", got.Operators, len(got.Profiles), len(got.Orders))
	}
}

// A term that does not fit the schema never reaches DSS.
func TestAFilterThatDoesNotFitIsRefusedBeforeDSS(t *testing.T) {
	sent := "untouched"
	s := newTestServer(t, dataDSS(t, &sent).URL)
	for _, f := range []string{
		`[{"column":"montant","op":"gt","value":"beaucoup"}]`,
		`[{"column":"absente","op":"eq","value":"x"}]`,
		`pas du json`,
	} {
		rec := request(t, s, dataURL(f))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", f, rec.Code)
		}
	}
	if sent != "untouched" {
		t.Fatalf("DSS was asked with %q", sent)
	}
}

// tableDSS serves a Snowflake dataset whose filtered reads go to the query
// API: what was sent is kept, and the rows are whatever the query returns.
func tableDSS(t *testing.T, sent *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/variables/"):
			w.Write([]byte(`{"standard":{},"local":{}}`))
		case strings.HasSuffix(p, "/datasets/d/data/"):
			w.Write([]byte("statut\tmontant\nACTIF\t3\n"))
		case strings.HasSuffix(p, "/datasets/d"):
			w.Write([]byte(`{"name":"d","type":"Snowflake","params":{"connection":"sf","schema":"S","table":"D"},
			  "schema":{"columns":[{"name":"statut","type":"string"},{"name":"montant","type":"double"}]}}`))
		case p == "/public/api/sql/queries/":
			var in struct{ Query string }
			json.NewDecoder(r.Body).Decode(&in)
			*sent = append(*sent, in.Query)
			w.Write([]byte(`{"queryId":"q"}`))
		case p == "/public/api/sql/queries/q/stream":
			if strings.Contains((*sent)[len(*sent)-1], "COUNT(*)") {
				w.Write([]byte("dku_lignes\n42\n"))
				return
			}
			w.Write([]byte("statut\tmontant\nACTIF\t10\nACTIF\t3\n"))
		case p == "/public/api/sql/queries/q/finish-streaming":
			w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A filter and an order on a table go to its database, and the answer says so.
func TestAFilteredReadOfATableGoesToItsDatabase(t *testing.T) {
	var sent []string
	s := newTestServer(t, tableDSS(t, &sent).URL)
	rec := request(t, s, dataURL(`{"filter":[{"column":"statut","op":"eq","value":"ACTIF"}],"sort":{"column":"montant","desc":true}}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got dss.DatasetRead
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Source.Kind != "sql" || got.Sorted == nil || !got.Queryable || len(sent) != 1 ||
		!strings.Contains(sent[0], `WHERE "statut" = 'ACTIF'`) || !strings.Contains(sent[0], `"montant" DESC`) {
		t.Fatalf("source %+v sorted %v sent %q", got.Source, got.Sorted, sent)
	}
	rec = request(t, s, "/api/dataset/count?instance=dev&project=P&name=d")
	var n CountResponse
	json.Unmarshal(rec.Body.Bytes(), &n)
	if rec.Code != http.StatusOK || n.Count != 42 {
		t.Fatalf("count %d: %s", rec.Code, rec.Body.String())
	}
}

// When the database cannot be asked, the read goes through DSS and says why.
func TestAReadTheDatabaseRefusesFallsBackToDSS(t *testing.T) {
	var sent string
	s := newTestServer(t, dataDSS(t, &sent).URL)
	rec := request(t, s, dataURL(`{"filter":[{"column":"statut","op":"eq","value":"ACTIF"}]}`))
	var got dss.DatasetRead
	json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got.Source.Kind != "dss" || got.Source.Fallback == "" || got.Queryable {
		t.Fatalf("%d %+v", rec.Code, got.Source)
	}
	// A draw at random with a filter has no single meaning through DSS.
	rec = request(t, s, dataURL(`{"filter":[{"column":"statut","op":"eq","value":"ACTIF"}],"random":true}`))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("random with a filter through DSS: %d", rec.Code)
	}
}

// Two instances' rows are matched by key; a key read on one side only is
// looked up on the other before it is called missing.
func TestRowsAreComparedAcrossInstancesAndLookedUp(t *testing.T) {
	serve := func(rows map[string]string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			switch {
			case strings.HasSuffix(p, "/variables/"):
				w.Write([]byte(`{"standard":{},"local":{}}`))
			case strings.HasSuffix(p, "/datasets/d/data/"):
				w.Write([]byte("id\tv\n"))
				filter := r.URL.Query().Get("filter")
				for _, id := range []string{"1", "2", "3", "4"} {
					v, ok := rows[id]
					if !ok || (filter != "" && !strings.Contains(filter, "== "+id)) {
						continue
					}
					w.Write([]byte(id + "\t" + v + "\n"))
				}
			case strings.HasSuffix(p, "/datasets/d"):
				w.Write([]byte(`{"name":"d","type":"Filesystem","params":{"connection":"fs","path":"/d"},
				  "schema":{"columns":[{"name":"id","type":"bigint"},{"name":"v","type":"string"}]}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	t.Setenv("DKU_DEV_API_KEY", "k")
	t.Setenv("DKU_PROD_API_KEY", "k")
	cfg := &config.Config{DefaultInstance: "dev", Instances: []config.Instance{
		{Name: "dev", URL: serve(map[string]string{"1": "a", "2": "b", "3": "c"}).URL, Role: config.RoleDesign},
		{Name: "prod", URL: serve(map[string]string{"1": "a", "2": "B", "4": "d"}).URL, Role: config.RoleAutomation},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := request(t, s, "/api/diff/data?instance=dev&project=P&name=d&against=prod")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got DataDiffResponse
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Key != "id" || got.Same != 1 || got.Changed != 1 || got.HereOnly != 1 || got.ThereOnly != 1 || got.Unknown != 0 {
		t.Fatalf("%s", rec.Body.String())
	}
}

// A read that goes through DSS although direct reads are set up says why, with
// no filter asked: the first rows of a connection left out of the settings
// are the case nobody notices.
func TestADSSReadSaysWhyItWasNotDirect(t *testing.T) {
	var sent []string
	s := newTestServer(t, tableDSS(t, &sent).URL)
	s.cfg.Snowflake = config.Snowflake{Account: "acme", Connections: []string{"autre"}}
	rec := request(t, s, dataURL(""))
	var got dss.DatasetRead
	json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got.Source.Kind != "dss" || !strings.Contains(got.Source.Why, "sf") {
		t.Fatalf("%d %+v", rec.Code, got.Source)
	}
}
