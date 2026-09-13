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
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"sync"
	"time"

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

	// What the real flow graph carries about how up to date an object is. The
	// spelling here is the one the adapter reads first; a real instance may use
	// another, which is what the probe in internal/dss is for.
	BuildState  string `json:"buildState,omitempty"`
	LastBuiltOn int64  `json:"lastBuiltOn,omitempty"`
}

// project is the synthetic DSS this demo serves: a small insurance project,
// written out the way someone would actually build one.
//
// Its shape matters far more than its size. An earlier version generated random
// layers and scattered the zones across them round-robin, which left three
// quarters of the flow's dependencies running *between* zones — a graph no real
// project has, and one no layout can draw cleanly. Here a zone is a stage of the
// work and holds its own chain of recipes; what crosses between zones is the
// handful of datasets one stage hands to the next. That is what a flow looks
// like when someone has organised it, and it is what the layout has to be
// judged against.
type project struct {
	nodes       map[string]node
	order       []string // insertion order, so the payload is stable
	zones       []zoneDef
	zoneOf      map[string]string
	recipeTypes map[string]string
	datasets    []string
}

type zoneDef struct {
	id, name, color string
}

func newProject() *project {
	return &project{
		nodes:       map[string]node{},
		zoneOf:      map[string]string{},
		recipeTypes: map[string]string{},
	}
}

func (p *project) zone(id, name, color string) string {
	p.zones = append(p.zones, zoneDef{id, name, color})
	return id
}

func (p *project) add(zone string, n node) string {
	p.nodes[n.Ref] = n
	p.order = append(p.order, n.Ref)
	p.zoneOf[n.Ref] = zone
	return n.Ref
}

func (p *project) link(from, to string) {
	f := p.nodes[from]
	f.Successors = append(f.Successors, to)
	p.nodes[from] = f
	t := p.nodes[to]
	t.Predecessors = append(t.Predecessors, from)
	p.nodes[to] = t
}

// source is a dataset nothing in the project produces: a table read from a
// connection.
func (p *project) source(zone, name, conn string) string {
	p.datasets = append(p.datasets, name)
	return p.add(zone, node{
		Ref: name, Name: name, Type: "COMPUTABLE_DATASET", DatasetType: conn,
		Predecessors: []string{}, Successors: []string{},
	})
}

// derive builds one step of a flow: the recipe that reads the given inputs and
// the dataset it writes. DSS names such a recipe compute_<output>, and keeping
// that true here is what makes the demo's names read like a real project's.
func (p *project) derive(zone, out, recipeType string, inputs ...string) string {
	return p.deriveAs(zone, out, "COMPUTABLE_DATASET", recipeType, inputs...)
}

// deriveAs is the same for a flow that writes something other than a table.
// A real project ends in saved models, evaluation stores and folders as often
// as it ends in datasets, and each is drawn differently — so a demo that only
// ever produced datasets left most of the renderer unexercised.
func (p *project) deriveAs(zone, out, objType, recipeType string, inputs ...string) string {
	recipe := "compute_" + out
	p.recipeTypes[recipe] = recipeType
	p.add(zone, node{
		Ref: recipe, Name: recipe, Type: "RUNNABLE_RECIPE", RecipeType: recipeType,
		Predecessors: []string{}, Successors: []string{},
	})
	for _, in := range inputs {
		p.link(in, recipe)
	}
	if objType == "COMPUTABLE_DATASET" {
		p.datasets = append(p.datasets, out)
	}
	p.add(zone, node{
		Ref: out, Name: out, Type: objType, DatasetType: "PostgreSQL",
		Predecessors: []string{}, Successors: []string{},
	})
	p.link(recipe, out)
	return out
}

// foreign is an object this project reads but another one owns. DSS spells such
// a reference PROJECTKEY.name, and the client draws it dashed and read-only —
// which nothing in this demo used to produce, so nothing ever checked it.
func (p *project) foreign(zone, projectKey, name string) string {
	ref := projectKey + "." + name
	return p.add(zone, node{
		Ref: ref, Name: name, Type: "COMPUTABLE_DATASET", DatasetType: "PostgreSQL",
		Predecessors: []string{}, Successors: []string{},
	})
}

// syntheticProject builds the flow. scale repeats each zone's chains, so the
// same shape can be looked at at the size of a real project without becoming a
// different kind of graph.
func syntheticProject(scale int) *project {
	p := newProject()
	collecte := p.zone("z-collecte", "Collecte", "#4c8dff")
	referentiels := p.zone("z-ref", "Référentiels", "#46c0a0")
	contrats := p.zone("z-contrats", "Contrats", "#9b7fe8")
	sinistres := p.zone("z-sinistres", "Sinistres", "#e5a83b")
	reporting := p.zone("z-reporting", "Reporting", "#e86a8c")

	conns := []string{"PostgreSQL", "S3", "Filesystem", "Snowflake"}

	for v := 0; v < scale; v++ {
		s := ""
		if scale > 1 {
			s = fmt.Sprintf("_%d", v+1)
		}
		conn := func(i int) string { return conns[(v+i)%len(conns)] }

		// Collecte: one chain per source system, raw table to clean dataset.
		clients := p.derive(collecte, "clients"+s, "prepare",
			p.source(collecte, "src_clients"+s, conn(0)))
		contratsClean := p.derive(collecte, "contrats"+s, "prepare",
			p.source(collecte, "src_contrats"+s, conn(1)))
		sinistresClean := p.derive(collecte, "sinistres"+s, "prepare",
			p.source(collecte, "src_sinistres"+s, conn(2)))
		quittances := p.derive(collecte, "quittances"+s, "sync",
			p.source(collecte, "src_quittances"+s, conn(3)))

		// Référentiels: the lookup tables every other zone joins against.
		agences := p.derive(referentiels, "agences"+s, "prepare",
			p.source(referentiels, "ref_agences"+s, "Snowflake"))
		garanties := p.derive(referentiels, "garanties"+s, "prepare",
			p.source(referentiels, "ref_garanties"+s, "Snowflake"))
		tarifs := p.derive(referentiels, "tarifs"+s, "sql_query",
			p.source(referentiels, "ref_tarifs"+s, "PostgreSQL"))

		// Contrats: the portfolio, enriched by joins and then read several ways.
		// A zone is rarely one long chain — it converges on a table everyone
		// uses and fans back out from it, which is what gives it its shape.
		contratsClients := p.derive(contrats, "contrats_clients"+s, "join", contratsClean, clients)
		contratsEnrichis := p.derive(contrats, "contrats_enrichis"+s, "join", contratsClients, agences)
		contratsParClient := p.derive(contrats, "contrats_par_client"+s, "group", contratsEnrichis)
		p.derive(contrats, "contrats_actifs"+s, "python", contratsEnrichis)
		p.derive(contrats, "contrats_par_agence"+s, "group", contratsEnrichis)

		// Sinistres: claims, scored and aggregated the same way.
		sinistresGaranties := p.derive(sinistres, "sinistres_garanties"+s, "join", sinistresClean, garanties)
		sinistresScores := p.derive(sinistres, "sinistres_scores"+s, "python", sinistresGaranties, quittances)
		sinistresParClient := p.derive(sinistres, "sinistres_par_client"+s, "group", sinistresScores)
		p.derive(sinistres, "sinistres_par_garantie"+s, "group", sinistresScores)

		// Reporting: what the business actually opens.
		portefeuille := p.derive(reporting, "portefeuille"+s, "join", contratsParClient, sinistresParClient)
		portefeuilleTarife := p.derive(reporting, "portefeuille_tarife"+s, "join", portefeuille, tarifs)
		p.derive(reporting, "kpi_agence"+s, "group", portefeuilleTarife)
		p.derive(reporting, "kpi_segment"+s, "group", portefeuilleTarife)
		p.derive(reporting, "export_bi"+s, "sql_query", portefeuilleTarife)
	}
	return p
}

// tarificationProject is the second shape a real instance holds: no zones at
// all, and a flow that is not a pipeline but a funnel.
//
// It exists because the layout was only ever judged against an organised,
// zoned project. Here everything converges — six sources into one table — and
// then runs as a single deep chain into a model. A zoned layout and an unzoned
// one take completely different paths through internal/layout, and only one of
// them was ever being looked at.
func tarificationProject() *project {
	p := newProject()
	const none = ""

	// The funnel. A pricing project starts by assembling everything it can
	// find about a policy into one table, which is the widest fan-in a flow
	// ever has and the case that pushes a layer's width the hardest.
	assiette := p.derive(none, "assiette", "join",
		p.source(none, "src_polices", "PostgreSQL"),
		p.source(none, "src_sinistres_hist", "S3"),
		p.source(none, "src_clients", "PostgreSQL"),
		p.source(none, "src_zonier", "Filesystem"),
		p.source(none, "src_meteo", "S3"),
		p.source(none, "src_concurrence", "Snowflake"),
		// And one table it does not own. Cross-project reads are how a real
		// instance actually looks, and they are read-only from here.
		p.foreign(none, "SINISTRES", "portefeuille"),
	)

	// Then the chain. Long and narrow on purpose: the opposite of the fan-in
	// above, and the case where a layout that spreads generously leaves a
	// screen of empty space either side of a single column.
	propre := p.derive(none, "assiette_nettoyee", "prepare", assiette)
	base := p.derive(none, "features_base", "python", propre)
	temporelles := p.derive(none, "features_temporelles", "window", base)
	features := p.derive(none, "features", "join", base, temporelles)
	train := p.derive(none, "train", "split", features)
	test := p.derive(none, "test", "split", features)

	modele := p.deriveAs(none, "modele_tarif", "COMPUTABLE_SAVED_MODEL", "python", train)
	scores := p.derive(none, "scores_test", "prediction_scoring", test, modele)
	p.deriveAs(none, "eval_tarif", "COMPUTABLE_MODEL_EVALUATION_STORE", "evaluation", scores, modele)
	p.deriveAs(none, "grille_tarifaire", "COMPUTABLE_FOLDER", "export", scores)
	return p
}

// risqueProject is the third shape, and the unflattering one: a project nobody
// tidied.
//
// Every demo project so far has been one someone would be pleased to show. Real
// instances are mostly not that, and the flow this client was called messy
// against was not that — so one of the three is deliberately awkward. It holds
// the things that actually break a layout: a zone an order of magnitude bigger
// than its neighbours, zones holding a single chain, islands connected to
// nothing, one table read by everything, and reads from two other projects.
func risqueProject() *project {
	p := newProject()
	ingestion := p.zone("z-ingestion", "Ingestion", "#4c8dff")
	socle := p.zone("z-socle", "Socle", "#46c0a0")
	bale := p.zone("z-bale", "Bâle III", "#9b7fe8")
	adhoc := p.zone("z-adhoc", "Ad-hoc", "#8a8f98")
	exports := p.zone("z-exports", "Exports", "#e5a83b")

	// One zone far bigger than the rest: ten source systems, each with its own
	// cleaning step and nothing else. This is what makes a rank of zones too
	// tall to sit in one column, which is the case placeZones folds.
	systems := []string{
		"core_banking", "titres", "credits", "depots", "derives",
		"collateral", "limites", "contreparties", "notations", "marches",
	}
	conns := []string{"PostgreSQL", "S3", "Snowflake", "Filesystem"}
	var propres []string
	for i, sys := range systems {
		propres = append(propres, p.derive(ingestion, sys, "prepare",
			p.source(ingestion, "raw_"+sys, conns[i%len(conns)])))
	}

	// The table everything reads. A flow almost always has one, and it is the
	// single worst case for edge crossings: one node with a dozen successors
	// spread across every zone downstream of it.
	expositions := p.derive(socle, "expositions", "join", propres...)
	nettes := p.derive(socle, "expositions_nettes", "python", expositions,
		p.foreign(socle, "SINISTRES", "portefeuille"))

	// Three small chains in a zone, where the one above has twenty objects.
	for _, kind := range []string{"rwa_credit", "rwa_marche", "rwa_operationnel"} {
		p.derive(bale, kind, "group", nettes)
	}
	p.derive(bale, "ratio_solvabilite", "python",
		p.derive(bale, "fonds_propres", "sql_query",
			p.foreign(bale, "TARIFICATION", "grille_tarifaire")))

	// Islands: chains that reach nothing and that nothing reaches. Every
	// instance accumulates them, and a layout that assumes one connected
	// component puts them somewhere absurd.
	for _, name := range []string{"etude_bale4", "reprise_2019", "test_migration", "extract_audit"} {
		p.derive(adhoc, name, "prepare", p.source(adhoc, "src_"+name, "Filesystem"))
	}

	// And a fan-out: one table read six different ways, which is the mirror of
	// the fan-in in TARIFICATION.
	for _, out := range []string{"export_acpr", "export_bce", "export_interne",
		"export_audit", "export_finance", "export_risque"} {
		p.derive(exports, out, "sql_query", nettes)
	}
	return p
}

// freshen gives every object a build state.
//
// Not at random: the point of the demo is that each state can be looked at, so
// every project is arranged to hold all of them — most of it built, something
// gone stale, something never built at all, and one failure.
//
// They are put on the leaves, and that is not a shortcut. A leaf is where
// staleness actually shows up: nothing reads it, so nothing forces it to be
// rebuilt, and it is the last thing anyone notices has stopped being true. It
// is also what makes this rule work for any project rather than for the names
// of the first one — which is what it used to be written against.
func (p *project) freshen() {
	now := time.Now().UnixMilli()
	const hour = int64(3600_000)

	leaf := 0
	i := 0
	for _, ref := range p.order {
		n := p.nodes[ref]
		// Recipes have no state of their own; what they wrote does. Objects
		// another project owns have one, but not one this project may speak to.
		if n.Type == "RUNNABLE_RECIPE" || strings.Contains(ref, ".") {
			continue
		}
		if len(n.Successors) == 0 {
			switch leaf % 4 {
			case 0:
				n.BuildState = "OUT_OF_DATE"
				n.LastBuiltOn = now - 52*hour
			case 1:
				n.BuildState = "FAILED"
				n.LastBuiltOn = now - 3*hour
			case 2:
				n.BuildState = "EMPTY"
			default:
				n.BuildState = "BUILT"
				n.LastBuiltOn = now - hour/2
			}
			leaf++
		} else {
			n.BuildState = "BUILT"
			n.LastBuiltOn = now - int64(i%9)*hour - hour/3
		}
		p.nodes[ref] = n
		i++
	}
}

// upstreamOf is everything a recursive build of these objects would have to go
// through, outputs included, in dependency order.
// stagesOf groups the datasets a build has to write into the waves it can write
// them in, by how deep each one sits in dataset-space. A recipe passes its
// inputs' depth through unchanged — it is the doing of a step, not a step — so
// two datasets fed by the same generation come out in the same wave.
func (p *project) stagesOf(refs []string) [][]string {
	depth := map[string]int{}
	var deep func(string) int
	deep = func(ref string) int {
		if d, ok := depth[ref]; ok {
			return d
		}
		depth[ref] = 0 // also the guard, should the generated flow ever cycle
		best := 0
		for _, in := range p.nodes[ref].Predecessors {
			d := deep(in)
			if p.nodes[in].Type == "COMPUTABLE_DATASET" {
				d++
			}
			if d > best {
				best = d
			}
		}
		depth[ref] = best
		return best
	}

	var stages [][]string
	for _, ref := range refs {
		d := deep(ref)
		for len(stages) <= d {
			stages = append(stages, nil)
		}
		stages[d] = append(stages[d], ref)
	}
	// A wave with nothing in it would still take its share of the job's life,
	// and the build would stall on screen for no reason.
	out := stages[:0]
	for _, stage := range stages {
		if len(stage) > 0 {
			out = append(out, stage)
		}
	}
	return out
}

func (p *project) upstreamOf(refs []string) []string {
	seen := map[string]bool{}
	var order []string
	var walk func(string)
	walk = func(ref string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		for _, in := range p.nodes[ref].Predecessors {
			walk(in)
		}
		// Recipes are what a job runs, but what it writes are the datasets.
		if p.nodes[ref].Type == "COMPUTABLE_DATASET" {
			order = append(order, ref)
		}
	}
	for _, ref := range refs {
		walk(ref)
	}
	return order
}

// built marks an object as freshly written, which is what a finished job does
// to the flow it ran over.
func (p *project) built(ref string) {
	n, ok := p.nodes[ref]
	if !ok {
		return
	}
	n.BuildState = "BUILT"
	n.LastBuiltOn = time.Now().UnixMilli()
	p.nodes[ref] = n
}

func (p *project) flowJSON() string {
	payload, _ := json.Marshal(map[string]any{"nodes": p.nodes})
	return string(payload)
}

func (p *project) zonesJSON() string {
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
	out := make([]zone, 0, len(p.zones))
	for _, z := range p.zones {
		items := []item{}
		for _, ref := range p.order {
			if p.zoneOf[ref] == z.id {
				items = append(items, item{ref, "DATASET"})
			}
		}
		out = append(out, zone{z.id, z.name, z.color, items})
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// schemasJSON gives every dataset a plausible schema, with a few columns shared
// down a chain so that a column search and a column lineage have something real
// to follow.
func (p *project) schemasJSON() string {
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

	out := make([]dataset, 0, len(p.datasets))
	for i, name := range p.datasets {
		var d dataset
		d.Name = name
		d.Type = p.nodes[name].DatasetType
		for k, c := range shared {
			// Every dataset drops one shared column, a different one each time,
			// so a column's trail through the flow has ends rather than running
			// everywhere.
			if (i+k)%5 != 4 {
				d.Schema.Columns = append(d.Schema.Columns, column{c.name, c.typ})
			}
		}
		for k := 0; k < 3+i%4; k++ {
			c := extra[(i+k)%len(extra)]
			d.Schema.Columns = append(d.Schema.Columns, column{c.name, c.typ})
		}
		out = append(out, d)
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// defaultPayload is what a freshly opened recipe holds in the demo: a code
// recipe gets a script, a visual one gets the JSON settings blob that makes it
// read-only in the editor.
//
// The SQL is deliberately not a one-liner. It is there to be looked at in the
// editor, so it carries the things colouring has to get right — line and block
// comments, a string with a doubled quote inside it, quoted identifiers,
// keywords in both cases, functions, numbers and a window clause.
func defaultPayload(name, recipeType string) string {
	if strings.Contains(recipeType, "sql") || recipeType == "hive" || recipeType == "impala" {
		return `-- ` + name + `
-- Prime totale par client sur l'exercice courant, avec le rang par agence.
/* Les contrats résiliés sont exclus : leur montant reste en base
   jusqu'à la clôture, et les compter fausserait le cumul. */
WITH contrats_actifs AS (
    SELECT  c.client_id,
            c.contrat_id,
            c.code_agence,
            c.montant_prime,
            c.date_effet
    FROM    contrats_01 AS c
    WHERE   c.statut <> 'RESILIE'
      AND   c.date_effet >= DATE '2026-01-01'
      AND   c.libelle_garantie NOT LIKE '%%l''ancien contrat%%'
)
SELECT      a."libelle" AS agence,
            ca.client_id,
            COUNT(DISTINCT ca.contrat_id)                        AS nb_contrats,
            SUM(ca.montant_prime)                                AS prime_totale,
            ROUND(AVG(ca.montant_prime), 2)                      AS prime_moyenne,
            ROW_NUMBER() OVER (PARTITION BY a."libelle"
                               ORDER BY SUM(ca.montant_prime) DESC) AS rang
FROM        contrats_actifs ca
INNER JOIN  agences_04 AS a  ON a.code_agence = ca.code_agence
LEFT JOIN   clients_00 AS cl ON cl.client_id  = ca.client_id
WHERE       COALESCE(cl.segment, 'inconnu') <> 'interne'
GROUP BY    a."libelle", ca.client_id
HAVING      SUM(ca.montant_prime) > 1000
ORDER BY    prime_totale DESC
LIMIT       500
`
	}
	switch recipeType {
	case "python":
		return "# " + name + "\nimport dataiku\nimport pandas as pd\n\n" +
			"src = dataiku.Dataset(\"clients_00\")\ndf = src.get_dataframe()\n\n" +
			"# Les primes nulles viennent des contrats en cours de saisie.\n" +
			"df = df[df[\"montant_prime\"] > 0]\n" +
			"df[\"segment\"] = df[\"segment\"].fillna(\"inconnu\")\n" +
			"df[\"prime_annuelle\"] = df[\"montant_prime\"] * 12\n\n" +
			"out = dataiku.Dataset(\"" + name + "_out\")\nout.write_with_schema(df)\n"
	default:
		return `{"joins":[{"type":"LEFT","on":[{"column":"client_id"}]}],"virtualInputs":[{"index":0},{"index":1}]}`
	}
}

// demoJob is a build the demo pretends to run.
//
// It runs activities, one per object it has to go through, finishing them over
// the job's lifetime — because a build with dependencies is a dozen steps and
// an interface that only says "running" cannot be judged against a job that is
// only ever "running".
//
// They finish a wave at a time, not one at a time. Everything in a wave depends
// only on earlier waves, so a real instance runs them together, and a demo that
// walked them one by one would have the client draw a single highlight hopping
// from card to card — a picture of this demo's shortcut rather than of a build.
type demoJob struct {
	started time.Time
	done    time.Time
	targets []string
	stages  [][]string
}

// activities is where the job has got to, as the real payload spells it.
func (j *demoJob) activities(now time.Time) map[string]any {
	span := j.done.Sub(j.started)
	out := map[string]any{}
	for i, stage := range j.stages {
		from := j.started.Add(span * time.Duration(i) / time.Duration(len(j.stages)))
		to := j.started.Add(span * time.Duration(i+1) / time.Duration(len(j.stages)))
		state := "WAITING"
		switch {
		case now.After(to):
			state = "DONE"
		case now.After(from):
			state = "RUNNING"
		}
		for _, ref := range stage {
			out[fmt.Sprintf("compute_%s_NP", ref)] = map[string]any{
				"state":         state,
				"targetDataset": ref,
			}
		}
	}
	return out
}

// projectKeyOf pulls the project out of a DSS path, which always spells it
// /projects/{KEY}/... — the listing endpoint being the one that does not.
func projectKeyOf(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		if s == "projects" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

func main() {
	port := flag.Int("port", 7777, "port local")
	scale := flag.Int("scale", 1, "répétitions des chaînes de SINISTRES, pour le voir à la taille d'un vrai projet")
	withZones := flag.Bool("zones", true, "servir des zones de flow")
	flag.Parse()

	// Three projects, generated once: the flows are deterministic, and the
	// zones are derived from the refs they produced.
	//
	// Three rather than one because they are three different shapes, and the
	// layout takes a different path through each: SINISTRES is zoned and tidy,
	// TARIFICATION has no zones and is a funnel into a model, RISQUE is the
	// untidy one — uneven zones, islands, a table everything reads. Serving the
	// same flow under three names, which is what this did, meant two thirds of
	// the picker went nowhere.
	projects := map[string]*project{
		"SINISTRES":    syntheticProject(*scale),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
	}
	for _, proj := range projects {
		proj.freshen()
	}

	// Recipe payloads live here for the life of the process, so the editor has
	// something that answers a save the way DSS would.
	var mu sync.Mutex
	payloads := map[string]string{}
	// Builds the demo has been asked for. They take a few seconds, so that the
	// interface has something to wait on.
	jobs := map[string]*demoJob{}
	jobSeq := 0
	zonesPayload := map[string]string{}
	schemasPayload := map[string]string{}
	for key, proj := range projects {
		zonesPayload[key] = "[]"
		if *withZones {
			zonesPayload[key] = proj.zonesJSON()
		}
		schemasPayload[key] = proj.schemasJSON()
	}

	dss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every DSS path but the project listing names its project, so that is
		// where the flow to answer from comes from.
		key := projectKeyOf(r.URL.Path)
		proj := projects[key]
		if proj == nil && !strings.HasSuffix(r.URL.Path, "/projects/") {
			http.NotFound(w, r)
			return
		}

		switch {
		case strings.Contains(r.URL.Path, "/recipes/") && !strings.HasSuffix(r.URL.Path, "/recipes/"):
			name := path.Base(r.URL.Path)
			recipeType := proj.recipeTypes[name]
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
				"recipe":  map[string]any{"name": name, "type": recipeType, "projectKey": key},
				"payload": payloads[name],
			})
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			fmt.Fprint(w, zonesPayload[key])
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			// Rebuilt per request rather than once: a finished job changes what
			// the states say, and a flow view that refreshed to the same answer
			// would make the whole feature impossible to look at.
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.flowJSON())
		// Jobs: started, then asked about, then finished — the shape the real
		// API has, because a build that returned its own result would let the
		// frontend be written in a way a real instance would then break.
		case strings.HasSuffix(r.URL.Path, "/jobs/") && r.Method == http.MethodPost:
			var in struct {
				Type    string `json:"type"`
				Outputs []struct {
					ID string `json:"id"`
				} `json:"outputs"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			jobSeq++
			id := fmt.Sprintf("demo_job_%d", jobSeq)
			refs := make([]string, 0, len(in.Outputs))
			for _, o := range in.Outputs {
				refs = append(refs, o.ID)
			}
			// A recursive build walks upstream, so it has more steps than it has
			// outputs. The demo makes some up, from the flow it is serving.
			//
			// Matched on the prefix, not on the substring: DSS spells "build
			// this one object and nothing else" NON_RECURSIVE_FORCED_BUILD, and
			// a Contains check finds RECURSIVE inside it. The demo then made up
			// a whole upstream for a build that has exactly one step, and every
			// picture it drew of that build was of something that never
			// happened.
			steps := refs
			if strings.HasPrefix(in.Type, "RECURSIVE") {
				steps = proj.upstreamOf(refs)
			}
			stages := proj.stagesOf(steps)
			now := time.Now()
			// Long enough that a wave spans more than one poll of the client,
			// which is what makes a build something you watch rather than a
			// sequence of states you catch between two refreshes.
			jobs[id] = &demoJob{
				started: now,
				done:    now.Add(time.Duration(2+4*len(stages)) * time.Second),
				targets: refs,
				stages:  stages,
			}
			mu.Unlock()
			fmt.Fprintf(w, `{"id":%q}`, id)
		case strings.Contains(r.URL.Path, "/jobs/"):
			id := path.Base(r.URL.Path)
			mu.Lock()
			defer mu.Unlock()
			job, ok := jobs[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			now := time.Now()
			state := "RUNNING"
			if now.After(job.done) {
				state = "DONE"
				for _, stage := range job.stages {
					for _, ref := range stage {
						proj.built(ref)
					}
				}
			}
			// Whatever a step has finished is written, not only at the end: the
			// flow should light up as the build walks through it.
			acts := job.activities(now)
			for ref, a := range acts {
				if a.(map[string]any)["state"] == "DONE" {
					proj.built(a.(map[string]any)["targetDataset"].(string))
				}
				_ = ref
			}
			json.NewEncoder(w).Encode(map[string]any{
				"baseStatus": map[string]any{"jobId": id, "state": state},
				"activities": acts,
			})
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			fmt.Fprint(w, schemasPayload[key])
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
	// TEMPORARY drive page for headless smoke tests.
	mux.HandleFunc("/drive", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<style>html,body{margin:0;height:100%%}iframe{border:0;width:100vw;height:100vh}</style>
<iframe id="app" src="/preset?theme=%s&to=%%23project%%3DSINISTRES"></iframe>
<script>
const p = new URLSearchParams(location.search);
const steps = [];
const clickNode = (w, d) => {
  const c = d.getElementById("canvas");
  for (const type of ["pointerdown", "pointerup"]) {
    c.dispatchEvent(new w.PointerEvent(type, {clientX: +p.get("x"), clientY: +p.get("y"), pointerId: 1, bubbles: true}));
  }
};
if (p.get("x") && !p.get("late")) steps.push(clickNode);
for (const sel of (p.get("clicks") || "").split("|").filter(Boolean)) {
  steps.push((w, d) => d.querySelector(sel).click());
}
if (p.get("type")) steps.push((w, d) => {
  const input = d.getElementById(p.get("into") || "search");
  input.value = p.get("type");
  input.dispatchEvent(new w.Event("input", {bubbles: true}));
});
for (const k of (p.get("keys") || "")) {
  steps.push((w, d) => d.dispatchEvent(new w.KeyboardEvent("keydown", {key: k, bubbles: true})));
}
if (p.get("x") && p.get("late")) steps.push(clickNode);
let i = 0;
const tick = () => {
  const w = document.getElementById("app").contentWindow;
  if (i < steps.length) { steps[i++](w, w.document); setTimeout(tick, 600); }
};
setTimeout(tick, 2500);
</script>`, q.Get("theme"))
	})
	mux.Handle("/", srv.Handler())

	ln, err := ui.Listen(*port)
	if err != nil {
		log.Fatal(err)
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Printf("Démo (DSS synthétique) : %s\n", url)
	fmt.Printf("  SINISTRES    zoné, rangé      : %s#project=SINISTRES\n", url)
	fmt.Printf("  TARIFICATION sans zones, ML   : %s#project=TARIFICATION\n", url)
	fmt.Printf("  RISQUE       zones inégales   : %s#project=RISQUE\n", url)
	fmt.Println("Ctrl+C pour arrêter.")
	log.Fatal(http.Serve(ln, mux))
}
