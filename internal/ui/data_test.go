package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
	return "/api/dataset/data?instance=dev&project=P&name=d&filter=" + url.QueryEscape(filter)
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
	var got dss.DataSample
	json.Unmarshal(rec.Body.Bytes(), &got)
	if sent != `strval("statut") == "ACTIF"` || len(got.Rows) != 1 || got.Filter == nil || got.Filter.Ignored != 0 {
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
