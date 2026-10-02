package main

import (
	"reflect"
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
