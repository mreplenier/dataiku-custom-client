package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// importingDSS answers the creation of a dataset on a table that already
// exists: DSS stores it with no schema, and the database knows the table.
func importingDSS(t *testing.T, tableReadable bool, saved *map[string]any) *httptest.Server {
	return declaringDSS(t, tableReadable, `[]`, saved)
}

// declaringDSS is the same instance with a dataset declaring what it is given.
func declaringDSS(t *testing.T, tableReadable bool, declared string, saved *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(syntheticFlow(4)))
		case r.URL.Path == "/public/api/sql/queries/" && r.Method == http.MethodPost:
			if !tableReadable {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"message":"Object does not exist or not authorized."}`))
				return
			}
			w.Write([]byte(`{"queryId":"q","schema":[{"name":"pays_id","type":"bigint"},{"name":"libelle","type":"string"}]}`))
		case r.URL.Path == "/public/api/sql/queries/q/stream":
			w.Write([]byte("pays_id\tlibelle\n1\tFrance\n"))
		case r.URL.Path == "/public/api/sql/queries/q/finish-streaming":
			w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(`{}`))
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/datasets/"):
			json.NewDecoder(r.Body).Decode(saved)
			w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			w.Write([]byte(creationDatasets))
		case strings.Contains(r.URL.Path, "/datasets/"):
			w.Write([]byte(`{"name":"ref_pays","type":"Snowflake","managed":false,
			  "params":{"connection":"snow","catalog":"AN","schema":"DKU","table":"REF_PAYS","mode":"table"},
			  "schema":{"columns":` + declared + `,"userModified":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

const importBody = `{"project":"SALES","kind":"dataset","name":"ref_pays","type":"Snowflake",
  "storage":[{"key":"connection","value":"snow"},{"key":"catalog","value":"AN"},{"key":"schema","value":"DKU"},{"key":"table","value":"REF_PAYS"}]}`

// A table imported with no recipe upstream has no schema to find anywhere in
// the project: the table itself is asked, and the dataset is born declaring it.
func TestCreatingADatasetDeclaresTheColumnsOfItsTable(t *testing.T) {
	var saved map[string]any
	s := newTestServer(t, importingDSS(t, true, &saved).URL)

	rec := post(t, s, "/api/create", importBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp CreateResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Columns != 2 || resp.SchemaNote != "" {
		t.Errorf("réponse = %+v", resp)
	}
	cols, _ := saved["schema"].(map[string]any)["columns"].([]any)
	if len(cols) != 2 || cols[0].(map[string]any)["name"] != "pays_id" {
		t.Errorf("schéma écrit = %v", saved["schema"])
	}
}

// A table that cannot be read is a dataset created without a schema, and the
// answer says so rather than failing a creation that worked.
func TestCreatingADatasetSaysWhyItHasNoSchema(t *testing.T) {
	var saved map[string]any
	s := newTestServer(t, importingDSS(t, false, &saved).URL)

	rec := post(t, s, "/api/create", importBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp CreateResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Name != "ref_pays" || resp.Columns != 0 || !strings.Contains(resp.SchemaNote, "Object does not exist") {
		t.Errorf("réponse = %+v", resp)
	}
	if saved != nil {
		t.Error("un schéma a été écrit sans avoir été lu")
	}
}

// A dataset created without a schema can be given one later, from the panel.
func TestADatasetWithoutSchemaCanReadItFromItsTableLater(t *testing.T) {
	var saved map[string]any
	s := newTestServer(t, importingDSS(t, true, &saved).URL)

	rec := post(t, s, "/api/dataset/schema", `{"project":"SALES","name":"ref_pays"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	cols, _ := saved["schema"].(map[string]any)["columns"].([]any)
	if len(cols) != 2 {
		t.Errorf("schéma écrit = %v", saved["schema"])
	}

	// And a table that cannot be read is said, with nothing written.
	saved = nil
	s = newTestServer(t, importingDSS(t, false, &saved).URL)
	rec = post(t, s, "/api/dataset/schema", `{"project":"SALES","name":"ref_pays"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Object does not exist") {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
	if saved != nil {
		t.Error("un schéma a été écrit sans avoir été lu")
	}
}

// A table that changed under its dataset: the panel is first told what would
// change, with nothing written, then writes it with the token it was given.
func TestADeclaredSchemaIsReplacedOnlyAfterItsComparison(t *testing.T) {
	var saved map[string]any
	declared := `[{"name":"pays_id","type":"bigint","comment":"clé"},{"name":"ancien","type":"string"}]`
	s := newTestServer(t, declaringDSS(t, true, declared, &saved).URL)

	rec := post(t, s, "/api/dataset/schema", `{"project":"SALES","name":"ref_pays","preview":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var preview struct {
		Identical bool
		Token     string
		Columns   []struct{ Kind, Name string }
	}
	json.Unmarshal(rec.Body.Bytes(), &preview)
	if preview.Identical || preview.Token == "" || len(preview.Columns) != 3 {
		t.Fatalf("aperçu = %s", rec.Body.String())
	}
	if saved != nil {
		t.Fatal("l'aperçu a écrit")
	}

	rec = post(t, s, "/api/dataset/schema", `{"project":"SALES","name":"ref_pays","token":"périmé"}`)
	if rec.Code != http.StatusConflict || saved != nil {
		t.Fatalf("un jeton périmé : status %d, écrit %v", rec.Code, saved)
	}

	rec = post(t, s, "/api/dataset/schema", `{"project":"SALES","name":"ref_pays","token":"`+preview.Token+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	cols, _ := saved["schema"].(map[string]any)["columns"].([]any)
	if len(cols) != 2 || cols[0].(map[string]any)["comment"] != "clé" || cols[1].(map[string]any)["name"] != "libelle" {
		t.Errorf("schéma écrit = %v", saved["schema"])
	}
}
