package dss

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"dku/internal/config"
)

var filterSchema = []Column{{Name: "statut", Type: "string"}, {Name: "montant", Type: "double"}}

func TestAFilterIsWrittenInDSSFormulas(t *testing.T) {
	got, err := FilterFormula([]FilterTerm{
		{Column: "statut", Op: "eq", Value: `dit "oui"`},
		{Column: "statut", Op: "contains", Value: "PARIS"},
		{Column: "montant", Op: "ge", Value: "1 234,5"},
		{Column: "montant", Op: "empty"},
	}, filterSchema)
	if err != nil {
		t.Fatal(err)
	}
	want := `strval("statut") == "dit \"oui\"" && contains(toLowercase(strval("statut")), "paris") && ` +
		`numval("montant") >= 1234.5 && isBlank(strval("montant"))`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAFilterThatDoesNotFitTheSchemaIsRefused(t *testing.T) {
	for _, term := range []FilterTerm{
		{Column: "absente", Op: "eq", Value: "x"},
		{Column: "statut", Op: "gt", Value: "x"},
		{Column: "montant", Op: "starts", Value: "1"},
		{Column: "montant", Op: "eq", Value: "beaucoup"},
	} {
		if f, err := FilterFormula([]FilterTerm{term}, filterSchema); err == nil {
			t.Errorf("%+v: sent %s", term, f)
		}
	}
}

func TestTheCheckOnReturnedRowsLeansTowardsAccepting(t *testing.T) {
	cases := []struct {
		term    FilterTerm
		numeric bool
		v       string
		want    bool
	}{
		{FilterTerm{Op: "contains", Value: "paris"}, false, "PARIS OPERA", true},
		{FilterTerm{Op: "eq", Value: "ACTIF"}, false, "RESILIE", false},
		{FilterTerm{Op: "gt", Value: "9"}, true, "10", true},
		{FilterTerm{Op: "gt", Value: "9"}, true, "8", false},
		// What numval makes of an empty cell is not certain: no alarm.
		{FilterTerm{Op: "lt", Value: "9"}, true, "", true},
		{FilterTerm{Op: "empty"}, false, "  ", true},
	}
	for _, c := range cases {
		if got := c.term.Matches(c.v, c.numeric); got != c.want {
			t.Errorf("%+v on %q = %v", c.term, c.v, got)
		}
	}
}

func TestAnInstanceThatIgnoresTheFilterIsCaught(t *testing.T) {
	var formula string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		formula = r.URL.Query().Get("filter")
		// Every row, whatever was asked.
		fmt.Fprint(w, "statut\tmontant\nACTIF\t1\nRESILIE\t2\nACTIF\t3\n")
	}))
	defer srv.Close()
	c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
	s, err := c.DatasetSample(context.Background(), "P", "d", filterSchema, 10, ReadSpec{Filter: []FilterTerm{{Column: "statut", Op: "eq", Value: "ACTIF"}}})
	if err != nil {
		t.Fatal(err)
	}
	if formula != `strval("statut") == "ACTIF"` {
		t.Fatalf("sent %q", formula)
	}
	if s.Filter == nil || s.Filter.Ignored != 1 || !strings.Contains(s.Notes[0], "pas été appliqué") {
		t.Fatalf("filter=%+v notes=%v", s.Filter, s.Notes)
	}
}

func TestAColumnSortsAsWhatItHolds(t *testing.T) {
	rows := [][]string{{"10"}, {""}, {"9"}, {"n/a"}, {"9"}, {"-1"}}
	p, o := profileColumn(rows, 0, true)
	if !reflect.DeepEqual(o.Asc, []int{5, 2, 4, 0, 3, 1}) {
		t.Fatalf("asc = %v", o.Asc)
	}
	// What is not a number, then the empty cells, last both ways.
	if !reflect.DeepEqual(o.Desc, []int{0, 4, 2, 5, 3, 1}) {
		t.Fatalf("desc = %v", o.Desc)
	}
	if p.Min != "-1" || p.Max != "10" || p.Empty != 1 || p.Unreadable != 1 || p.Distinct != 4 || p.Unique {
		t.Fatalf("profile = %+v", p)
	}
	if len(p.Top) != 1 || p.Top[0] != (ValueCount{Value: "9", Count: 2}) {
		t.Fatalf("top = %+v", p.Top)
	}
	sum := 0
	for _, n := range p.Bins {
		sum += n
	}
	if sum != 4 || p.Bins[0] != 1 || p.Bins[len(p.Bins)-1] != 1 {
		t.Fatalf("bins = %v", p.Bins)
	}
}

func TestATextColumnSortsWithoutCase(t *testing.T) {
	_, o := profileColumn([][]string{{"b"}, {"A"}, {"a"}, {"C"}}, 0, false)
	if !reflect.DeepEqual(o.Asc, []int{1, 2, 0, 3}) {
		t.Fatalf("asc = %v", o.Asc)
	}
	p, _ := profileColumn([][]string{{"x1"}, {"x2"}, {""}}, 0, false)
	if !p.Unique || p.Top != nil {
		t.Fatalf("all different: %+v", p)
	}
}

func TestACutCellIsNamed(t *testing.T) {
	long := strings.Repeat("a", cellLimit+5)
	s := buildSample([]string{"a", "b"}, nil, [][]string{{"x", "y"}, {"z", long}}, false, 10)
	if !reflect.DeepEqual(s.Cut, [][2]int{{1, 1}}) {
		t.Fatalf("cut = %v", s.Cut)
	}
	if len(s.Profiles) != 2 || len(s.Orders) != 2 {
		t.Fatalf("profiles=%d orders=%d", len(s.Profiles), len(s.Orders))
	}
}

// A sampling parameter an instance ignores gives the first rows: caught by
// reading the first rows again and comparing.
func TestADrawDSSDidNotMakeIsCaught(t *testing.T) {
	for _, applies := range []bool{false, true} {
		var sampling string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "statut\tmontant\n")
			if r.URL.Query().Get("sampling") != "" {
				sampling = r.URL.Query().Get("sampling")
				if applies {
					fmt.Fprint(w, "RESILIE\t9\nACTIF\t1\n")
					return
				}
			}
			fmt.Fprint(w, "ACTIF\t1\nRESILIE\t2\nACTIF\t3\n")
		}))
		c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
		s, err := c.DatasetSample(context.Background(), "P", "d", filterSchema, 2, ReadSpec{Random: true})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(sampling, `"RANDOM_FIXED_NB"`) || s.Random != applies {
			t.Fatalf("applies=%v: sampling %q random %v notes %v", applies, sampling, s.Random, s.Notes)
		}
		if !applies && !strings.Contains(s.Notes[0], "n'a pas appliqué") {
			t.Fatalf("notes %v", s.Notes)
		}
	}
}
