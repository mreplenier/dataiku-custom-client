// Command dku-demo serves the interface against a synthetic DSS, so the frontend
// can be worked on and looked at from a machine that has no access to a real
// instance — which is where most of the UI work happens.
//
// It is a development tool, not part of the product: it ships no secrets, talks
// to nothing outside the process, and the flow it serves is generated.
//
//	go run ./cmd/dku-demo        # then open the printed URL
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"dku/internal/config"
	"dku/internal/ui"
)

type node struct {
	Ref          string   `json:"ref"`
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	RecipeType   string   `json:"recipeType,omitempty"`
	DatasetType  string   `json:"datasetType,omitempty"`
	Predecessors []string `json:"predecessors"`
	Successors   []string `json:"successors"`
}

func syntheticFlow(layers, perLayer int) (string, []string) {
	rng := rand.New(rand.NewSource(11))
	recipes := []string{"python", "sql_query", "sync", "join", "prepare", "group"}
	conns := []string{"PostgreSQL", "Filesystem", "S3", "Snowflake"}
	names := []string{"clients", "contrats", "sinistres", "primes", "agences", "garanties", "quittances", "tarifs"}

	nodes := map[string]node{}
	id := func(l, i int) string { return fmt.Sprintf("l%02dn%02d", l, i) }
	prev := []string{}

	for l := 0; l < layers; l++ {
		count := perLayer
		if l%3 == 2 {
			count = perLayer - 2
		}
		cur := []string{}
		for i := 0; i < count; i++ {
			ref := id(l, i)
			nd := node{Ref: ref, Predecessors: []string{}, Successors: []string{}}
			if l%2 == 0 {
				nd.Type = "COMPUTABLE_DATASET"
				nd.DatasetType = conns[rng.Intn(len(conns))]
				nd.Name = fmt.Sprintf("%s_%02d", names[rng.Intn(len(names))], l*10+i)
			} else {
				nd.Type = "RUNNABLE_RECIPE"
				nd.RecipeType = recipes[rng.Intn(len(recipes))]
				nd.Name = fmt.Sprintf("compute_%s", names[rng.Intn(len(names))])
			}
			for _, p := range prev {
				if rng.Intn(count) == 0 {
					nd.Predecessors = append(nd.Predecessors, p)
					pn := nodes[p]
					pn.Successors = append(pn.Successors, ref)
					nodes[p] = pn
				}
			}
			if len(nd.Predecessors) == 0 && len(prev) > 0 {
				p := prev[rng.Intn(len(prev))]
				nd.Predecessors = append(nd.Predecessors, p)
				pn := nodes[p]
				pn.Successors = append(pn.Successors, ref)
				nodes[p] = pn
			}
			nodes[ref] = nd
			cur = append(cur, ref)
		}
		prev = cur
	}
	refs := make([]string, 0, len(nodes))
	for l := 0; l < layers; l++ {
		for i := 0; i < perLayer; i++ {
			if _, ok := nodes[id(l, i)]; ok {
				refs = append(refs, id(l, i))
			}
		}
	}
	payload, _ := json.Marshal(map[string]any{"nodes": nodes})
	return string(payload), refs
}

// syntheticZones groups the generated flow by layer band, which is close enough
// to how zones are used in practice: a stage of the pipeline, not a scattering.
func syntheticZones(refs []string) string {
	type item struct {
		ObjectID   string `json:"objectId"`
		ObjectType string `json:"objectType"`
	}
	type zone struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
		Items []item `json:"items"`
	}
	zones := []zone{
		{ID: "z-src", Name: "Sources", Color: "#4c8dff"},
		{ID: "z-prep", Name: "Préparation", Color: "#e5a83b"},
		{ID: "z-expo", Name: "Exposition", Color: "#46c0a0"},
	}
	for _, ref := range refs {
		var l, n int
		if _, err := fmt.Sscanf(ref, "l%02dn%02d", &l, &n); err != nil {
			continue
		}
		switch {
		case l <= 2:
			zones[0].Items = append(zones[0].Items, item{ref, "DATASET"})
		case l <= 5:
			zones[1].Items = append(zones[1].Items, item{ref, "DATASET"})
		default:
			zones[2].Items = append(zones[2].Items, item{ref, "DATASET"})
		}
	}
	payload, _ := json.Marshal(zones)
	return string(payload)
}

func main() {
	port := flag.Int("port", 7777, "port local")
	layers := flag.Int("layers", 9, "nombre de couches du flow généré")
	perLayer := flag.Int("width", 7, "objets par couche")
	flag.Parse()

	// Generated once: the flow is deterministic, and the zones are derived from
	// the refs it produced.
	flowPayload, refs := syntheticFlow(*layers, *perLayer)
	zonesPayload := syntheticZones(refs)

	dss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			fmt.Fprint(w, zonesPayload)
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			fmt.Fprint(w, flowPayload)
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			fmt.Fprint(w, `[{"projectKey":"SINISTRES","name":"Sinistres","ownerLogin":"meplenier"},
			                {"projectKey":"TARIFICATION","name":"Tarification","ownerLogin":"meplenier"},
			                {"projectKey":"RISQUE","name":"Risque","ownerLogin":"meplenier"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dss.Close()

	os.Setenv("DKU_DEV_API_KEY", "demo")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances:       []config.Instance{{Name: "dev", URL: dss.URL, Role: config.RoleDesign}},
	}
	srv, err := ui.New(cfg, nil)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	// /preset?theme=light&to=%23project%3DSINISTRES opens the app with a theme
	// already chosen. It exists so that a screenshot of either theme is one URL
	// rather than a click, and it works because it is served from the app's own
	// origin and therefore writes the app's own localStorage.
	mux.HandleFunc("/preset", func(w http.ResponseWriter, r *http.Request) {
		theme := r.URL.Query().Get("theme")
		to := r.URL.Query().Get("to")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<script>localStorage.setItem("dku.theme",%q);location.replace(%q)</script>`, theme, "/"+to)
	})
	mux.Handle("/", srv.Handler())

	ln, err := ui.Listen(*port)
	if err != nil {
		log.Fatal(err)
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Printf("Démo (DSS synthétique) : %s\n", url)
	fmt.Printf("  flow direct          : %s#project=SINISTRES\n", url)
	fmt.Println("Ctrl+C pour arrêter.")
	log.Fatal(http.Serve(ln, mux))
}
