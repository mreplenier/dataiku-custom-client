package dss

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The first dataset of a project is proposed and created from a dataset of
// another project on the same connection, cleaned of what was that dataset's.
func TestTheFirstDatasetIsCopiedFromAnotherProject(t *testing.T) {
	var posted map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/public/api/projects/":
			w.Write([]byte(`[{"projectKey":"NEW"},{"projectKey":"OLD"}]`))
		case r.URL.Path == "/public/api/projects/NEW/datasets/" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&posted)
			w.Write([]byte(`{}`))
		case r.URL.Path == "/public/api/projects/NEW/datasets/":
			w.Write([]byte(`[]`))
		case r.URL.Path == "/public/api/projects/OLD/datasets/":
			w.Write([]byte(`[{"name":"clients","type":"Snowflake","managed":false,"tags":["x"],"secretField":7,
			  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"CLIENTS","mode":"table"},
			  "schema":{"columns":[{"name":"id","type":"bigint"}]}}]`))
		case strings.HasPrefix(r.URL.Path, "/public/api/projects/NEW/datasets/"):
			w.Write([]byte(`{"name":"pays","type":"Snowflake","params":{"connection":"snow"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	ctx := context.Background()
	d, err := c.DraftDataset(ctx, "NEW", "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != "Snowflake" || fieldValue(d.Storage, "connection") != "snow" || len(d.Connections) != 1 || !strings.Contains(d.Note, "OLD.clients") {
		t.Fatalf("brouillon = %+v", d)
	}
	_, err = c.CreateDataset(ctx, "NEW", NewDataset{Name: "pays", Storage: []DatasetField{
		{Key: "connection", Value: "snow"}, {Key: "schema", Value: "DKU"}, {Key: "table", Value: "PAYS"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	params, _ := posted["params"].(map[string]any)
	if posted["name"] != "pays" || posted["projectKey"] != "NEW" || params["table"] != "PAYS" || posted["secretField"] != float64(7) {
		t.Errorf("définition envoyée = %v", posted)
	}
	if _, kept := posted["tags"]; kept {
		t.Error("les tags du modèle ont été recopiés")
	}
	if cols := posted["schema"].(map[string]any)["columns"].([]any); len(cols) != 0 {
		t.Error("le schéma du modèle a été recopié")
	}
}
