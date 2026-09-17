package dss

import (
	"strings"
	"testing"
)

func cols(pairs ...string) []DatasetColumn {
	out := make([]DatasetColumn, 0, len(pairs))
	for _, p := range pairs {
		name, typ, _ := strings.Cut(p, ":")
		out = append(out, DatasetColumn{Name: name, Type: typ})
	}
	return out
}

// Compared by name, which is what makes a moved column a moved column rather
// than one added and one removed.
func TestSchemaDiffReadsByNameAndNotByPosition(t *testing.T) {
	a := &DatasetSettings{Columns: cols("client_id:bigint", "email:string", "segment:string")}
	b := &DatasetSettings{Columns: cols("client_id:bigint", "segment:string", "montant:double")}

	d := diffSchemas("clients", a, b, "prod")
	got := map[string]ColumnDiff{}
	for _, col := range d.Columns {
		got[col.Name] = col
	}
	if c := got["client_id"]; c.Kind != " " || c.Moved {
		t.Errorf("client_id = %+v, attendait identique et à sa place", c)
	}
	if c := got["email"]; c.Kind != "+" || c.TherePos != 0 {
		t.Errorf("email = %+v, attendait seulement ici", c)
	}
	// Third here, second over there: la même colonne, ailleurs — et c'est un
	// écart, pas un détail.
	if c := got["segment"]; c.Kind != " " || !c.Moved || c.HerePos != 3 || c.TherePos != 2 {
		t.Errorf("segment = %+v, attendait déplacée", c)
	}
	if c := got["montant"]; c.Kind != "-" || c.HerePos != 0 {
		t.Errorf("montant = %+v, attendait seulement là-bas", c)
	}
	if d.Identical {
		t.Error("identique = true")
	}
}

// A type change is one row that says so, not a removal and an addition.
func TestSchemaDiffSaysWhenATypeChanged(t *testing.T) {
	a := &DatasetSettings{Columns: cols("montant:double")}
	b := &DatasetSettings{Columns: cols("montant:string")}

	d := diffSchemas("ventes", a, b, "prod")
	if len(d.Columns) != 1 {
		t.Fatalf("colonnes = %+v", d.Columns)
	}
	c := d.Columns[0]
	if c.Kind != "~" || c.HereType != "double" || c.ThereType != "string" {
		t.Errorf("montant = %+v", c)
	}
	if got := d.Summary("dev", "prod"); !strings.Contains(got, "1 de type différent") {
		t.Errorf("résumé = %q", got)
	}
}

// Two schemas that match on everything, including the table they point at.
func TestSchemaDiffIsIdenticalWhenNothingDiffers(t *testing.T) {
	c := cols("a:string", "b:bigint")
	a := &DatasetSettings{Type: "Snowflake", Columns: c,
		Storage: []DatasetField{{Key: "connection", Value: "snow"}, {Key: "table", Value: "T"}}}
	b := &DatasetSettings{Type: "Snowflake", Columns: c,
		Storage: []DatasetField{{Key: "connection", Value: "snow"}, {Key: "table", Value: "T"}}}

	d := diffSchemas("t", a, b, "prod")
	if !d.Identical {
		t.Errorf("identique = false : %+v", d)
	}
	if got := d.Summary("dev", "prod"); !strings.Contains(got, "mêmes colonnes") {
		t.Errorf("résumé = %q", got)
	}
}

// Same columns, another table: a schema that matches on a table that is not the
// same table is not a match, and the panel that only showed columns would say it
// was.
func TestSchemaDiffCatchesADifferentAddress(t *testing.T) {
	c := cols("a:string")
	a := &DatasetSettings{Type: "Snowflake", Columns: c,
		Storage: []DatasetField{{Key: "connection", Value: "snow_prod"}, {Key: "table", Value: "T"}}}
	b := &DatasetSettings{Type: "Snowflake", Columns: c,
		Storage: []DatasetField{{Key: "connection", Value: "snow_rec"}, {Key: "table", Value: "T"}}}

	d := diffSchemas("t", a, b, "prod")
	if d.Identical {
		t.Error("identique = true alors que l'adresse diffère")
	}
	if d.HereAddress == d.ThereAddress {
		t.Errorf("adresses = %q / %q", d.HereAddress, d.ThereAddress)
	}
}

// A dataset that has never been built declares nothing, which is not the same
// fact as a schema that lost its columns.
func TestSchemaDiffSaysWhenASideDeclaresNothing(t *testing.T) {
	a := &DatasetSettings{Columns: cols("a:string")}
	b := &DatasetSettings{}

	d := diffSchemas("t", a, b, "prod")
	if !strings.Contains(d.Note, "prod") || !strings.Contains(d.Note, "construit") {
		t.Errorf("note = %q", d.Note)
	}
}
