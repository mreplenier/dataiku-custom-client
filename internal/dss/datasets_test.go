package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const datasetDef = `{
  "projectKey": "P",
  "name": "clients",
  "type": "PostgreSQL",
  "managed": true,
  "shortDesc": "Les clients",
  "tags": ["socle"],
  "params": {"connection":"pg_dwh","schema":"dku","table":"clients","mode":"table"},
  "schema": {"columns":[{"name":"client_id","type":"bigint"}]},
  "partitioning": {"dimensions":[{"name":"date"}]},
  "versionTag": {"versionNumber": 7}
}`

func TestDatasetSettingsReadsWhatThePanelShows(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(datasetDef))
	}))

	s, err := c.DatasetSettings(context.Background(), "P", "clients")
	if err != nil {
		t.Fatalf("DatasetSettings: %v", err)
	}
	// Read from the definition, in address order, and without the flags that sit
	// beside them: mode says how the table is read, not where it is.
	if got := fieldList(s.Storage); got != "connection=pg_dwh schema=dku table=clients" {
		t.Errorf("storage = %q, want the connection, the schema then the table", got)
	}
	if !s.Managed || s.ShortDesc != "Les clients" || len(s.Tags) != 1 {
		t.Errorf("settings = %+v", s)
	}
	if len(s.Columns) != 1 || s.Columns[0].Name != "client_id" {
		t.Errorf("columns = %+v", s.Columns)
	}
}

// The rule the whole file rests on: a save is the definition that was read, with
// the edited fields replaced. Everything this client does not show — partitioning
// here — has to survive it.
func TestSaveDatasetSettingsKeepsWhatItDoesNotShow(t *testing.T) {
	var written map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			json.NewDecoder(r.Body).Decode(&written)
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(datasetDef))
	}))

	err := c.SaveDatasetSettings(context.Background(), "P", "clients", &DatasetSettings{
		Storage: []DatasetField{
			{Key: "connection", Value: "pg_lab"},
			{Key: "schema", Value: "dku"},
			{Key: "table", Value: "clients_v2"},
		},
		ShortDesc: "Repris", Tags: []string{"socle", "revu"},
	})
	if err != nil {
		t.Fatalf("SaveDatasetSettings: %v", err)
	}
	if written["partitioning"] == nil || written["versionTag"] == nil {
		t.Errorf("a field the panel never shows was dropped: %v", written)
	}
	params, _ := written["params"].(map[string]any)
	if params["connection"] != "pg_lab" || params["table"] != "clients_v2" {
		t.Errorf("params = %v", params)
	}
	if params["mode"] != "table" {
		t.Errorf("params.mode was dropped: %v", params)
	}
	if written["shortDesc"] != "Repris" {
		t.Errorf("shortDesc = %v", written["shortDesc"])
	}
}

// A dataset that has no table must not grow one: writing an empty setting its
// type does not have is how a definition ends up describing something else.
func TestSaveDatasetSettingsDoesNotInventFields(t *testing.T) {
	var written map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			json.NewDecoder(r.Body).Decode(&written)
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(`{"name":"fichiers","type":"Filesystem","params":{"connection":"fs_local","path":"/data/in"}}`))
	}))

	// A table is asked for on a dataset that has none — the way a stale panel or
	// a hand-written request would — and must not create one.
	err := c.SaveDatasetSettings(context.Background(), "P", "fichiers", &DatasetSettings{
		Storage: []DatasetField{
			{Key: "connection", Value: "fs_local"},
			{Key: "path", Value: "/data/out"},
			{Key: "table", Value: "inventée"},
		},
	})
	if err != nil {
		t.Fatalf("SaveDatasetSettings: %v", err)
	}
	params, _ := written["params"].(map[string]any)
	if _, ok := params["table"]; ok {
		t.Errorf("a filesystem dataset was given a table: %v", params)
	}
	if params["path"] != "/data/out" {
		t.Errorf("path = %v", params["path"])
	}
}

func TestRenameDatasetGoesThroughItsOwnAction(t *testing.T) {
	var gotPath string
	var body map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{}`))
	}))

	if err := c.RenameDataset(context.Background(), "P", "clients", "clients_v2"); err != nil {
		t.Fatalf("RenameDataset: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/projects/P/actions/renameDataset") {
		t.Errorf("path = %q", gotPath)
	}
	if body["oldName"] != "clients" || body["newName"] != "clients_v2" {
		t.Errorf("body = %v", body)
	}
	// A rename to the same name is a no-op that would still rewrite every recipe
	// referencing it, so it is refused before it leaves.
	if err := c.RenameDataset(context.Background(), "P", "clients", "clients"); err == nil {
		t.Error("renaming to the same name was accepted")
	}
}

func TestRenameRecipeGoesThroughItsOwnAction(t *testing.T) {
	var gotPath string
	var body map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{}`))
	}))

	if err := c.RenameRecipe(context.Background(), "P", "compute_clients", " prepare_clients "); err != nil {
		t.Fatalf("RenameRecipe: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/projects/P/actions/renameRecipe") {
		t.Errorf("path = %q", gotPath)
	}
	if body["oldName"] != "compute_clients" || body["newName"] != "prepare_clients" {
		t.Errorf("body = %v", body)
	}
	if err := c.RenameRecipe(context.Background(), "P", "compute_clients", "compute_clients"); err == nil {
		t.Error("renaming to the same name was accepted")
	}
	gotPath = ""
	if err := c.RenameRecipe(context.Background(), "P", "compute_clients", "préparer clients"); err == nil || gotPath != "" {
		t.Errorf("a name DSS refuses was sent: err=%v path=%q", err, gotPath)
	}
}

// A Snowflake dataset is a catalog, a schema and a table, and the panel has to
// show all three: the same form against PostgreSQL shows two, because that is
// what a PostgreSQL dataset has.
func TestSnowflakeCarriesItsCatalog(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"kpi","type":"Snowflake","params":{
		  "connection":"snowflake_prod","catalog":"ANALYTICS","schema":"DKU",
		  "table":"KPI_AGENCE","mode":"table","normalizeDoubles":true}}`))
	}))

	s, err := c.DatasetSettings(context.Background(), "P", "kpi")
	if err != nil {
		t.Fatalf("DatasetSettings: %v", err)
	}
	if got := fieldList(s.Storage); got != "connection=snowflake_prod catalog=ANALYTICS schema=DKU table=KPI_AGENCE" {
		t.Errorf("storage = %q, want connection, catalog, schema, table in that order", got)
	}
	for _, f := range s.Storage {
		if f.Label == "" {
			t.Errorf("field %q has no label to put on screen", f.Key)
		}
	}
}

func fieldList(fields []DatasetField) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, f.Key+"="+f.Value)
	}
	return strings.Join(parts, " ")
}

func TestProjectConnectionsRanksByUse(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[
		  {"name":"a","params":{"connection":"pg_dwh"}},
		  {"name":"b","params":{"connection":"pg_dwh"}},
		  {"name":"c","params":{"connection":"s3_lake"}},
		  {"name":"d","params":{}}
		]`))
	}))

	conns, err := c.ProjectConnections(context.Background(), "P")
	if err != nil {
		t.Fatalf("ProjectConnections: %v", err)
	}
	if len(conns) != 2 || conns[0] != "pg_dwh" || conns[1] != "s3_lake" {
		t.Errorf("connections = %v, want the most used first", conns)
	}
}

// A path is glued with slashes and named for what the parts are together; a
// table with dots and named "Table". An empty part is not a line.
func TestADatasetsLinesSayWhereItLives(t *testing.T) {
	s3 := &DatasetSettings{Storage: []DatasetField{
		{Key: "connection", Label: "Connexion", Value: "s3_raw"},
		{Key: "bucket", Label: "Bucket", Value: "raw"},
		{Key: "path", Label: "Chemin", Value: "sinistres/"},
		{Key: "prefix", Label: "Préfixe", Value: ""},
	}}
	got := s3.Details()
	if len(got) != 2 || got[1].Label != "Emplacement" || got[1].Value != "raw/sinistres/" {
		t.Errorf("s3 = %+v", got)
	}
	none := (&DatasetSettings{}).Details()
	if none == nil || len(none) != 0 {
		t.Errorf("a definition that says nothing has no lines, and an empty list: %+v", none)
	}
}

// A recipe's labels are written into the definition as read: every other field,
// the ones this client knows nothing of included, goes back as it came.
func TestRecipeLabelsKeepTheRestOfTheDefinition(t *testing.T) {
	rp := &RecipeAndPayload{Recipe: map[string]any{
		"type": "sql_query", "shortDesc": "avant", "tags": []any{"a"},
		"neverHeardOf": map[string]any{"x": 1.0},
	}}
	if desc, tags := rp.Labels(); desc != "avant" || len(tags) != 1 || tags[0] != "a" {
		t.Fatalf("Labels = %q %v", desc, tags)
	}
	if rp.SetLabels("avant", []string{"a"}) {
		t.Error("the same labels were reported as a change")
	}
	if !rp.SetLabels("avant", []string{"a", "b"}) {
		t.Fatal("a new tag was not a change")
	}
	if _, tags := rp.Labels(); len(tags) != 2 {
		t.Errorf("labels just set read back as %v", tags)
	}
	if !rp.SetLabels("après", nil) {
		t.Fatal("a new description was not a change")
	}
	if rp.Recipe["shortDesc"] != "après" || rp.Recipe["neverHeardOf"] == nil || rp.Recipe["type"] != "sql_query" {
		t.Errorf("definition = %v", rp.Recipe)
	}
	if tags, ok := rp.Recipe["tags"].([]string); !ok || len(tags) != 0 {
		t.Errorf("no tags must be written as an empty list, not null: %#v", rp.Recipe["tags"])
	}
}
