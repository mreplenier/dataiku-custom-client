package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

func TestAChangeLightsTheCardOfItsOwnKindOnly(t *testing.T) {
	g := &model.Graph{Nodes: []model.Node{
		{ID: "x", Kind: model.KindDataset},
		{ID: "compute_x", Kind: model.KindRecipe},
		{ID: "gone", Kind: model.KindDataset},
	}}
	c := &dss.Changes{Objects: []dss.ObjectChange{
		{Type: "DATASET", ID: "x", Kind: dss.ChangeChanged},
		{Type: "RECIPE", ID: "x", Kind: dss.ChangeChanged},
		{Type: "SCENARIO", ID: "compute_x", Kind: dss.ChangeChanged},
		{Type: "DATASET", ID: "gone", Kind: dss.ChangeDeleted},
	}}
	placeOnFlow(c, g)
	got := []string{}
	for _, o := range c.Objects {
		got = append(got, o.Ref)
	}
	if strings.Join(got, ",") != "x,,," {
		t.Fatalf("refs = %q", got)
	}
}

func TestChangesHideWhoIsAskedAndSayWhoIAm(t *testing.T) {
	now := time.Now().UnixMilli()
	authOK := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/info"):
			if !authOK {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `{"authIdentifier":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/timeline"):
			fmt.Fprintf(w, `{"items":[{"time":%d,"user":"me","action":"EDIT","objectType":"RECIPE","objectId":"a"},
			                          {"time":%d,"user":"bob","action":"EDIT","objectType":"RECIPE","objectId":"b"}]}`, now, now)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := newTestServer(t, srv.URL)
	var resp ChangesResponse
	json.Unmarshal(request(t, s, "/api/changes?project=P&days=1&hide=me").Body.Bytes(), &resp)
	if resp.Me != "me" || len(resp.Objects) != 1 || resp.Objects[0].ID != "b" || len(resp.Contributors) != 2 {
		t.Fatalf("resp = %+v", resp)
	}

	authOK = false
	s = newTestServer(t, srv.URL)
	resp = ChangesResponse{}
	json.Unmarshal(request(t, s, "/api/changes?project=P&days=1").Body.Bytes(), &resp)
	if resp.MeUnread == "" || len(resp.Objects) != 2 {
		t.Fatalf("without an identity, that is said: %+v", resp)
	}
}

// The flow is stale when others did something after the point it was read at,
// on the feed's own clock; what the person's key did is not.
func TestTheFlowIsStaleWhenOthersActedAfterTheReadingPoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/info"):
			fmt.Fprint(w, `{"authIdentifier":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/timeline"):
			fmt.Fprint(w, `{"items":[
			  {"time":3000,"user":"bob","action":"EDIT","objectType":"RECIPE","objectId":"b"},
			  {"time":2500,"user":"me","action":"EDIT","objectType":"RECIPE","objectId":"mine"},
			  {"time":2000,"user":"bob","action":"EDIT","objectType":"DATASET","objectId":"before"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := newTestServer(t, srv.URL)
	ask := func(since string) StaleResponse {
		t.Helper()
		var resp StaleResponse
		rec := request(t, s, "/api/flow/stale?project=P&since="+since)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d : %s", rec.Code, rec.Body)
		}
		json.Unmarshal(rec.Body.Bytes(), &resp)
		return resp
	}

	if got := ask("0"); got.Newest != 3000 || len(got.Objects) != 0 {
		t.Fatalf("sans point : %+v", got)
	}
	if got := ask("2000"); len(got.Objects) != 1 || got.Objects[0].ID != "b" || got.More {
		t.Fatalf("depuis 2000 : %+v", got)
	}
	if got := ask("3000"); len(got.Objects) != 0 {
		t.Fatalf("depuis le plus récent, rien : %+v", got)
	}
}
