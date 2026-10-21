package dss

import (
	"context"
	"strings"
	"testing"
)

// The same three steps as the trail's tests, with declared schemas: a carries a
// column nothing downstream reads, and clients one nothing upstream writes.
const lineageDatasets = `[
 {"name":"clients","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"CLIENTS"},
  "schema":{"columns":[{"name":"client_id","type":"bigint"},{"name":"nom","type":"string"},{"name":"ville","type":"string"}]}},
 {"name":"a","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"A"},
  "schema":{"columns":[{"name":"cid","type":"bigint"},{"name":"nom","type":"string"},{"name":"charge_le","type":"date"}]}},
 {"name":"b","type":"Snowflake","params":{"connection":"snow","schema":"DKU","table":"B"},
  "schema":{"columns":[{"name":"nb_clients","type":"bigint"}]}}
]`

func lineageLinks(l *DatasetLineage) string {
	var b strings.Builder
	for _, s := range l.Links {
		b.WriteString(s.FromDataset + "." + s.FromColumn + " → " + s.ToDataset + "." + s.ToColumn + "\n")
	}
	return b.String()
}

func tableOf(l *DatasetLineage, name string) *LineageTable {
	for i := range l.Tables {
		if l.Tables[i].Name == name {
			return &l.Tables[i]
		}
	}
	return nil
}

func tableColumns(t *LineageTable) string {
	var names []string
	for _, c := range t.Columns {
		names = append(names, c.Name)
	}
	return strings.Join(names, ",")
}

// Every column of the middle table is followed both ways at once, and each
// table shows only the columns the lineage reaches — with a count of the rest.
func TestADatasetLineageFollowsEveryColumnBothWays(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{
		"compute_a": `SELECT client_id AS cid, nom, CURRENT_DATE AS charge_le FROM "DKU"."CLIENTS"`,
		"compute_b": `SELECT COUNT(cid) AS nb_clients FROM "DKU"."A"`,
	})
	l, err := c.TraceDataset(context.Background(), "P", g, "a")
	if err != nil {
		t.Fatalf("TraceDataset: %v", err)
	}
	for _, want := range []string{"clients.client_id → a.cid", "clients.nom → a.nom", "a.cid → b.nb_clients"} {
		if !strings.Contains(lineageLinks(l), want) {
			t.Errorf("manque %q dans\n%s", want, lineageLinks(l))
		}
	}
	if l.Tables[0].Name != "a" || tableColumns(&l.Tables[0]) != "cid,nom,charge_le" {
		t.Errorf("la table demandée vient d'abord avec tout son schéma: %+v", l.Tables[0])
	}
	clients := tableOf(l, "clients")
	if clients == nil || tableColumns(clients) != "client_id,nom" || clients.Others != 1 {
		t.Errorf("clients = %+v, attendait client_id,nom et 1 autre", clients)
	}
	// A column born in the recipe is an end, said on the upstream side.
	var born bool
	for _, e := range l.Lost {
		if e.Column == "charge_le" && e.Origin && e.Side == "up" {
			born = true
		}
	}
	if !born {
		t.Errorf("charge_le n'est pas dite née dans compute_a: %+v", l.Lost)
	}
}

// A recipe that is not read stops every column it touches, on its side.
func TestADatasetLineageSaysWhereARecipeCouldNotBeRead(t *testing.T) {
	c, g := traceClientWith(t, lineageDatasets, map[string]string{
		"compute_a": `SELECT client_id AS cid, nom, CURRENT_DATE AS charge_le FROM "DKU"."CLIENTS"`,
	})
	l, _ := c.TraceDataset(context.Background(), "P", g, "a")
	var down int
	for _, e := range l.Lost {
		if e.Recipe == "compute_b" {
			if e.Side != "down" || e.Reason == "" {
				t.Errorf("impasse mal décrite: %+v", e)
			}
			down++
		}
	}
	if len(l.Stops) != 1 || l.Stops[0].Recipe != "compute_b" || l.Stops[0].Side != "down" {
		t.Errorf("compute_b n'est pas une recipe illisible, une fois: %+v", l.Stops)
	}
	if down != 3 {
		t.Errorf("%d colonnes arrêtées par compute_b, attendait 3: %+v", down, l.Lost)
	}
}

// Without a declared schema there is nothing to start from, and that is said.
func TestADatasetLineageWithoutASchemaSaysSo(t *testing.T) {
	c, g := traceClient(t, map[string]string{})
	l, _ := c.TraceDataset(context.Background(), "P", g, "a")
	if l.Reason == "" || len(l.Links) != 0 {
		t.Errorf("attendait un refus motivé: %+v", l)
	}
}
