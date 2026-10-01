package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"
)

// storageDSS holds three PostgreSQL datasets — obj0000, obj0002, obj0004 of the
// synthetic flow — and records every write. Its connection listing is refused,
// as it is to some accounts on a real instance.
func storageDSS(t *testing.T, writes *[]map[string]any) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	defs := map[string]map[string]any{}
	for _, name := range []string{"obj0000", "obj0002", "obj0004"} {
		defs[name] = map[string]any{
			"name": name, "type": "PostgreSQL", "managed": false,
			// A field this client knows nothing of, which a write must carry back.
			"customFields": map[string]any{"owner": "équipe"},
			"params":       map[string]any{"connection": "pg_dev", "schema": "sandbox", "table": name},
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/public/api/connections/"):
			http.Error(w, `{"message":"forbidden"}`, http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			w.Write([]byte(syntheticFlow(6)))
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			list := []map[string]any{}
			for _, name := range []string{"obj0000", "obj0002", "obj0004"} {
				list = append(list, defs[name])
			}
			json.NewEncoder(w).Encode(list)
		case strings.Contains(r.URL.Path, "/datasets/"):
			name, _ := url.PathUnescape(path.Base(r.URL.Path))
			if r.Method == http.MethodPut {
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				*writes = append(*writes, in)
				defs[name] = in
				w.Write([]byte(`{}`))
				return
			}
			json.NewEncoder(w).Encode(defs[name])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The plan is a read: it names what changes, says what it could not check, and
// writes nothing.
func TestAStoragePlanWritesNothing(t *testing.T) {
	var writes []map[string]any
	s := newTestServer(t, storageDSS(t, &writes).URL)

	edits := url.QueryEscape(`[{"key":"connection","value":"pg_rec"}]`)
	rec := request(t, s, "/api/storage/plan?project=SALES&objects=obj0000,obj0001,obj0002&edits="+edits)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp StoragePlanResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 0 {
		t.Errorf("le plan a écrit: %v", writes)
	}
	if len(resp.Changing) != 2 || resp.Others != 1 || !resp.Editable {
		t.Errorf("plan = %+v", resp.StoragePlan)
	}
	// The instance refused its connection list, and pg_rec is used nowhere
	// here: the plan goes ahead and says what it could not check.
	if resp.InstanceConnections || len(resp.Notes) != 1 || !strings.Contains(resp.Notes[0], "non vérifié") {
		t.Errorf("notes = %v, instance=%v", resp.Notes, resp.InstanceConnections)
	}
}

// The write changes the named fields on a fresh read and carries everything
// else back, and a dataset changed since the plan is refused on its own.
func TestAStorageWriteKeepsTheRestAndRefusesWhatMoved(t *testing.T) {
	var writes []map[string]any
	s := newTestServer(t, storageDSS(t, &writes).URL)

	body := `{"project":"SALES","writes":[
	  {"name":"obj0000","fields":[{"key":"schema","from":"sandbox","to":"shared"}]},
	  {"name":"obj0002","fields":[{"key":"schema","from":"autre","to":"shared"}]}]}`
	rec := post(t, s, "/api/storage", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp StorageResultResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Done != 1 || resp.Results[0].Error != "" || !strings.Contains(resp.Results[1].Error, "modifié depuis le plan") {
		t.Errorf("results = %+v", resp.Results)
	}
	if len(writes) != 1 {
		t.Fatalf("writes = %d", len(writes))
	}
	params := writes[0]["params"].(map[string]any)
	if params["schema"] != "shared" || params["table"] != "obj0000" || writes[0]["customFields"] == nil {
		t.Errorf("written = %v", writes[0])
	}
}

// What is written is one of this project's datasets, whatever the body names.
func TestAStorageWriteRefusesWhatIsNotADataset(t *testing.T) {
	var writes []map[string]any
	s := newTestServer(t, storageDSS(t, &writes).URL)
	rec := post(t, s, "/api/storage", `{"project":"SALES","writes":[
	  {"name":"obj0001","fields":[{"key":"schema","from":"a","to":"b"}]}]}`)
	if rec.Code != http.StatusBadRequest || len(writes) != 0 {
		t.Errorf("status %d, writes %d", rec.Code, len(writes))
	}

	ro := readOnlyServer(t, storageDSS(t, &writes).URL)
	rec = post(t, ro, "/api/storage", `{"project":"SALES","writes":[
	  {"name":"obj0000","fields":[{"key":"schema","from":"sandbox","to":"b"}]}]}`)
	if rec.Code != http.StatusForbidden || len(writes) != 0 {
		t.Errorf("automation: status %d, writes %d", rec.Code, len(writes))
	}
}
