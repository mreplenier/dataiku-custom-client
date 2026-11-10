package dss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/config"
)

// importedTable serves a dataset pointed at an existing table and declaring
// what the test says, the database that knows the table, and records the save.
func importedTable(t *testing.T, declared, types string) (*Client, *map[string]any) {
	t.Helper()
	var saved map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/public/api/sql/queries/" && r.Method == http.MethodPost:
			fmt.Fprintf(w, `{"queryId":"q1","schema":%s}`, types)
		case r.URL.Path == "/public/api/sql/queries/q1/stream":
			fmt.Fprint(w, "id\tpays\n1\tFR\n")
		case r.URL.Path == "/public/api/sql/queries/q1/finish-streaming":
			fmt.Fprint(w, `{}`)
		case r.Method == http.MethodPut:
			json.NewDecoder(r.Body).Decode(&saved)
			fmt.Fprint(w, `{}`)
		case strings.Contains(r.URL.Path, "/datasets/"):
			fmt.Fprintf(w, `{"name":"ref_pays","type":"Snowflake","managed":false,"flowOptions":{"virtualizable":false},
			  "params":{"connection":"sf","catalog":"AN","schema":"DKU","table":"REF_PAYS","mode":"table"},
			  "schema":{"columns":%s,"userModified":false}}`, declared)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, _ := NewWithKey(config.Instance{Name: "t", URL: srv.URL}, "k")
	return c, &saved
}

// The imported table has no recipe to compute its schema, so the table is
// asked, and the dataset is saved as read with only its columns replaced.
func TestInferSchemaDeclaresTheTablesColumns(t *testing.T) {
	c, saved := importedTable(t, `[]`, `[{"name":"id","type":"bigint"},{"name":"pays","type":"string"}]`)
	cols, err := c.InferSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 {
		t.Fatalf("colonnes = %+v", cols)
	}
	got := (*saved)["schema"].(map[string]any)["columns"].([]any)
	if len(got) != 2 || got[1].(map[string]any)["name"] != "pays" || got[0].(map[string]any)["type"] != "bigint" {
		t.Errorf("schéma écrit = %v", got)
	}
	if (*saved)["flowOptions"] == nil {
		t.Error("ce que la lecture portait a disparu à l'écriture")
	}
}

// A schema someone computed is not replaced by whatever the table says today.
func TestInferSchemaLeavesADeclaredSchemaAlone(t *testing.T) {
	c, saved := importedTable(t, `[{"name":"id","type":"bigint"}]`, `[{"name":"id","type":"bigint"},{"name":"pays","type":"string"}]`)
	_, err := c.InferSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err == nil || !strings.Contains(err.Error(), "déclare déjà") {
		t.Fatalf("err = %v", err)
	}
	if *saved != nil {
		t.Error("un schéma déclaré a été réécrit")
	}
}

// DSS needs a type for every column, and one made up would be believed.
func TestInferSchemaDoesNotInventATypeTheDatabaseDidNotGive(t *testing.T) {
	c, saved := importedTable(t, `[]`, `[{"name":"id"},{"name":"pays","type":"string"}]`)
	_, err := c.InferSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err == nil || !strings.Contains(err.Error(), "id") {
		t.Fatalf("err = %v", err)
	}
	if *saved != nil {
		t.Error("un schéma sans type a été écrit")
	}
}

// The table gained a column, lost one and changed a type: each says so, and the
// columns the two share are not reported as changes.
func TestPreviewSchemaSaysWhatTheTableChanged(t *testing.T) {
	c, saved := importedTable(t,
		`[{"name":"id","type":"bigint"},{"name":"pays","type":"string"},{"name":"ancien","type":"string"}]`,
		`[{"name":"id","type":"bigint"},{"name":"pays","type":"int"},{"name":"region","type":"string"}]`)
	r, err := c.PreviewSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, col := range r.Columns {
		kinds[col.Name] = col.Kind
	}
	if kinds["id"] != " " || kinds["pays"] != "~" || kinds["region"] != "+" || kinds["ancien"] != "-" {
		t.Errorf("colonnes = %+v", r.Columns)
	}
	if r.Identical || r.Token == "" {
		t.Errorf("identique = %v, jeton = %q", r.Identical, r.Token)
	}
	if r.Summary != "1 colonne ajoutée, 1 retirée, 1 type changé" {
		t.Errorf("résumé = %q", r.Summary)
	}
	if *saved != nil {
		t.Error("un aperçu a écrit")
	}
}

// What the schema said of a column the table still has survives the replace:
// only the type is the table's to give.
func TestReplaceSchemaKeepsWhatTheSchemaSaidOfAKeptColumn(t *testing.T) {
	c, saved := importedTable(t,
		`[{"name":"id","type":"bigint","comment":"clé"},{"name":"pays","type":"string","maxLength":2,"comment":"ISO"}]`,
		`[{"name":"region","type":"string"},{"name":"pays","type":"int"},{"name":"id","type":"bigint"}]`)
	r, err := c.PreviewSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReplaceSchema(context.Background(), "P", "ref_pays", VarSources{}, r.Token); err != nil {
		t.Fatal(err)
	}
	got := (*saved)["schema"].(map[string]any)["columns"].([]any)
	if len(got) != 3 {
		t.Fatalf("schéma écrit = %v", got)
	}
	region, pays, id := got[0].(map[string]any), got[1].(map[string]any), got[2].(map[string]any)
	if region["name"] != "region" || pays["name"] != "pays" || id["name"] != "id" {
		t.Errorf("l'ordre n'est pas celui de la table : %v", got)
	}
	if id["comment"] != "clé" || pays["comment"] != "ISO" {
		t.Errorf("commentaires perdus : %v", got)
	}
	if pays["type"] != "int" || pays["maxLength"] != nil {
		t.Errorf("pays = %v", pays)
	}
	if (*saved)["flowOptions"] == nil {
		t.Error("ce que la lecture portait a disparu à l'écriture")
	}
}

// A replace sent on a comparison that no longer holds writes nothing.
func TestReplaceSchemaRefusesAComparisonThatNoLongerHolds(t *testing.T) {
	c, saved := importedTable(t, `[{"name":"id","type":"bigint"}]`, `[{"name":"id","type":"bigint"},{"name":"pays","type":"string"}]`)
	_, err := c.ReplaceSchema(context.Background(), "P", "ref_pays", VarSources{}, "ancien-jeton")
	if !errors.Is(err, ErrSchemaMoved) {
		t.Fatalf("err = %v", err)
	}
	if *saved != nil {
		t.Error("écrit sur une comparaison périmée")
	}
}

// A schema that already says what the table says is not written again.
func TestReplaceSchemaLeavesAnIdenticalSchemaAlone(t *testing.T) {
	c, saved := importedTable(t, `[{"name":"id","type":"bigint"}]`, `[{"name":"ID","type":"BIGINT"}]`)
	r, err := c.PreviewSchema(context.Background(), "P", "ref_pays", VarSources{})
	if err != nil || !r.Identical {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if _, err := c.ReplaceSchema(context.Background(), "P", "ref_pays", VarSources{}, r.Token); err != nil {
		t.Fatal(err)
	}
	if *saved != nil {
		t.Error("un schéma identique a été réécrit")
	}
}
