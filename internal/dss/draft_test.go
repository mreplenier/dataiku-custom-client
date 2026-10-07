package dss

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func draftClient(t *testing.T, listing string) *Client {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(listing))
	}))
	return c
}

// The address a new output gets is the one the project's *computed* datasets
// share — not the one its inputs are read from. Reading a source system and
// writing the warehouse is the ordinary case, and proposing the source would be
// proposing to write into someone else's database.
func TestDraftPutsTheOutputWhereTheProjectComputes(t *testing.T) {
	c := draftClient(t, projectDatasetsJSON)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"clients"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if d.Name != "clients_prepared" || d.RecipeName != "compute_clients_prepared" {
		t.Errorf("noms = %q / %q", d.Name, d.RecipeName)
	}
	if d.Type != "Snowflake" {
		t.Errorf("type = %q, attendait la connexion de calcul", d.Type)
	}
	if got := fieldList(d.Storage); got != "connection=snowflake_prod catalog=ANALYTICS schema=DKU table=CLIENTS_PREPARED" {
		t.Errorf("adresse = %q", got)
	}
}

// And it is spelt the way its neighbours are spelt. A warehouse in upper case
// keeps its upper case.
func TestDraftFollowsTheSpellingOfItsNeighbours(t *testing.T) {
	lower := strings.ReplaceAll(projectDatasetsJSON, `"table":"KPI_AGENCE"`, `"table":"kpi_agence"`)
	lower = strings.ReplaceAll(lower, `"table":"CONTRATS"`, `"table":"contrats"`)
	c := draftClient(t, lower)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"clients"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if got := fieldValue(d.Storage, "table"); got != "clients_prepared" {
		t.Errorf("table = %q, attendait la casse des voisines", got)
	}
}

func TestDraftDoesNotProposeANameAlreadyTaken(t *testing.T) {
	taken := strings.Replace(projectDatasetsJSON, `"name":"contrats"`, `"name":"clients_prepared"`, 1)
	c := draftClient(t, taken)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"clients"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if d.Name != "clients_prepared_2" {
		t.Errorf("nom = %q, attendait un nom libre", d.Name)
	}
}

// The query names the tables, not the datasets: it is what will run on the
// warehouse, qualified as far as the address goes.
func TestDraftQueryReadsTheRealTables(t *testing.T) {
	c := draftClient(t, projectDatasetsJSON)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"contrats", "kpi_agence"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if d.RecipeType != "sql_query" {
		t.Fatalf("type = %q, attendait du SQL entre deux tables", d.RecipeType)
	}
	sql := d.Payload
	if !strings.Contains(sql, `FROM        "ANALYTICS"."DKU"."CONTRATS" AS c`) {
		t.Errorf("le FROM ne nomme pas la table:\n%s", sql)
	}
	if !strings.Contains(sql, `LEFT JOIN   "ANALYTICS"."DKU"."KPI_AGENCE" AS k`) {
		t.Errorf("la jointure ne nomme pas la table:\n%s", sql)
	}
	// The key is the identifier the two share, and it is selected once.
	if !strings.Contains(sql, `ON   k."client_id" = c."client_id"`) {
		t.Errorf("clé de jointure manquée:\n%s", sql)
	}
	if strings.Count(sql, `"client_id"`) != 3 { // one in the SELECT, two in the ON
		t.Errorf("client_id apparaît %d fois, attendait une fois dans le SELECT:\n%s",
			strings.Count(sql, `"client_id"`), sql)
	}
	for _, col := range []string{`c."prime"`, `k."ca"`} {
		if !strings.Contains(sql, col) {
			t.Errorf("%s absent du SELECT:\n%s", col, sql)
		}
	}
}

// A single input needs no alias: a query over one table that prefixes every
// column is noise.
func TestDraftOfOneInputHasNoAliases(t *testing.T) {
	c := draftClient(t, projectDatasetsJSON)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"clients"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if strings.Contains(d.Payload, " AS ") {
		t.Errorf("alias inutile:\n%s", d.Payload)
	}
	if !strings.Contains(d.Payload, `FROM    "public"."clients"`) {
		t.Errorf("FROM = \n%s", d.Payload)
	}
	if !strings.Contains(d.Payload, "        \"nom\"\n") {
		t.Errorf("colonnes = \n%s", d.Payload)
	}
}

// Two tables sharing nothing get a join that is visibly unfinished, and the
// draft says so rather than letting it look right.
func TestDraftSaysWhenItHadToGuess(t *testing.T) {
	odd := strings.Replace(projectDatasetsJSON,
		`{"name":"client_id","type":"bigint"},{"name":"prime","type":"double"}`,
		`{"name":"num_contrat","type":"bigint"},{"name":"prime","type":"double"}`, 1)
	c := draftClient(t, odd)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"kpi_agence", "contrats"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if !strings.Contains(d.Payload, "ON   1 = 1") {
		t.Errorf("jointure inventée:\n%s", d.Payload)
	}
	if !strings.Contains(d.Note, "aucune colonne commune") {
		t.Errorf("note = %q", d.Note)
	}
}

// Inputs a query cannot name are not forced into SQL.
func TestDraftFallsBackToPythonOnFiles(t *testing.T) {
	files := `[
	 {"name":"export","projectKey":"P","type":"Filesystem","managed":false,
	  "params":{"connection":"filesystem_managed","path":"/data/export"},
	  "schema":{"columns":[{"name":"client_id","type":"string"}]}},
	 {"name":"brut","projectKey":"P","type":"S3","managed":true,
	  "params":{"connection":"s3_lake","bucket":"dku","prefix":"raw/brut"},
	  "schema":{"columns":[{"name":"client_id","type":"string"}]}}
	]`
	c := draftClient(t, files)

	d, err := c.DraftDerivation(context.Background(), "P", []string{"export", "brut"})
	if err != nil {
		t.Fatalf("DraftDerivation: %v", err)
	}
	if d.RecipeType != "python" {
		t.Fatalf("type = %q", d.RecipeType)
	}
	for _, want := range []string{
		`export = dataiku.Dataset("export").get_dataframe()`,
		`df = export.merge(brut, on="client_id", how="left")`,
		`dataiku.Dataset("export_joined").write_with_schema(df)`,
	} {
		if !strings.Contains(d.Payload, want) {
			t.Errorf("%q absent:\n%s", want, d.Payload)
		}
	}
	// A file dataset lands beside its neighbours, not at the root of the bucket.
	if got := fieldValue(d.Storage, "prefix"); got != "raw/export_joined" {
		t.Errorf("préfixe = %q", got)
	}
}

func TestDraftRefusesAnInputThatIsNotInTheProject(t *testing.T) {
	c := draftClient(t, projectDatasetsJSON)
	if _, err := c.DraftDerivation(context.Background(), "P", []string{"inconnu"}); err == nil {
		t.Fatal("entrée inconnue acceptée")
	}
}

// A source dataset is proposed on the connection the project's other sources are
// read from, with the address left to be filled in.
func TestDraftDatasetProposesTheSourceConnection(t *testing.T) {
	c := draftClient(t, projectDatasetsJSON)

	d, err := c.DraftDataset(context.Background(), "P", "")
	if err != nil {
		t.Fatalf("DraftDataset: %v", err)
	}
	if d.Type != "PostgreSQL" || fieldValue(d.Storage, "connection") != "pg_src" {
		t.Errorf("connexion = %q / %q", d.Type, fieldValue(d.Storage, "connection"))
	}
	if fieldValue(d.Storage, "table") != "" {
		t.Errorf("table = %q, attendait vide", fieldValue(d.Storage, "table"))
	}
	if fieldValue(d.Storage, "schema") != "public" {
		t.Errorf("schéma = %q, attendait celui des voisines", fieldValue(d.Storage, "schema"))
	}
}
