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

func TestChangesWithoutMineNeedToKnowWhoIAm(t *testing.T) {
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
	json.Unmarshal(request(t, s, "/api/changes?project=P&days=1&others=1").Body.Bytes(), &resp)
	if resp.Me != "me" || len(resp.Objects) != 1 || resp.Objects[0].ID != "b" {
		t.Fatalf("resp = %+v", resp)
	}

	authOK = false
	s = newTestServer(t, srv.URL)
	resp = ChangesResponse{}
	json.Unmarshal(request(t, s, "/api/changes?project=P&days=1&others=1").Body.Bytes(), &resp)
	if resp.MeUnread == "" || len(resp.Objects) != 2 {
		t.Fatalf("without an identity, nothing is filtered and that is said: %+v", resp)
	}
}
