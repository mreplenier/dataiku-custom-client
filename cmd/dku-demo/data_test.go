package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"dku/internal/dss"
)

// The demo reads back every kind of term the client writes: a filter the demo
// cannot parse would be refused, and the panel would never be seen filtering.
func TestTheDemoReadsTheClientsFilters(t *testing.T) {
	schema := []dss.Column{{Name: "statut", Type: "string"}, {Name: "montant", Type: "double"}}
	terms := []dss.FilterTerm{
		{Column: "statut", Op: "eq", Value: `dit "oui" \ non`},
		{Column: "statut", Op: "ne", Value: "RESILIE"},
		{Column: "statut", Op: "contains", Value: "actif"},
		{Column: "statut", Op: "starts", Value: "AC"},
		{Column: "statut", Op: "nonempty"},
		{Column: "montant", Op: "le", Value: "12.5"},
		{Column: "montant", Op: "empty"},
		{Op: "search", Value: "oui"},
		{Column: "statut", Op: "in", Values: []string{"A", "B"}},
		{Column: "montant", Op: "in", Values: []string{"1", "2.5"}},
	}
	formula, err := dss.FilterFormula(terms, schema)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseFilter(formula)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, terms) {
		t.Fatalf("got  %+v\nwant %+v", got, terms)
	}
	if _, err := parseFilter(`val("x") > 2`); err == nil {
		t.Fatal("an unknown formula is parsed")
	}
}

// Every read the client writes on a table, the demo answers with the same rows
// the data endpoint would have filtered: the two paths of the panel must not
// show two different datasets.
func TestTheDemoAnswersTheClientsTableReads(t *testing.T) {
	p := syntheticProject(1)
	name := "contrats_enrichis"
	// As the client receives it: through JSON.
	raw, _ := json.Marshal(p.datasetDef(name))
	var def map[string]any
	json.Unmarshal(raw, &def)
	plan, why := dss.PlanTable(def, dss.VarSources{Project: "SINISTRES"})
	if plan == nil {
		t.Fatal(why)
	}
	q := &queryAPI{projects: map[string]*project{"SINISTRES": p}, queries: map[string]*demoQuery{}}
	cols := p.columnsOf(name)
	all := tableRows(cols, demoRows, "SINISTRES."+name, false)
	for _, filter := range [][]dss.FilterTerm{
		nil,
		{{Column: "statut", Op: "eq", Value: "ACTIF"}},
		{{Column: "statut", Op: "ne", Value: "ACTIF"}, {Column: "montant_prime", Op: "ge", Value: "1000"}},
		{{Column: "code_agence", Op: "contains", Value: "ag0"}},
		{{Column: "statut", Op: "empty"}},
		{{Op: "search", Value: "susp"}},
		{{Column: "contrat_id", Op: "in", Values: []string{"100001", "100010"}}},
	} {
		want := filterRows(cols, all, filter)
		sql, err := plan.Count(filter)
		if err != nil {
			t.Fatal(err)
		}
		dq, msg, ok := q.browse(p, "SINISTRES", sql)
		if !ok || dq == nil || dq.out[0][0] != strconv.Itoa(len(want)) {
			t.Fatalf("%v: count %q → %v %q", filter, sql, dq, msg)
		}
		sql, err = plan.Select(dss.ReadSpec{Filter: filter, Sort: &dss.SortKey{Column: "montant_prime", Desc: true}}, []string{"contrat_id", "montant_prime"}, 5)
		if err != nil {
			t.Fatal(err)
		}
		dq, msg, ok = q.browse(p, "SINISTRES", sql)
		if !ok || dq == nil {
			t.Fatalf("%v: select %q → %q", filter, sql, msg)
		}
		if len(dq.cols) != 2 || len(dq.out) != min(6, len(want)) {
			t.Fatalf("%v: %d columns, %d rows for %d", filter, len(dq.cols), len(dq.out), len(want))
		}
		for i := 1; i < len(dq.out); i++ {
			a, _ := strconv.ParseFloat(dq.out[i-1][1], 64)
			b, _ := strconv.ParseFloat(dq.out[i][1], 64)
			if a < b {
				t.Fatalf("%v: not sorted: %v", filter, dq.out)
			}
		}
	}
}
