package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dku/internal/layout"
)

func TestAThumbKeepsTheFlowAndDropsCrossEdges(t *testing.T) {
	resp := &FlowResponse{
		Width: 300.4, Height: 120.2,
		Nodes: []FlowNode{
			{ID: "a", Kind: "dataset", X: 0.4, Y: 10, W: 80, H: 30},
			{ID: "r", Kind: "recipe", X: 120, Y: 10, W: 40, H: 20},
		},
		Edges: []layout.Edge{
			{From: "a", To: "r", Points: []layout.Point{{X: 80.2, Y: 25}, {X: 120, Y: 20.6}}},
			{From: "r", To: "x", Cross: true, Points: []layout.Point{{X: 0, Y: 0}}},
		},
		Zones: []layout.ZoneBox{
			{ID: "z", Color: "#2ab1ac", W: 200, H: 100},
			{ID: "e", Empty: true},
		},
	}
	th := thumbFrom(resp)
	if th.ByZone || th.Count != 2 || len(th.Nodes) != 2 {
		t.Fatalf("got %+v", th)
	}
	if th.W != 301 || th.H != 121 || th.Nodes[0].X != 0 || th.Nodes[0].Kind != "dataset" {
		t.Fatalf("coordinates not rounded up to the box: %+v", th)
	}
	if len(th.Lines) != 1 || th.Lines[0][0] != 80 || th.Lines[0][3] != 21 {
		t.Fatalf("lines: %v", th.Lines)
	}
	if len(th.Zones) != 1 || th.Zones[0].Color != "#2ab1ac" {
		t.Fatalf("an empty zone drawn, or a colour lost: %+v", th.Zones)
	}
}

func TestAManyZonedFlowIsDrawnByZone(t *testing.T) {
	resp := &FlowResponse{Nodes: make([]FlowNode, 20)}
	for i := 0; i <= thumbByZoneZones; i++ {
		resp.Zones = append(resp.Zones, layout.ZoneBox{ID: string(rune('a' + i))})
	}
	resp.ZoneLinks = []layout.ZoneLink{{From: "a", To: "b", Points: []layout.Point{{}, {X: 1}}}}
	th := thumbFrom(resp)
	if !th.ByZone || th.Nodes != nil || len(th.Lines) != 1 || th.Count != 20 {
		t.Fatalf("got %+v", th)
	}
}

func TestAThumbIsKeptPerVersion(t *testing.T) {
	var c thumbCache
	th := &FlowThumb{Count: 3}
	c.put("dev/P", 42, th)
	if c.get("dev/P", 42) != th {
		t.Fatal("same version should hit")
	}
	if c.get("dev/P", 43) != nil {
		t.Fatal("a newer modification should miss")
	}
}

// The landing page greets the key by the name DSS shows for it as an owner,
// by its login when it owns nothing, and not at all when /auth/info is silent
// — without the listing failing in any of the three.
func TestTheProjectListingSaysWhoTheKeyIs(t *testing.T) {
	authOK := true
	owner := "me"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/info"):
			if !authOK {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `{"authIdentifier":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			fmt.Fprintf(w, `[{"projectKey":"P","name":"P","ownerLogin":%q,"ownerDisplayName":"SILVA Jessica"}]`, owner)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	read := func() (out struct {
		Projects []map[string]any `json:"projects"`
		Me       *Me              `json:"me"`
	}) {
		rec := request(t, newTestServer(t, srv.URL), "/api/projects")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if got := read(); got.Me == nil || got.Me.Name != "SILVA Jessica" || len(got.Projects) != 1 {
		t.Fatalf("got %+v", got)
	}
	owner = "bob"
	if got := read(); got.Me == nil || got.Me.Login != "me" || got.Me.Name != "" {
		t.Fatalf("a name was given to a key that owns nothing: %+v", got.Me)
	}
	authOK = false
	if got := read(); got.Me != nil || len(got.Projects) != 1 {
		t.Fatalf("got %+v", got)
	}
}
