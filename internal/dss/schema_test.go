package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The point of asking DSS about a recipe's output schema is to put a decision to
// someone, and a decision needs the columns rather than a count.
func TestOutputSchemaUpdatesNamesTheColumns(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/schema-update"):
			w.Write([]byte(`{
			  "totalIncompatibilities": 1,
			  "computables": [{
			    "type": "DATASET",
			    "datasetName": "portefeuille",
			    "newSchema": {"columns": [
			      {"name":"client_id","type":"bigint"},
			      {"name":"prime","type":"double"},
			      {"name":"score","type":"double"}
			    ]}
			  }]
			}`))
		default: // the dataset's own definition, for what it declares today
			w.Write([]byte(`{"name":"portefeuille","schema":{"columns":[
			  {"name":"client_id","type":"bigint"},
			  {"name":"prime","type":"int"},
			  {"name":"segment","type":"string"}
			]}}`))
		}
	}))

	updates, err := c.OutputSchemaUpdates(context.Background(), "P", "compute_portefeuille")
	if err != nil {
		t.Fatalf("OutputSchemaUpdates: %v", err)
	}
	if len(updates) != 1 {
		t.Fatalf("got %d updates, want 1", len(updates))
	}
	u := updates[0]
	if u.Object != "portefeuille" || u.Type != "DATASET" {
		t.Errorf("object = %q/%q", u.Object, u.Type)
	}
	if len(u.Added) != 1 || u.Added[0] != "score" {
		t.Errorf("added = %v, want [score]", u.Added)
	}
	if len(u.Removed) != 1 || u.Removed[0] != "segment" {
		t.Errorf("removed = %v, want [segment]", u.Removed)
	}
	if len(u.Changed) != 1 || !strings.Contains(u.Changed[0], "prime") {
		t.Errorf("changed = %v, want prime int → double", u.Changed)
	}
}

// An output DSS lists but that would not actually change is not a decision, and
// offering it as one would teach people to click through the question.
func TestOutputSchemaUpdatesDropsNoOps(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/schema-update") {
			w.Write([]byte(`{"computables":[{"type":"DATASET","datasetName":"x",
			  "newSchema":{"columns":[{"name":"a","type":"string"}]}}]}`))
			return
		}
		w.Write([]byte(`{"schema":{"columns":[{"name":"a","type":"string"}]}}`))
	}))

	updates, err := c.OutputSchemaUpdates(context.Background(), "P", "compute_x")
	if err != nil {
		t.Fatalf("OutputSchemaUpdates: %v", err)
	}
	if len(updates) != 0 {
		t.Errorf("got %d updates, want none", len(updates))
	}
}

// Applying hands DSS back the schema it gave, and says out loud whether the
// table may be dropped — a flag this client must never set on its own.
func TestApplyOutputSchemaSendsDSSsOwnSchema(t *testing.T) {
	var gotPath string
	var body map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			gotPath = r.URL.Path
			json.NewDecoder(r.Body).Decode(&body)
			w.Write([]byte(`{}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/schema-update") {
			w.Write([]byte(`{"computables":[{"type":"DATASET","datasetName":"x",
			  "newSchema":{"columns":[{"name":"a","type":"string"},{"name":"b","type":"int"}]}}]}`))
			return
		}
		w.Write([]byte(`{"schema":{"columns":[{"name":"a","type":"string"}]}}`))
	}))

	ctx := context.Background()
	updates, err := c.OutputSchemaUpdates(ctx, "P", "compute_x")
	if err != nil || len(updates) != 1 {
		t.Fatalf("OutputSchemaUpdates: %v, %d updates", err, len(updates))
	}
	if err := c.ApplyOutputSchema(ctx, "P", "compute_x", updates[0], false); err != nil {
		t.Fatalf("ApplyOutputSchema: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/recipes/compute_x/actions/updateOutputSchema") {
		t.Errorf("path = %q", gotPath)
	}
	if body["computableId"] != "x" || body["computableType"] != "DATASET" {
		t.Errorf("body names the wrong object: %v", body)
	}
	if body["dropAndRecreate"] != false {
		t.Errorf("dropAndRecreate = %v, want false — it was not asked for", body["dropAndRecreate"])
	}
	schema, _ := body["newSchema"].(map[string]any)
	columns, _ := schema["columns"].([]any)
	if len(columns) != 2 {
		t.Errorf("newSchema carries %d columns, want the 2 DSS gave", len(columns))
	}
}
