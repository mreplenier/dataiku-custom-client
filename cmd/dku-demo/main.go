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
	"path"
	"strings"
	"sync"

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

func syntheticFlow(layers, perLayer int) (string, [][]string, map[string]string) {
	rng := rand.New(rand.NewSource(11))
	recipes := []string{"python", "sql_query", "sync", "join", "prepare", "group"}
	conns := []string{"PostgreSQL", "Filesystem", "S3", "Snowflake"}
	names := []string{"clients", "contrats", "sinistres", "primes", "agences", "garanties", "quittances", "tarifs"}

	nodes := map[string]node{}
	byLayer := make([][]string, 0, layers)
	recipeTypes := map[string]string{}
	// The ref is the object's name, as DSS spells it in a flow graph. Keeping
	// that true here is what lets the column index, which is keyed by dataset
	// name, line up with the graph.
	id := func(l, i int) string {
		if l%2 == 0 {
			return fmt.Sprintf("%s_%d%d", names[(l*7+i)%len(names)], l, i)
		}
		return fmt.Sprintf("compute_%s_%d%d", names[(l*5+i)%len(names)], l, i)
	}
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
			nd.Name = ref
			if l%2 == 0 {
				nd.Type = "COMPUTABLE_DATASET"
				nd.DatasetType = conns[rng.Intn(len(conns))]
			} else {
				nd.Type = "RUNNABLE_RECIPE"
				nd.RecipeType = recipes[rng.Intn(len(recipes))]
				recipeTypes[ref] = nd.RecipeType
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
		// Extra sources hanging off a recipe in this layer: real projects are
		// full of reference tables read once, late, by one recipe.
		if l%2 == 1 && len(cur) > 0 {
			for k := 0; k < 3; k++ {
				ref := fmt.Sprintf("ref_%s_%d%d", names[(l+k)%len(names)], l, k)
				target := cur[k%len(cur)]
				nodes[ref] = node{
					Ref: ref, Name: ref, Type: "COMPUTABLE_DATASET",
					DatasetType:  conns[(l+k)%len(conns)],
					Predecessors: []string{}, Successors: []string{target},
				}
				t := nodes[target]
				t.Predecessors = append(t.Predecessors, ref)
				nodes[target] = t
				cur = append(cur, ref)
			}
		}
		byLayer = append(byLayer, cur)
		prev = cur
	}
	payload, _ := json.Marshal(map[string]any{"nodes": nodes})
	return string(payload), byLayer, recipeTypes
}

// syntheticZones groups the generated flow by layer band, which is close enough
// to how zones are used in practice: a stage of the pipeline, not a scattering.
func syntheticZones(byLayer [][]string) string {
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
		{ID: "z-sin", Name: "Sinistres", Color: "#4c8dff"},
		{ID: "z-tar", Name: "Tarification", Color: "#e5a83b"},
		{ID: "z-ref", Name: "Référentiels", Color: "#46c0a0"},
		{ID: "z-cli", Name: "Clients", Color: "#9b7fe8"},
		{ID: "z-com", Name: "Commissions", Color: "#e86a8c"},
		{ID: "z-rep", Name: "Reporting", Color: "#46a0c0"},
	}
	// By domain, not by stage: a zone cuts across every layer, which is how they
	// are actually used and the case that makes naive bands overlap.
	for _, refs := range byLayer {
		for i, ref := range refs {
			z := i % len(zones)
			zones[z].Items = append(zones[z].Items, item{ref, "DATASET"})
		}
	}
	payload, _ := json.Marshal(zones)
	return string(payload)
}

// syntheticSchemas gives every dataset a plausible schema, with a few columns
// shared across datasets so that a column search has something to find.
func syntheticSchemas(byLayer [][]string) string {
	rng := rand.New(rand.NewSource(3))
	shared := []struct{ name, typ string }{
		{"client_id", "bigint"},
		{"contrat_id", "bigint"},
		{"date_effet", "date"},
		{"montant_prime", "double"},
	}
	extra := []struct{ name, typ string }{
		{"code_agence", "string"},
		{"libelle_garantie", "string"},
		{"taux_remise", "double"},
		{"date_maj", "date"},
		{"statut", "string"},
		{"nb_sinistres", "int"},
		{"segment", "string"},
	}
	type column struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	type dataset struct {
		Name   string `json:"name"`
		Type   string `json:"type"`
		Schema struct {
			Columns []column `json:"columns"`
		} `json:"schema"`
	}

	out := []dataset{}
	i := 0
	for l, refs := range byLayer {
		for _, ref := range refs {
			// Recipes have no schema. Sources (ref_*) do, and they are datasets
			// wherever they sit.
			if l%2 != 0 && !strings.HasPrefix(ref, "ref_") {
				continue
			}
			var d dataset
			d.Name = ref
			d.Type = "PostgreSQL"
			// Deterministic rather than random, so a column actually runs
			// through a chain of datasets and column lineage has something to
			// follow — which is the case a random schema almost never produces.
			for k, c := range shared {
				if (i+k)%4 != 3 {
					d.Schema.Columns = append(d.Schema.Columns, column{c.name, c.typ})
				}
			}
			for _, c := range extra[i%4 : 4+rng.Intn(len(extra)-4)] {
				d.Schema.Columns = append(d.Schema.Columns, column{c.name, c.typ})
			}
			out = append(out, d)
			i++
		}
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// defaultPayload is what a freshly opened recipe holds in the demo: a code
// recipe gets a script, a visual one gets the JSON settings blob that makes it
// read-only in the editor.
func defaultPayload(name, recipeType string) string {
	switch recipeType {
	case "python":
		return "# " + name + "\nimport dataiku\nfrom dataiku import pandasutils as pdu\n\n" +
			"src = dataiku.Dataset(\"clients_00\")\ndf = src.get_dataframe()\n\n" +
			"df = df[df[\"montant_prime\"] > 0]\ndf[\"segment\"] = df[\"segment\"].fillna(\"inconnu\")\n\n" +
			"out = dataiku.Dataset(\"" + name + "_out\")\nout.write_with_schema(df)\n"
	case "sql_query":
		return "SELECT client_id,\n       contrat_id,\n       SUM(montant_prime) AS prime_totale\n" +
			"FROM   contrats_01\nWHERE  date_effet >= '2026-01-01'\nGROUP  BY client_id, contrat_id\n"
	default:
		return `{"joins":[{"type":"LEFT","on":[{"column":"client_id"}]}],"virtualInputs":[{"index":0},{"index":1}]}`
	}
}

func main() {
	port := flag.Int("port", 7777, "port local")
	layers := flag.Int("layers", 9, "nombre de couches du flow généré")
	perLayer := flag.Int("width", 7, "objets par couche")
	withZones := flag.Bool("zones", true, "servir des zones de flow")
	flag.Parse()

	// Generated once: the flow is deterministic, and the zones are derived from
	// the refs it produced.
	flowPayload, byLayer, recipeTypes := syntheticFlow(*layers, *perLayer)

	// Recipe payloads live here for the life of the process, so the editor has
	// something that answers a save the way DSS would.
	var mu sync.Mutex
	payloads := map[string]string{}
	zonesPayload := "[]"
	if *withZones {
		zonesPayload = syntheticZones(byLayer)
	}
	schemasPayload := syntheticSchemas(byLayer)

	dss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/recipes/") && !strings.HasSuffix(r.URL.Path, "/recipes/"):
			name := path.Base(r.URL.Path)
			recipeType := recipeTypes[name]
			if recipeType == "" {
				recipeType = "python"
			}
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodPut {
				var in struct {
					Payload string `json:"payload"`
				}
				json.NewDecoder(r.Body).Decode(&in)
				payloads[name] = in.Payload
				fmt.Fprint(w, `{}`)
				return
			}
			if _, ok := payloads[name]; !ok {
				payloads[name] = defaultPayload(name, recipeType)
			}
			json.NewEncoder(w).Encode(map[string]any{
				"recipe":  map[string]any{"name": name, "type": recipeType, "projectKey": "SINISTRES"},
				"payload": payloads[name],
			})
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			fmt.Fprint(w, zonesPayload)
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			fmt.Fprint(w, flowPayload)
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			fmt.Fprint(w, schemasPayload)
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
