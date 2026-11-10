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
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"dku/internal/config"
	"dku/internal/ui"
	"dku/internal/window"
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
	nodes    map[string]node
	order    []string // insertion order, so the payload is stable
	zones    []zoneDef
	zoneOf   map[string]string
	datasets []string

	// What each recipe is. recipeKinds holds the step it stands for — a join, an
	// aggregate, a scoring — and recipeTypes the DSS type it is served as, which
	// for everything that can be written as a query is sql_query. The two are
	// kept apart because the kind is what the payload is written from: it is the
	// difference between a four-line copy and a hundred and fifty lines of rules.
	recipeTypes map[string]string
	recipeKinds map[string]string
	datasetIdx  map[string]int

	// edited is code that has drifted from what the recipe's kind writes: a
	// script patched on one instance and not the other.
	edited map[string]string

	// What someone has changed about a dataset from the settings panel: its
	// connection and table, its description, its tags. Kept apart from the flow
	// itself, which knows a dataset by name and by connection type and nothing
	// else.
	datasetParams map[string]map[string]any
	datasetDesc   map[string]string
	datasetTags   map[string][]string
	// The same two labels on a recipe, saved from the editor's settings view.
	recipeDesc map[string]string
	recipeTags map[string][]string
	// columnNotes are the comments on a dataset's columns, by dataset and
	// column, which DSS keeps in the schema itself.
	columnNotes map[string]map[string]string

	// What a schema update has changed. A dataset's columns are derived from
	// where it sits in the project, until someone accepts an update on it —
	// after which the demo has to keep answering with what it agreed to, or the
	// question it just answered would come straight back.
	schemaOverride map[string][]column

	// uncomputed are datasets pointed at an existing table and never read by
	// DSS: their definition declares no schema at all.
	uncomputed map[string]bool

	// tables are what the database holds for a table a dataset was pointed at
	// before DSS wrote anything for it: the columns exist there while the
	// dataset declares none, until the client reads them and declares them.
	tables map[string][]column

	// What the project runs on its own, in the order it was written: see
	// scenarios.go. They live on the project rather than in the server's own
	// maps because the two instances hold two sets of projects, and a scenario
	// switched off on the automation node must stay switched off there alone.
	scenarios     map[string]*scenario
	scenarioOrder []string

	// The project's variables, whole: see variables.go.
	variables map[string]any

	// What was done to it, by whom: see timeline.go.
	timeline []timelineEntry

	// Its repository, oldest commit first: see git.go.
	commits []*demoCommit
}

type zoneDef struct {
	id, name, color string
}

func newProject() *project {
	return &project{
		nodes:          map[string]node{},
		zoneOf:         map[string]string{},
		recipeTypes:    map[string]string{},
		recipeKinds:    map[string]string{},
		datasetIdx:     map[string]int{},
		edited:         map[string]string{},
		schemaOverride: map[string][]column{},
		uncomputed:     map[string]bool{},
		tables:         map[string][]column{},
		datasetParams:  map[string]map[string]any{},
		datasetDesc:    map[string]string{},
		datasetTags:    map[string][]string{},
		recipeDesc:     map[string]string{},
		recipeTags:     map[string][]string{},
		columnNotes:    map[string]map[string]string{},
		scenarios:      map[string]*scenario{},
		variables:      defaultVariables(),
	}
}

// describe donne à un dataset la description et les étiquettes qu'un projet
// tenu porte. Appelé après que le flow a pris sa forme, comme les scénarios :
// la clé est la référence sur laquelle le flow s'est arrêté.
func (p *project) describe(ref, desc string, tags ...string) {
	p.datasetDesc[ref] = desc
	p.datasetTags[ref] = tags
}

// comment donne leurs commentaires à des colonnes d'un dataset, par paires
// nom, texte. Une colonne que le dataset n'a pas est ignorée, comme DSS le
// ferait d'un commentaire sans colonne.
func (p *project) comment(ref string, pairs ...string) {
	notes := p.columnNotes[ref]
	if notes == nil {
		notes = map[string]string{}
		p.columnNotes[ref] = notes
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		notes[pairs[i]] = pairs[i+1]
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

// dataset records a table this project holds, in the order it was written. The
// order is what columnsOf hands each dataset its columns from, and the SQL is
// written from those same columns.
func (p *project) dataset(name string) {
	if _, ok := p.datasetIdx[name]; ok {
		return
	}
	p.datasetIdx[name] = len(p.datasets)
	p.datasets = append(p.datasets, name)
}

func (p *project) link(from, to string) {
	f := p.nodes[from]
	f.Successors = append(f.Successors, to)
	p.nodes[from] = f
	t := p.nodes[to]
	t.Predecessors = append(t.Predecessors, from)
	p.nodes[to] = t
}

// setInputs makes refs the recipe's inputs, re-linking the flow. False when an
// input is not an object of this project's flow.
func (p *project) setInputs(recipe string, refs []string) bool {
	for _, ref := range refs {
		if _, ok := p.nodes[ref]; !ok {
			return false
		}
	}
	r := p.nodes[recipe]
	if slices.Equal(r.Predecessors, refs) {
		return true
	}
	for _, old := range r.Predecessors {
		n := p.nodes[old]
		n.Successors = slices.DeleteFunc(slices.Clone(n.Successors), func(s string) bool { return s == recipe })
		p.nodes[old] = n
	}
	r.Predecessors = []string{}
	p.nodes[recipe] = r
	for _, ref := range refs {
		p.link(ref, recipe)
	}
	p.record("RECIPE", recipe, "EDIT")
	return true
}

// source is a dataset nothing in the project produces: a table read from a
// connection.
func (p *project) source(zone, name, conn string) string {
	p.dataset(name)
	return p.add(zone, node{
		Ref: name, Name: name, Type: "COMPUTABLE_DATASET", DatasetType: conn,
		Predecessors: []string{}, Successors: []string{},
	})
}

// derive builds one step of a flow: the recipe that reads the given inputs and
// the dataset it writes. DSS names such a recipe compute_<output>, and keeping
// that true here is what makes the demo's names read like a real project's.
//
// kind is what the step does — a copy, a join, an aggregate — and not a DSS
// recipe type: every kind that can be written as a query is served as a SQL
// recipe, and the kind is what says how long that query is. See sql.go.
func (p *project) derive(zone, out, kind string, inputs ...string) string {
	return p.deriveAs(zone, out, "COMPUTABLE_DATASET", kind, inputs...)
}

// deriveAs is the same for a flow that writes something other than a table.
// A real project ends in saved models, evaluation stores and folders as often
// as it ends in datasets, and each is drawn differently — so a demo that only
// ever produced datasets left most of the renderer unexercised.
func (p *project) deriveAs(zone, out, objType, kind string, inputs ...string) string {
	recipe := "compute_" + out
	recipeType := recipeTypeOf(kind)
	p.recipeTypes[recipe] = recipeType
	p.recipeKinds[recipe] = kind
	p.add(zone, node{
		Ref: recipe, Name: recipe, Type: "RUNNABLE_RECIPE", RecipeType: recipeType,
		Predecessors: []string{}, Successors: []string{},
	})
	for _, in := range inputs {
		p.link(in, recipe)
	}
	if objType == "COMPUTABLE_DATASET" {
		p.dataset(out)
	}
	// What a recipe writes lands in the warehouse, whatever its inputs were read
	// from. That is how the instances this client is used against are actually
	// laid out — a handful of source systems, one place everything computed goes
	// — and it is what makes the demo's datasets show the address a Snowflake
	// table really has: a connection, a catalog, a schema and a table.
	p.add(zone, node{
		Ref: out, Name: out, Type: objType, DatasetType: "Snowflake",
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

// linkForeign makes every borrowed object describe the one it stands for.
//
// DSS reports a cross-project reference with the object's real type, because it
// reads it from the project that holds it. This demo handed every one of them
// the same "PostgreSQL dataset", and nothing ever noticed — no view held the
// placeholder and the original at once. The instance view does, and there the
// two copies disagreed about what the object even is: a managed folder on one
// side, a dataset on the other.
//
// Only the type is copied. The build state deliberately is not: a project that
// merely reads a table is not told when it was last written, which is exactly
// why the instance view is worth having.
func linkForeign(projects map[string]*project) {
	for _, proj := range projects {
		for ref, n := range proj.nodes {
			key, name, ok := strings.Cut(ref, ".")
			owner := projects[key]
			if !ok || owner == nil {
				continue
			}
			real, held := owner.nodes[name]
			if !held {
				continue
			}
			n.Type = real.Type
			n.DatasetType = real.DatasetType
			n.RecipeType = real.RecipeType
			proj.nodes[ref] = n
		}
	}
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
		clients := p.derive(collecte, "clients"+s, "clean",
			p.source(collecte, "src_clients"+s, conn(0)))
		contratsClean := p.derive(collecte, "contrats"+s, "clean",
			p.source(collecte, "src_contrats"+s, conn(1)))
		sinistresClean := p.derive(collecte, "sinistres"+s, "clean",
			p.source(collecte, "src_sinistres"+s, conn(2)))
		quittances := p.derive(collecte, "quittances"+s, "copy",
			p.source(collecte, "src_quittances"+s, conn(3)))

		// Référentiels: the lookup tables every other zone joins against.
		agences := p.derive(referentiels, "agences"+s, "clean",
			p.source(referentiels, "ref_agences"+s, "Snowflake"))
		garanties := p.derive(referentiels, "garanties"+s, "clean",
			p.source(referentiels, "ref_garanties"+s, "Snowflake"))
		tarifs := p.derive(referentiels, "tarifs"+s, "pivot",
			p.source(referentiels, "ref_tarifs"+s, "PostgreSQL"))

		// Contrats: the portfolio, enriched by joins and then read several ways.
		// A zone is rarely one long chain — it converges on a table everyone
		// uses and fans back out from it, which is what gives it its shape.
		contratsClients := p.derive(contrats, "contrats_clients"+s, "join", contratsClean, clients)
		contratsEnrichis := p.derive(contrats, "contrats_enrichis"+s, "join", contratsClients, agences)
		contratsParClient := p.derive(contrats, "contrats_par_client"+s, "aggregate", contratsEnrichis)
		p.derive(contrats, "contrats_actifs"+s, "window", contratsEnrichis)
		p.derive(contrats, "contrats_par_agence"+s, "aggregate", contratsEnrichis)

		// Sinistres: claims, scored and aggregated the same way.
		sinistresGaranties := p.derive(sinistres, "sinistres_garanties"+s, "join", sinistresClean, garanties)
		sinistresScores := p.derive(sinistres, "sinistres_scores"+s, "score", sinistresGaranties, quittances)
		sinistresParClient := p.derive(sinistres, "sinistres_par_client"+s, "aggregate", sinistresScores)
		p.derive(sinistres, "sinistres_par_garantie"+s, "aggregate", sinistresScores)

		// Reporting: what the business actually opens.
		portefeuille := p.derive(reporting, "portefeuille"+s, "join", contratsParClient, sinistresParClient)
		portefeuilleTarife := p.derive(reporting, "portefeuille_tarife"+s, "join", portefeuille, tarifs)
		p.derive(reporting, "kpi_agence"+s, "aggregate", portefeuilleTarife)
		p.derive(reporting, "kpi_segment"+s, "aggregate", portefeuilleTarife)
		p.derive(reporting, "export_bi"+s, "report", portefeuilleTarife)

		// A referential that has moved on in its database since it was
		// imported: a column added in the middle, one dropped, one retyped.
		// Its declared schema still says what it used to be, which is what
		// reading the schema again from the table is for.
		if v == 0 {
			p.tables["ref_agences"+s] = []column{
				{"code_agence", "bigint"}, {"libelle_agence", "string"},
				{"departement", "string"}, {"region", "string"},
				{"date_ouverture", "date"},
			}
			p.comment("ref_agences"+s, "code_agence", "Code de l'agence dans le référentiel du réseau")
		}
	}

	// Documented the way a real project is: some of it carefully, some of it
	// half, most of it not at all — which is what the exported documentation
	// has to show without flattering it.
	p.describe("clients", "Un client par ligne, dédoublonné sur le numéro de personne", "socle")
	p.describe("contrats_actifs", "Contrats en cours à la date d'arrêté, avec leur historique de prime")
	p.describe("portefeuille", "Vue client : contrats et sinistres rapprochés", "reporting")
	p.describe("kpi_agence", "Indicateurs mensuels par agence, lus par le tableau de bord")
	p.comment("clients",
		"client_id", "Identifiant unique du client",
		"nom_client", "Nom de naissance, en majuscules",
		"segment", "Particulier, professionnel ou entreprise")
	p.comment("contrats_actifs",
		"contrat_id", "Identifiant du contrat",
		"date_effet", "Date de prise d'effet",
		"montant_prime", "Prime annuelle TTC, en euros",
		"rang_anteriorite", "Rang du contrat parmi ceux du client, du plus ancien au plus récent",
		"montant_prime_precedent", "Prime du contrat précédent du même client",
		"ecart_precedent", "Écart à la prime précédente",
		"montant_prime_cumule", "Cumul des primes du client jusqu'à ce contrat",
		"montant_prime_moyen_6", "Moyenne mobile sur six contrats",
		"nb_lignes_contrat", "Nombre de lignes de garantie",
		"premiere_date_effet", "Date d'effet du premier contrat du client")
	p.comment("contrats_clients",
		"contrat_id", "Identifiant du contrat",
		"client_id", "Identifiant du client souscripteur")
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
	propre := p.derive(none, "assiette_nettoyee", "clean", assiette)
	base := p.derive(none, "features_base", "score", propre)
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
	// Une zone étroite au nom long, qui est la forme qu'une vraie instance
	// donne aux siennes : trois objets et un nom de trente caractères. C'est
	// le cas que la carte de zone n'arrivait pas à titrer.
	bale := p.zone("z-bale", "INT_OPERATIONS_ENREGISTREES", "#9b7fe8")
	// Un nom de zone de la longueur qu'une vraie instance porte. Les autres
	// tiennent en un mot, et le titre replié sur deux lignes ne se vérifiait
	// donc nulle part.
	adhoc := p.zone("z-adhoc", "Études ad-hoc et reprises historiques", "#8a8f98")
	exports := p.zone("z-exports", "Exports", "#e5a83b")
	// A zone made and not yet filled, which is how every zone starts. It holds
	// nothing, so it is only seen if the flow shows empty zones.
	p.zone("z-stress", "Stress tests", "#e86a8c")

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
		propres = append(propres, p.derive(ingestion, sys, "clean",
			p.source(ingestion, "raw_"+sys, conns[i%len(conns)])))
	}

	// The table everything reads. A flow almost always has one, and it is the
	// single worst case for edge crossings: one node with a dozen successors
	// spread across every zone downstream of it.
	expositions := p.derive(socle, "expositions", "join", propres...)
	nettes := p.derive(socle, "expositions_nettes", "score", expositions,
		p.foreign(socle, "SINISTRES", "portefeuille"))

	// Three small chains in a zone, where the one above has twenty objects.
	for _, kind := range []string{"rwa_credit", "rwa_marche", "rwa_operationnel"} {
		p.derive(bale, kind, "aggregate", nettes)
	}
	p.derive(bale, "ratio_solvabilite", "score",
		p.derive(bale, "fonds_propres", "report",
			p.foreign(bale, "TARIFICATION", "grille_tarifaire")))

	// Des étiquettes et une description, que seule une instance réelle portait
	// jusqu'ici : l'inspecteur les montre maintenant, donc il faut pouvoir les
	// regarder sans instance.
	p.describe("expositions", "Expositions consolidées, toutes contreparties",
		"socle", "quotidien")
	p.describe("expositions_nettes", "Après compensation et garanties reçues",
		"socle", "bâle")
	p.describe("rwa_credit", "Actifs pondérés du risque de crédit", "bâle", "réglementaire")

	// A name of the length a real instance serves, with the columns to match.
	// Nothing reads it: it is here to be looked at, because a thirty-five
	// character name is what breaks a panel and no other object here has one.
	p.derive(adhoc, "int_core_i_gesp_i_releves_dossiers", "clean",
		p.source(adhoc, "raw_i_gesp_i_releves_dossiers", "Snowflake"))

	// Islands: chains that reach nothing and that nothing reaches. Every
	// instance accumulates them, and a layout that assumes one connected
	// component puts them somewhere absurd.
	for _, name := range []string{"etude_bale4", "reprise_2019", "test_migration", "extract_audit"} {
		p.derive(adhoc, name, "clean", p.source(adhoc, "src_"+name, "Filesystem"))
	}
	// A table someone pointed a dataset at and nothing has read since: DSS
	// never computed its schema, so its definition declares no column. The
	// table has them; the panel has to go and ask it.
	p.uncomputed[p.source(adhoc, "contreparties_import", "Snowflake")] = true

	// And a fan-out: one table read six different ways, which is the mirror of
	// the fan-in in TARIFICATION.
	for _, out := range []string{"export_acpr", "export_bce", "export_interne",
		"export_audit", "export_finance", "export_risque"} {
		p.derive(exports, out, "report", nettes)
	}
	// A Python step, which no reading of SQL gets into: what it writes shares
	// some column names with what it reads, which the column lineage links
	// as a guess, and has others nothing upstream declares — the impasse a
	// real instance's graph exports end in.
	p.derive(exports, "neo4j_relations_expositions", "python", nettes)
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

// metricsJSON est la forme qu'une vraie instance rend : une liste de métriques,
// chacune avec son identifiant, son nom lisible et sa dernière valeur — en
// chaîne, y compris les nombres. Un dataset jamais construit n'a aucune des
// métriques `reporting:`, ce qui est un cas que l'interface doit savoir dire.
func metricsJSON(n node, columns int) string {
	type value struct {
		Value    string `json:"value"`
		Computed int64  `json:"computed"`
		DataType string `json:"dataType"`
	}
	type metric struct {
		Meta struct {
			Name string `json:"name"`
		} `json:"meta"`
		Metric struct {
			ID string `json:"id"`
		} `json:"metric"`
		LastValues []value `json:"lastValues"`
	}
	var out []metric
	add := func(id, name, v string, at int64) {
		var m metric
		m.Meta.Name = name
		m.Metric.ID = id
		m.LastValues = []value{{Value: v, Computed: at, DataType: "STRING"}}
		out = append(out, m)
	}
	at := n.LastBuiltOn
	if at > 0 {
		add("reporting:BUILD_START_DATE", "Build date",
			time.UnixMilli(at).UTC().Format(time.RFC3339), at)
		// Une durée qui dépend du nom, donc stable d'une lecture à l'autre, et
		// dans le même ordre de grandeur qu'un vrai build.
		add("reporting:BUILD_DURATION", "Build duration",
			fmt.Sprint(20_000+newRNG("build:"+n.Ref).next(900_000)), at)
		add("reporting:BUILD_SUCCESS", "Built",
			fmt.Sprint(n.BuildState != "FAILED"), at)
		add("reporting:WARNING_COUNT", "Build warning count",
			fmt.Sprint(newRNG("warn:"+n.Ref).next(3)), at)
		add("records:COUNT_RECORDS", "Record count",
			fmt.Sprint(1_000+newRNG("rows:"+n.Ref).next(4_000_000)), at)
	}
	add("basic:COUNT_COLUMNS", "Column count", fmt.Sprint(columns), at)
	payload, _ := json.Marshal(map[string]any{"metrics": out})
	return string(payload)
}

func (p *project) flowJSON(withStates bool) string {
	// Untyped, as a real instance sends it: a node says COMPUTABLE_DATASET or
	// RUNNABLE_RECIPE and nothing about which recipe or which connection —
	// those come from the listings. A demo that typed its graph hid every
	// reader that forgot to ask them: the instance comparison compared no
	// recipe's code at all on a real instance, and looked fine here. A copy,
	// because the project stays what it is; only the answer changes.
	nodes := make(map[string]node, len(p.nodes))
	for ref, n := range p.nodes {
		n.RecipeType, n.DatasetType = "", ""
		if !withStates {
			// Le graphe tel qu'une instance qui ne rend pas l'état le renvoie.
			n.BuildState = ""
		}
		nodes[ref] = n
	}
	payload, _ := json.Marshal(map[string]any{"nodes": nodes})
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

// column is one field of a dataset's schema. The demo makes these up, and then
// writes its recipes' SQL from them: a query that selected a column the flow
// does not carry would make the editor and the column search disagree about the
// same project.
type column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

var (
	// sharedColumns are the keys that run between entities that really are
	// related — a contract carries its client's id, a claim carries its
	// contract's. They are listed here because the SQL generator reaches for one
	// when it needs something to join or group on, and a join on a column only
	// one side holds is not a join.
	sharedColumns = []column{
		{"client_id", "bigint"},
		{"contrat_id", "bigint"},
		{"contrepartie_id", "bigint"},
		{"code_zone", "string"},
		{"date_effet", "date"},
		{"montant_prime", "double"},
	}
)

// columnsOf is the schema the demo gives one dataset. It is derived from where
// the dataset sits in the project rather than stored, so it is the same answer
// every time it is asked — which matters, because both the schema endpoint and
// the SQL written into the recipes are read from here.
func (p *project) columnsOf(name string) []column {
	if cols, ok := p.schemaOverride[name]; ok {
		return cols
	}
	if _, ok := p.datasetIdx[name]; !ok {
		// An object another project owns, spelt PROJECTKEY.name. It has columns
		// — they are just not this project's to compute — and a query reading it
		// has to read something. Without this the SQL generator had no columns
		// for a foreign input and wrote the ones it had lying around, which is
		// how RISQUE came to read a client_id out of a tariff grid.
		if at := strings.LastIndex(name, "."); at >= 0 {
			return columnsFor(name[at+1:])
		}
		return nil
	}
	// From what the table is, not from where it sits. See vocabulary.go: a
	// derived dataset gets its schema from its recipe's SELECT instead, through
	// settleSchemas, so this only ever answers for the tables the project reads.
	return columnsFor(name)
}

// tableColumns is what a query on the dataset's table finds in the database:
// the table's own columns when the dataset was pointed at one that exists,
// otherwise what the dataset declares.
func (p *project) tableColumns(name string) []column {
	if cols, ok := p.tables[name]; ok {
		return cols
	}
	return p.columnsOf(name)
}

// datasetsJSON is the project's dataset listing, which a real instance answers
// with the complete definition of each one — not just its schema. The client
// reads the connections out of it to suggest them in the settings panel, so a
// listing trimmed to columns would leave that panel with nothing to offer.
func (p *project) datasetsJSON() string {
	out := make([]map[string]any, 0, len(p.datasets))
	for _, name := range p.datasets {
		out = append(out, p.datasetDef(name))
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// recipesJSON is the project's recipe listing. The client reads the types from
// it rather than from the flow graph, which on a real instance carries none —
// and the code search reads it to know which recipes hold code. Without it the
// demo indexed nothing and every search answered that no project was readable.
func (p *project) recipesJSON() string {
	out := make([]map[string]any, 0, len(p.recipeTypes))
	for _, ref := range p.order {
		if kind, ok := p.recipeTypes[ref]; ok {
			out = append(out, map[string]any{"name": ref, "type": kind})
		}
	}
	payload, _ := json.Marshal(out)
	return string(payload)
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

	// failRef is the step that breaks, when the build goes through an object
	// whose last build failed: its recipe is still broken, so this build
	// fails there too, and nothing after that wave runs. failAt is its wave,
	// -1 when the build goes through.
	failRef string
	failAt  int
}

// stageEnd is when wave i finishes.
func (j *demoJob) stageEnd(i int) time.Time {
	span := j.done.Sub(j.started)
	return j.started.Add(span * time.Duration(i+1) / time.Duration(len(j.stages)))
}

// failed says whether the job has failed by now.
func (j *demoJob) failed(now time.Time) bool {
	return j.failAt >= 0 && now.After(j.stageEnd(j.failAt))
}

// over says whether the job has stopped, one way or the other.
func (j *demoJob) over(now time.Time) bool {
	return now.After(j.done) || j.failed(now)
}

// log is the job's log, or one step's, in the shape a real one has: a line per
// event with its level in brackets, and for the step that broke the exception
// and the head of its stack. No error message is put in the job payload
// itself — the log is the published way to read one, and the client must
// manage with it alone.
func (j *demoJob) log(now time.Time, activity string) string {
	var b strings.Builder
	states := j.stepStates(now)
	for i, stage := range j.stages {
		if now.Before(j.started.Add(j.done.Sub(j.started) * time.Duration(i) / time.Duration(len(j.stages)))) {
			break
		}
		for _, ref := range stage {
			id := fmt.Sprintf("compute_%s_NP", ref)
			if activity != "" && activity != id {
				continue
			}
			at := j.stageEnd(i).Format("2006/01/02-15:04:05.000")
			fmt.Fprintf(&b, "[%s] [INFO] [dku.flow.activity] - Running activity %s\n", at, id)
			fmt.Fprintf(&b, "[%s] [INFO] [dku.sql.snowflake] - Executing query on connection snowflake_prod\n", at)
			switch states[ref] {
			case "FAILED":
				fmt.Fprintf(&b, "[%s] [ERROR] [dku.flow.activity] - Activity %s failed\n", at, id)
				b.WriteString("com.dataiku.dip.exceptions.DKUSQLException: SQL compilation error: error line 4 at position 9\n")
				b.WriteString("invalid identifier 'MONTANT_TTC'\n")
				b.WriteString("\tat com.dataiku.dip.sql.SQLExecutor.execute(SQLExecutor.java:212)\n")
				b.WriteString("\tat com.dataiku.dip.recipes.sql.SQLQueryRecipeRunner.run(SQLQueryRecipeRunner.java:88)\n")
				fmt.Fprintf(&b, "[%s] [INFO] [dku.flow.activity] - Activity %s finished in state FAILED\n", at, id)
			case "DONE":
				fmt.Fprintf(&b, "[%s] [INFO] [dku.flow.activity] - Activity %s finished in state DONE\n", at, id)
			}
		}
	}
	return b.String()
}

// activities is where the job has got to, in the shape a real instance answers
// with: under `globalState`, and each step naming what it writes as a reference
// object rather than as a bare name.
//
// Deliberately not the flat shape with a plain `targetDataset`, which is what
// this demo used to send — that is the shape the *history* endpoint uses, and it
// is still served there. A demo that spells a payload more simply than DSS does
// is the thing that hides the bug: the client read the easy shape, the real
// instance sent this one, and a recursive build came back as a progress bar at
// zero with nothing under it.
func (j *demoJob) activities(now time.Time, projectKey string) map[string]any {
	out := map[string]any{}
	for ref, state := range j.stepStates(now) {
		out[fmt.Sprintf("compute_%s_NP", ref)] = map[string]any{
			"state": state,
			"def": map[string]any{
				// Prefixed with the project's own key, which is how a real
				// instance spells it here — and which the flow graph does not
				// do, so the two names have to be reconciled against the flow
				// before a step can be put on a card. A demo that spelled both
				// sides the same way would never exercise that.
				"targets": []any{map[string]any{
					"projectKey": projectKey,
					"type":       "DATASET",
					"id":         projectKey + "." + ref,
				}},
			},
		}
	}
	return out
}

// stepStates is what each object of the build is up to, by name.
func (j *demoJob) stepStates(now time.Time) map[string]string {
	span := j.done.Sub(j.started)
	out := map[string]string{}
	for i, stage := range j.stages {
		from := j.started.Add(span * time.Duration(i) / time.Duration(len(j.stages)))
		to := j.stageEnd(i)
		state := "WAITING"
		switch {
		case j.failAt >= 0 && i > j.failAt:
			// Never reached: the wave before it broke.
		case now.After(to):
			state = "DONE"
		case now.After(from):
			state = "RUNNING"
		}
		for _, ref := range stage {
			if state == "DONE" && ref == j.failRef {
				out[ref] = "FAILED"
				continue
			}
			out[ref] = state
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

// newDSS serves one synthetic DSS instance over the given projects.
//
// A function rather than a block of main so the demo can run two of them: the
// flow comparison is between instances, and a feature that needs two instances
// cannot be looked at on a demo that only has one. Each server owns its own
// payloads and its own jobs — they are two machines, and sharing either would
// make one instance's saves show up on the other.
// locked is a project the API key may list but not read, which is the ordinary
// state of a real instance: a design node holds projects a given key has no
// READ on. Nothing but the instance view depends on it, and the instance view
// depends on it entirely — it is the one thing that view can get wrong, by
// looking complete while a project is missing from it.
// instanceVars are the instance's own variables, served to an admin key; nil
// answers 403, which is what most keys get on a real instance.
func newDSS(projects map[string]*project, withZones bool, locked string, withStates bool, instanceVars map[string]any) *httptest.Server {
	var mu sync.Mutex
	payloads := map[string]string{}
	// Builds the demo has been asked for. They take a few seconds, so that the
	// interface has something to wait on.
	jobs := map[string]*demoJob{}
	jobSeq := 0
	// The deployed instance's tables have drifted from the design one's: a
	// few rows missing, a few amounts changed — what a comparison of two
	// instances' data is for.
	drift := instanceVars["env"] == "prod"
	queries := &queryAPI{projects: projects, queries: map[string]*demoQuery{}, drift: drift}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The query API names its project in the body, not in the path.
		if strings.HasPrefix(r.URL.Path, "/public/api/sql/queries/") {
			queries.serve(w, r)
			return
		}
		// A colleague saves something, for the page to find out about. Not a DSS
		// route: it is how a demo is made to show activity it did not start.
		if r.URL.Path == "/colleague" {
			q := r.URL.Query()
			mu.Lock()
			defer mu.Unlock()
			proj := projects[q.Get("project")]
			if proj == nil {
				http.NotFound(w, r)
				return
			}
			proj.timeline = append(proj.timeline, timelineEntry{
				Time: time.Now().UnixMilli(), User: "u01385", Action: "EDIT",
				ObjectType: strings.ToUpper(q.Get("type")), ObjectID: q.Get("id"), ProjectKey: q.Get("project"),
			})
			// A recipe the colleague saved has their code in it, not only a line in
			// the feed: the editor's save is what finds the difference.
			if code := q.Get("payload"); code != "" && strings.EqualFold(q.Get("type"), "recipe") {
				payloads[q.Get("id")] = code
			}
			fmt.Fprintln(w, "ok")
			return
		}
		// Who the key is, which names no project either.
		if r.URL.Path == "/public/api/auth/info" {
			fmt.Fprintf(w, `{"authIdentifier":%q}`, demoUser)
			return
		}
		// The instance's connections of one type, which names no project
		// either. Not an administrator's endpoint, so it is answered to all.
		if r.URL.Path == "/public/api/connections/get-names" {
			names := instanceConnections[r.URL.Query().Get("type")]
			if names == nil {
				names = []string{}
			}
			json.NewEncoder(w).Encode(names)
			return
		}
		// The instance's own variables, which name no project either.
		if r.URL.Path == "/public/api/admin/variables/" {
			if instanceVars == nil {
				http.Error(w, `{"message":"Action forbidden, you are not admin"}`, http.StatusForbidden)
				return
			}
			json.NewEncoder(w).Encode(instanceVars)
			return
		}
		// Every DSS path but the project listing names its project, so that is
		// where the flow to answer from comes from.
		key := projectKeyOf(r.URL.Path)
		proj := projects[key]
		if proj == nil && !strings.HasSuffix(r.URL.Path, "/projects/") {
			http.NotFound(w, r)
			return
		}
		// A locked project is listed and refused, the way DSS refuses a project
		// the key has no READ on — 403, not 404, because the two mean different
		// things to whoever is reading the answer.
		if locked != "" && key == locked {
			http.Error(w, `{"message":"You do not have permission to read this project"}`, http.StatusForbidden)
			return
		}

		switch {
		case strings.HasSuffix(r.URL.Path, "/variables/"):
			mu.Lock()
			defer mu.Unlock()
			proj.serveVariables(w, r)
		case strings.Contains(r.URL.Path, "/git/actions/"):
			mu.Lock()
			defer mu.Unlock()
			proj.serveGit(key, w, r)
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			// Every demo save is a commit, so the repository is never ahead of DSS.
			fmt.Fprint(w, `{"currentBranch":"master","clean":true,"hasUncommittedChanges":false}`)
		case strings.HasSuffix(r.URL.Path, "/timeline"):
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.timelineJSON(r))
		// Asked after every save, and answered before the recipe route below
		// sees it: the path names a recipe, and path.Base would read the action
		// as the recipe's name.
		case strings.HasSuffix(r.URL.Path, "/schema-update"):
			name := path.Base(strings.TrimSuffix(r.URL.Path, "/schema-update"))
			mu.Lock()
			defer mu.Unlock()
			body, ok := payloads[name]
			if !ok {
				body = proj.payload(name)
			}
			fmt.Fprint(w, proj.schemaUpdateJSON(name, body))
		case strings.HasSuffix(r.URL.Path, "/actions/updateOutputSchema"):
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			defer mu.Unlock()
			proj.applySchemaUpdate(in)
			proj.record("RECIPE", path.Base(strings.TrimSuffix(r.URL.Path, "/actions/updateOutputSchema")), "EDIT")
			fmt.Fprint(w, `{}`)
		// Deleting. Before the read routes below, which match the same paths and
		// would answer a DELETE with the object it was asked to remove.
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/recipes/"):
			mu.Lock()
			defer mu.Unlock()
			name := path.Base(r.URL.Path)
			if !proj.removeObject(name) {
				http.NotFound(w, r)
				return
			}
			delete(payloads, name)
			proj.record("RECIPE", name, "DELETE")
			fmt.Fprint(w, `{}`)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/datasets/"):
			mu.Lock()
			defer mu.Unlock()
			name := path.Base(r.URL.Path)
			if !proj.removeObject(name) {
				http.NotFound(w, r)
				return
			}
			// dropData is read and ignored on purpose: there is no table behind
			// this demo to drop. What matters here is that the client sends it
			// only where it is allowed to, and that is checked in its own tests.
			_ = r.URL.Query().Get("dropData")
			proj.record("DATASET", name, "DELETE")
			fmt.Fprint(w, `{}`)
		// Moving an object into a zone. The path carries the zone, the body the
		// object, in the spelling the zone listing answers with.
		case strings.HasSuffix(r.URL.Path, "/items") && strings.Contains(r.URL.Path, "/flow/zones/"):
			var in struct {
				ObjectID string `json:"objectId"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			zone := path.Base(strings.TrimSuffix(r.URL.Path, "/items"))
			mu.Lock()
			defer mu.Unlock()
			if !proj.moveToZone(in.ObjectID, zone) {
				http.Error(w, `{"message":"déplacement impossible"}`, http.StatusBadRequest)
				return
			}
			if n, ok := proj.nodes[in.ObjectID]; ok {
				objType := "DATASET"
				if n.Type == "RUNNABLE_RECIPE" {
					objType = "RECIPE"
				}
				proj.record(objType, in.ObjectID, "EDIT")
			}
			fmt.Fprint(w, `{}`)
		// One zone, read, saved or deleted. A save must carry back what the read
		// returned — the id included — or it is refused, as a body built from a
		// name and a colour alone would be the kind of write that loses fields.
		case strings.Contains(r.URL.Path, "/flow/zones/") && !strings.HasSuffix(r.URL.Path, "/"):
			id := path.Base(r.URL.Path)
			mu.Lock()
			defer mu.Unlock()
			switch r.Method {
			case http.MethodDelete:
				if !proj.deleteZone(id) {
					http.Error(w, `{"message":"zone inconnue"}`, http.StatusNotFound)
					return
				}
				fmt.Fprint(w, `{}`)
			case http.MethodPut:
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				if in["id"] != id || in["position"] == nil {
					http.Error(w, `{"message":"zone incomplète"}`, http.StatusBadRequest)
					return
				}
				name, _ := in["name"].(string)
				color, _ := in["color"].(string)
				if !proj.editZone(id, name, color) {
					http.Error(w, `{"message":"zone inconnue"}`, http.StatusNotFound)
					return
				}
				fmt.Fprint(w, `{}`)
			default:
				z, ok := proj.zoneByID(id)
				if !ok {
					http.Error(w, `{"message":"zone inconnue"}`, http.StatusNotFound)
					return
				}
				// position is carried, not read: the field a save built from a
				// struct of two would drop.
				json.NewEncoder(w).Encode(map[string]any{
					"id": z.id, "name": z.name, "color": z.color,
					"position": map[string]any{"x": 0, "y": 0},
				})
			}
		case strings.HasSuffix(r.URL.Path, "/flow/zones/") && r.Method == http.MethodPost:
			var in struct {
				Name  string `json:"name"`
				Color string `json:"color"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			// What a real instance answers to a zone without a colour, word for
			// word: the demo refusing it too is what keeps the client sending one.
			if in.Color == "" {
				http.Error(w, `{"message":"Required field 'color' is missing."}`, http.StatusBadRequest)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			id, name, ok := proj.createZone(in.Name, in.Color)
			if !ok {
				http.Error(w, `{"message":"zone impossible à créer"}`, http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"id":%q,"name":%q,"color":%q}`, id, name, in.Color)
		// Creating a recipe. Before the single-recipe case below, which would
		// otherwise read the trailing slash as a recipe named "recipes".
		case strings.HasSuffix(r.URL.Path, "/recipes/") && r.Method == http.MethodPost:
			var in struct {
				Prototype map[string]any `json:"recipePrototype"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			defer mu.Unlock()
			name, ok := proj.createRecipe(in.Prototype)
			if !ok {
				http.Error(w, `{"message":"recipe impossible à créer ici"}`, http.StatusBadRequest)
				return
			}
			// Created with no code. The client writes it in the save that
			// follows, and until then the editor should show what a new recipe
			// really holds, which is nothing.
			payloads[name] = ""
			proj.record("RECIPE", name, "CREATE")
			fmt.Fprintf(w, `{"name":%q}`, name)
		case strings.HasSuffix(r.URL.Path, "/recipes/"):
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.recipesJSON())
		case strings.Contains(r.URL.Path, "/recipes/") && !strings.HasSuffix(r.URL.Path, "/recipes/"):
			name := path.Base(r.URL.Path)
			recipeType := proj.recipeTypes[name]
			if recipeType == "" {
				recipeType = "sql_query"
			}
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodPut {
				var in struct {
					Recipe  map[string]any `json:"recipe"`
					Payload string         `json:"payload"`
				}
				json.NewDecoder(r.Body).Decode(&in)
				before, ok := payloads[name]
				if !ok {
					before = proj.payload(name)
				}
				// The inputs are part of the definition a save sends back, and
				// a changed list re-links the flow, as DSS does. An input the
				// project does not hold is refused the way DSS refuses it.
				if in.Recipe != nil {
					if !proj.setInputs(name, refsOf(in.Recipe["inputs"])) {
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, `{"message":"Dataset not found in project","errorType":"com.dataiku.dip.exceptions.UnknownObjectException"}`)
						return
					}
				}
				// The labels, when the definition carries them: a settings save
				// sends DSS's own code back with them, and changes nothing else.
				if in.Recipe != nil {
					desc, _ := in.Recipe["shortDesc"].(string)
					tags := stringList(in.Recipe["tags"])
					if desc != proj.recipeDesc[name] || strings.Join(tags, ",") != strings.Join(proj.recipeTags[name], ",") {
						was := proj.recipeLabelsJSON(name)
						proj.recipeDesc[name], proj.recipeTags[name] = desc, tags
						proj.record("RECIPE", name, "EDIT")
						proj.commitFile(demoUser, time.Now(), "Saved recipe: "+key+"."+name, "recipes/"+name+".json", was, proj.recipeLabelsJSON(name))
					}
				}
				if before == in.Payload {
					fmt.Fprint(w, `{}`)
					return
				}
				payloads[name] = in.Payload
				proj.record("RECIPE", name, "EDIT")
				ext := "sql"
				if recipeType != "sql_query" {
					ext = "py"
				}
				proj.commitFile(demoUser, time.Now(), "Saved recipe: "+key+"."+name, "recipes/"+name+"."+ext, before, in.Payload)
				fmt.Fprint(w, `{}`)
				return
			}
			if _, ok := payloads[name]; !ok {
				payloads[name] = proj.payload(name)
			}
			// Its inputs and outputs by role, the way DSS writes them: the
			// query runner finds the connection a recipe runs on from there.
			n := proj.nodes[name]
			json.NewEncoder(w).Encode(map[string]any{
				"recipe": map[string]any{
					"name": name, "type": recipeType, "projectKey": key,
					"shortDesc": proj.recipeDesc[name], "tags": nonNil(proj.recipeTags[name]),
					"inputs":  roleOf(n.Predecessors),
					"outputs": roleOf(n.Successors),
				},
				"payload": payloads[name],
			})
		case strings.HasSuffix(r.URL.Path, "/flow/zones/"):
			// Rebuilt per request for the same reason the graph is: a rename
			// moves an object, and a zone listing answered from start-up would
			// put it back where it no longer is.
			if !withZones {
				fmt.Fprint(w, "[]")
				return
			}
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.zonesJSON())
		case strings.HasSuffix(r.URL.Path, "/flow/graph/"):
			// Rebuilt per request rather than once: a finished job changes what
			// the states say, and a flow view that refreshed to the same answer
			// would make the whole feature impossible to look at.
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.flowJSON(withStates))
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
			job := &demoJob{
				started: now,
				done:    now.Add(time.Duration(2+4*len(stages)) * time.Second),
				targets: refs,
				stages:  stages,
				failAt:  -1,
			}
			for i, stage := range stages {
				for _, ref := range stage {
					if proj.nodes[ref].BuildState == "FAILED" && job.failAt < 0 {
						job.failRef, job.failAt = ref, i
					}
				}
			}
			jobs[id] = job
			mu.Unlock()
			fmt.Fprintf(w, `{"id":%q}`, id)
		// The job listing, and the past builds behind it. A history this window
		// can read is what the durations view is drawn from, and a demo whose
		// jobs only live while you watch them would show it an empty panel.
		case strings.HasSuffix(r.URL.Path, "/jobs/"):
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.jobsJSON(time.Now()))
		case strings.Contains(r.URL.Path, "/jobs/history_"):
			id := path.Base(strings.TrimSuffix(r.URL.Path, "/"))
			mu.Lock()
			defer mu.Unlock()
			body, ok := proj.historyJSON(id, time.Now())
			if !ok {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, body)
		// The log, as text. Before the job itself, which would read "log" as
		// the job's id.
		case strings.HasSuffix(r.URL.Path, "/log/") && strings.Contains(r.URL.Path, "/jobs/"):
			id := path.Base(strings.TrimSuffix(r.URL.Path, "/log/"))
			mu.Lock()
			defer mu.Unlock()
			job, ok := jobs[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprint(w, job.log(time.Now(), r.URL.Query().Get("activity")))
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
			switch {
			case job.failed(now):
				state = "FAILED"
			case now.After(job.done):
				state = "DONE"
				for _, stage := range job.stages {
					for _, ref := range stage {
						proj.built(ref)
					}
				}
			}
			// Whatever a step has finished is written, not only at the end: the
			// flow should light up as the build walks through it.
			for ref, st := range job.stepStates(now) {
				if st == "DONE" {
					proj.built(ref)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{
				"baseStatus":  map[string]any{"jobId": id, "state": state},
				"globalState": map[string]any{"activities": job.activities(now, key)},
			})
		// Scenarios. Answered from the project itself, so that a save changes
		// what the next read returns for the life of the process — the same rule
		// the recipe editor is held to.
		//
		// The three specific paths come first, and the one that matches any
		// scenario last: it reads the id with path.Base, which on
		// .../scenarios/X/payload would read the action as the scenario.
		case strings.HasSuffix(r.URL.Path, "/get-last-runs/") && strings.Contains(r.URL.Path, "/scenarios/"):
			id := path.Base(strings.TrimSuffix(r.URL.Path, "/get-last-runs/"))
			mu.Lock()
			defer mu.Unlock()
			if proj.scenarios[id] == nil {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, proj.scenarioRunsJSON(key, id, time.Now()))
		case strings.HasSuffix(r.URL.Path, "/payload") && strings.Contains(r.URL.Path, "/scenarios/"):
			id := path.Base(strings.TrimSuffix(r.URL.Path, "/payload"))
			mu.Lock()
			defer mu.Unlock()
			s := proj.scenarios[id]
			// A step-based scenario has no script and no payload endpoint, here
			// as on a real instance — which is what the client's "the payload
			// could not be read" case has to be told apart from.
			if s == nil || !s.servesPayload() {
				http.NotFound(w, r)
				return
			}
			// {"script": …} both ways, the shape DSS's Python client reads and
			// writes. A bare string is refused rather than stored: a client that
			// writes back a shape it did not read has to fail here too.
			if r.Method == http.MethodPut {
				var in struct {
					Script *string `json:"script"`
				}
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Script == nil {
					http.Error(w, `{"message":"payload attendu : {\"script\": …}"}`, http.StatusBadRequest)
					return
				}
				before := s.payload
				s.payload = *in.Script
				proj.commitFile(demoUser, time.Now(), savedScenario(key, id), "scenarios/"+id+".py", before, s.payload)
				fmt.Fprint(w, `{}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"script": s.payload})
		case strings.HasSuffix(r.URL.Path, "/scenarios/"):
			mu.Lock()
			defer mu.Unlock()
			// Creating, which DSS does by posting a whole definition to the
			// collection. The demo keeps it exactly as it arrives, for the same
			// reason a save does: the client's claim is that it posts a copy of
			// a definition this instance already accepted, and a demo that
			// rebuilt it from the fields it knows could not show that failing.
			if r.Method == http.MethodPost {
				var in map[string]any
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
					http.Error(w, `{"message":"definition illisible"}`, http.StatusBadRequest)
					return
				}
				id, _ := in["id"].(string)
				if id == "" {
					http.Error(w, `{"message":"id manquant"}`, http.StatusBadRequest)
					return
				}
				if proj.scenarios[id] != nil {
					http.Error(w, `{"message":"a scenario with this id already exists"}`, http.StatusConflict)
					return
				}
				proj.addScenario(&scenario{settings: in})
				proj.record("SCENARIO", id, "CREATE")
				fmt.Fprintf(w, `{"id":%q}`, id)
				return
			}
			fmt.Fprint(w, proj.scenariosJSON())
		case strings.Contains(r.URL.Path, "/scenarios/"):
			id := path.Base(r.URL.Path)
			mu.Lock()
			defer mu.Unlock()
			s := proj.scenarios[id]
			if s == nil {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodPut {
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				// Kept whole, not merged into anything: the client's contract is
				// that it sends back what it was given with the changed fields
				// replaced, and a demo that rebuilt the settings from the fields
				// it knows would hide the exact loss that rule exists to prevent.
				before := scenarioFile(s.settings)
				s.settings = in
				proj.record("SCENARIO", id, "EDIT")
				proj.commitFile(demoUser, time.Now(), savedScenario(key, id), "scenarios/"+id+".json", before, scenarioFile(in))
				fmt.Fprint(w, `{}`)
				return
			}
			json.NewEncoder(w).Encode(s.settings)
		case strings.HasSuffix(r.URL.Path, "/datasets/") && r.Method == http.MethodPost:
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			defer mu.Unlock()
			name, ok := proj.createDataset(in, "")
			if !ok {
				http.Error(w, `{"message":"dataset impossible à créer ici"}`, http.StatusBadRequest)
				return
			}
			proj.record("DATASET", name, "CREATE")
			fmt.Fprintf(w, `{"name":%q}`, name)
		case strings.HasSuffix(r.URL.Path, "/datasets/"):
			// Rebuilt per request, because accepting a schema update changes it.
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprint(w, proj.datasetsJSON())
		case strings.HasSuffix(r.URL.Path, "/actions/renameDataset"):
			var in struct {
				OldName string `json:"oldName"`
				NewName string `json:"newName"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			defer mu.Unlock()
			if !proj.renameDataset(in.OldName, in.NewName) {
				http.Error(w, `{"message":"renommage impossible"}`, http.StatusBadRequest)
				return
			}
			proj.record("DATASET", in.NewName, "RENAME")
			fmt.Fprint(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/actions/renameRecipe"):
			var in struct {
				OldName string `json:"oldName"`
				NewName string `json:"newName"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			defer mu.Unlock()
			code, ok := payloads[in.OldName]
			if !ok {
				code = proj.payload(in.OldName)
			}
			if !proj.renameRecipe(in.OldName, in.NewName) {
				http.Error(w, `{"message":"renommage impossible"}`, http.StatusBadRequest)
				return
			}
			delete(payloads, in.OldName)
			payloads[in.NewName] = code
			proj.record("RECIPE", in.NewName, "RENAME")
			// One commit touching both files with the code unchanged: git's
			// rename at full similarity, whose diff is empty, under the message
			// DSS writes and the client follows.
			ext := "sql"
			if t := proj.recipeTypes[in.NewName]; t != "" && t != "sql_query" {
				ext = "py"
			}
			c := proj.commitFile(demoUser, time.Now(), "Renamed recipe "+in.OldName+" to "+in.NewName,
				"recipes/"+in.NewName+"."+ext, code, code)
			c.files["recipes/"+in.OldName+"."+ext] = [2]string{code, code}
			fmt.Fprint(w, `{}`)
		// A dataset's rows, streamed: the preview reads the first ones and hangs up.
		case strings.HasSuffix(r.URL.Path, "/data/") && strings.Contains(r.URL.Path, "/datasets/"):
			name := path.Base(strings.TrimSuffix(r.URL.Path, "/data/"))
			mu.Lock()
			cols := proj.columnsOf(name)
			_, ok := proj.nodes[name]
			// No schema, nothing for DSS to read the rows through.
			if proj.uncomputed[name] {
				cols = nil
			}
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			rows, header, msg := dataEndpoint(cols, r.URL.Query(), key+"."+name, drift)
			if msg != "" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"message": msg, "errorType": "com.dataiku.dip.exceptions.FormulaException"})
				return
			}
			w.Header().Set("Content-Type", "text/tab-separated-values")
			writeRows(w, header, rows)
		// Les dernières valeurs mesurées d'un dataset. La partition est le
		// dernier segment, et « NP » est le nom d'un dataset non partitionné —
		// c'est pour ça que les quatre premières orthographes essayées contre
		// une vraie instance répondaient 404.
		case strings.Contains(r.URL.Path, "/metrics/last/"):
			// .../datasets/<nom>/metrics/last/<partition> : trois remontées.
			name := path.Base(path.Dir(path.Dir(path.Dir(r.URL.Path))))
			mu.Lock()
			defer mu.Unlock()
			n, ok := proj.nodes[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, metricsJSON(n, len(proj.columnsOf(name))))
		case strings.Contains(r.URL.Path, "/datasets/"):
			// One dataset's definition: read to fill the settings panel, written
			// back from it. The client reads it on a schema update too, which it
			// cannot do against the listing.
			name := path.Base(r.URL.Path)
			mu.Lock()
			defer mu.Unlock()
			if _, ok := proj.nodes[name]; !ok {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodPut {
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				proj.saveDatasetDef(name, in)
				proj.record("DATASET", name, "EDIT")
				fmt.Fprint(w, `{}`)
				return
			}
			json.NewEncoder(w).Encode(proj.datasetDef(name))
		case strings.HasSuffix(r.URL.Path, "/projects/"):
			now := time.Now()
			ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
			// Owners are the timeline's logins, so the key's own projects can be
			// told from its colleagues' on the landing page.
			json.NewEncoder(w).Encode([]map[string]any{
				{"projectKey": "SINISTRES", "name": "Sinistres", "ownerLogin": demoUser, "ownerDisplayName": displayNames[demoUser],
					"shortDesc":  "Déclarations, expertises et provisions des sinistres",
					"tags":       []string{"socle", "prod"},
					"versionTag": map[string]any{"lastModifiedOn": ago(3 * time.Hour)}},
				{"projectKey": "TARIFICATION", "name": "Tarification", "ownerLogin": "u02946", "ownerDisplayName": displayNames["u02946"],
					"shortDesc":  "Modèles de prime et grilles tarifaires",
					"tags":       []string{"ml", "pricing", "expérimental", "2026"},
					"versionTag": map[string]any{"lastModifiedOn": ago(9 * 24 * time.Hour)}},
				{"projectKey": "RISQUE", "name": "Risque", "ownerLogin": "u03758", "ownerDisplayName": displayNames["u03758"],
					"versionTag": map[string]any{"lastModifiedOn": ago(40 * 24 * time.Hour)}},
				{"projectKey": "PATRIMOINE", "name": "Patrimoine", "ownerLogin": demoUser, "ownerDisplayName": displayNames[demoUser],
					"shortDesc":  "Entrepôt épargne et prévoyance, une zone par système et par entité",
					"versionTag": map[string]any{"lastModifiedOn": ago(26 * time.Hour)}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

// The native window, when asked for, is driven from the main goroutine, which
// GTK, AppKit and Win32 want on the process's first thread.
func init() { runtime.LockOSThread() }

// standalone is set by build-demo.sh (-X main.standalone=1) for the executables
// handed to someone else. Opened by a double-click, they receive no arguments
// and must still show a window; a demo built for development keeps serving
// headless, which is what the probes and screenshots drive.
var standalone string

func main() {
	// Before anything can put a window on screen, as in the client: DPI
	// awareness is fixed at the first window, and a GUI-subsystem binary has
	// nowhere to print until it is attached to its parent's console.
	window.AppName, window.Title = "dku-demo", "Dataiku — démo"
	window.EnableDPIAwareness()
	hasConsole := window.AttachConsole()

	defaultPort, defaultWindow := 7777, ""
	if standalone != "" {
		// Any free port: someone's second copy, or their own dku, must not
		// make the first launch fail.
		defaultPort, defaultWindow = 0, "#"
	}
	port := flag.Int("port", defaultPort, "port local")
	scale := flag.Int("scale", 1, "répétitions des chaînes de SINISTRES, pour le voir à la taille d'un vrai projet")
	withZones := flag.Bool("zones", true, "servir des zones de flow")
	locked := flag.String("locked", "", "un projet listé mais refusé en lecture, pour voir ce que la vue instance dit de ce qui lui manque")
	// Une vraie instance peut ne rendre aucun état de build : le graphe de flow
	// n'en porte pas, et les trois endpoints qui pourraient le dire répondent
	// 404. C'est le cas où l'interface doit annoncer l'absence au lieu de la
	// taire, et il ne se regardait nulle part.
	withStates := flag.Bool("states", true, "servir l'état de build des objets")
	flag.BoolVar(&applyFilter, "filters", true, "appliquer le paramètre filter des lignes d'un dataset ; false sert une instance qui l'ignore")
	// The demo answers in microseconds and a real instance does not: a queue of
	// requests that costs nothing here costs seconds there, and only a delay
	// per request makes it show.
	latency := flag.Duration("latency", 0, "délai ajouté à chaque réponse du DSS synthétique, pour le voir à la vitesse d'une vraie instance")
	// Off by default: a demo that remembers its last run would hide the
	// first reading, which is the one worth looking at.
	histDir := flag.String("history", "", "répertoire où garder l'historique Git d'une session à l'autre, comme le client")
	withSnowflake := flag.Bool("snowflake", false, "lire snowflake_prod directement, par une API SQL Snowflake synthétique, plutôt qu'à travers DSS")
	inWindow := flag.String("window", defaultWindow, "ouvrir ce fragment (#project=SINISTRES) dans la fenêtre native du client, et s'arrêter avec elle")
	flag.Parse()

	// The settings sheet saves where the client's configuration lives, and
	// without this that was the person's own: one "Enregistrer" in the demo
	// replaced their real instances with the demo's two. The demo keeps its
	// configuration in a directory of its own, gone with the process, unless
	// one is asked for explicitly.
	if os.Getenv("DKU_CONFIG_DIR") == "" {
		dir, err := os.MkdirTemp("", "dku-demo-config-")
		if err != nil {
			log.Fatalf("répertoire de configuration du démo : %v", err)
		}
		defer os.RemoveAll(dir)
		os.Setenv("DKU_CONFIG_DIR", dir)
	}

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
		"PATRIMOINE":   patrimoineProject(),
		// A project just created: nothing in it yet, which is where its first
		// dataset has to be modelled on the others'.
		"NOUVEAU": newProject(),
	}
	for _, proj := range projects {
		proj.settleSchemas()
		proj.freshen()
	}
	linkForeign(projects)
	// Scenarios after the flow: a step names objects by the refs the flow
	// settled on, borrowed ones included.
	withScenarios(projects)

	// Recipe payloads live here for the life of the process, so the editor has
	// something that answers a save the way DSS would.
	// Two instances, because the flow comparison is between two of them: a
	// design node holding the project as it is being worked on, and an
	// automation node holding the version that was deployed a while ago — which
	// is exactly the pair someone reaches for this feature to look at.
	// The design node refuses its instance variables, as it does to most keys;
	// the automation node serves them, so both readings can be looked at.
	design := newDSS(projects, *withZones, *locked, *withStates, nil)
	defer design.Close()
	drifted := driftedProjects(*scale)
	for key, p := range projects {
		p.seedTimeline(key)
		p.seedGit(key)
	}
	for key, p := range drifted {
		p.seedTimeline(key)
		p.seedGit(key)
	}
	linkForeign(drifted)
	deployed := newDSS(drifted, *withZones, *locked, *withStates, map[string]any{"env": "prod", "schema_cible": "DKU_PROD"})
	defer deployed.Close()
	if *latency > 0 {
		for _, srv := range []*httptest.Server{design, deployed} {
			inner := srv.Config.Handler
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(*latency)
				inner.ServeHTTP(w, r)
			})
		}
	}

	os.Setenv("DKU_DEV_API_KEY", "demo")
	os.Setenv("DKU_PROD_API_KEY", "demo")
	cfg := &config.Config{
		DefaultInstance: "dev",
		Instances: []config.Instance{
			{Name: "dev", URL: design.URL, Role: config.RoleDesign},
			{Name: "prod", URL: deployed.URL, Role: config.RoleAutomation},
		},
	}
	// The direct Snowflake connection, pointed at a synthetic SQL API over the
	// same tables, when asked for. Off by default: the path through DSS is the
	// one every instance has.
	if *withSnowflake {
		sf := newSnowflake(projects)
		cfg.Snowflake = config.Snowflake{
			Account: sf.URL, Warehouse: "DEMO_WH", Role: "ANALYST",
			Connections: []string{"snowflake_prod"}, Token: "demo-pat",
		}
	}
	srv, err := ui.New(cfg, nil)
	if err != nil {
		log.Fatal(err)
	}
	srv.KeepHistoriesIn(*histDir)
	srv.KeepPrefsIn(filepath.Join(config.Dir(), "ui.json"))
	// Beside the configuration, in the demo's own temporary directory: an
	// export from a demo session never lands among the user's documents.
	srv.ExportTo(filepath.Join(config.Dir(), "exports"))
	if *inWindow != "" {
		srv.OpenWith(window.OpenBrowser)
	}
	srv.Warm()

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
	// A colleague acts in a project, now: what the page asks the feed for when it
	// wants to know whether its flow is still current. ?project=&type=&id=
	mux.Handle("/colleague", design.Config.Handler)
	// TEMPORARY drive page for headless smoke tests.
	mux.HandleFunc("/drive", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		project := q.Get("project")
		if project == "" {
			project = "SINISTRES"
		}
		// object=<id> opens on that object, selected, as a pasted link would.
		object := ""
		if id := q.Get("object"); id != "" {
			object = url.QueryEscape("&object=" + url.QueryEscape(id))
		}
		fmt.Fprintf(w, `<style>html,body{margin:0;height:100%%}iframe{border:0;width:100vw;height:100vh}</style>
<iframe id="app" src="/preset?theme=%s&to=%%23project%%3D%s%s"></iframe>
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
  const input = d.getElementById(p.get("into") || "palette-input");
  input.value = p.get("type");
  input.dispatchEvent(new w.Event("input", {bubbles: true}));
});
// The shortcuts are read from e.code, not from e.key — the physical key is the
// shortcut — so the driver has to send both. An upper-case letter is the same
// key with shift held, which is how ⇧B and ⇧N are reached.
// A named key — Delete, Escape, Enter — as one press. The keys parameter is a
// string of characters and cannot spell one.
// Sent to whatever has focus, as a real press would be: Enter in the palette
// belongs to the palette's input, not to the document.
for (const named of (p.get("press") || "").split("|").filter(Boolean)) {
  steps.push((w, d) => (d.activeElement || d).dispatchEvent(new w.KeyboardEvent("keydown", {key: named, code: named, bubbles: true})));
}
for (const k of (p.get("keys") || "")) {
  const letter = /^[a-zA-Z]$/.test(k);
  steps.push((w, d) => d.dispatchEvent(new w.KeyboardEvent("keydown", {
    key: k, code: letter ? "Key" + k.toUpperCase() : "",
    shiftKey: letter && k === k.toUpperCase(), bubbles: true})));
}
if (p.get("x") && p.get("late")) steps.push(clickNode);
// probe=<js> runs last, with w and d in scope, and writes what it returns under
// the frame — so a --dump-dom of this page reads the app's state out without
// the cross-origin wall a page of its own would hit.
if (p.get("probe")) steps.push((w, d) => {
  const pre = document.body.appendChild(document.createElement("pre"));
  pre.id = "probe";
  try { pre.textContent = String(new Function("w", "d", p.get("probe"))(w, d)); }
  catch (e) { pre.textContent = "ERR " + e; }
});
let i = 0;
const tick = () => {
  const w = document.getElementById("app").contentWindow;
  if (i < steps.length) { steps[i++](w, w.document); setTimeout(tick, 600); }
};
setTimeout(tick, 2500);
</script>`, q.Get("theme"), project, object)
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
	fmt.Printf("  PATRIMOINE   58 zones         : %s#project=PATRIMOINE\n", url)
	fmt.Printf("  NOUVEAU      projet vide      : %s#project=NOUVEAU\n", url)
	fmt.Println("Ctrl+C pour arrêter.")
	if *inWindow == "" {
		log.Fatal(http.Serve(ln, mux))
	}
	// The same window as the client's, so that what it does with the page —
	// its buttons, the move from the bar, the links sent to the browser — is
	// seen against an instance that answers.
	go func() { log.Fatal(http.Serve(ln, mux)) }()
	page := url + strings.TrimPrefix(*inWindow, "/")
	err = window.Open(page)
	if err == nil {
		return
	}
	// The same fallbacks as the client's: a machine without the WebView still
	// gets a window, or at worst a tab, and the demo then stops with Ctrl+C.
	if !errors.Is(err, window.ErrNoNativeWindow) {
		window.ReportFatal("dku-demo", err.Error(), hasConsole)
		os.Exit(1)
	}
	closed, err := window.OpenChromium(page)
	if err == nil {
		<-closed
		return
	}
	if err := window.OpenBrowser(page); err != nil {
		window.ReportFatal("dku-demo", "impossible d'ouvrir une fenêtre ni le navigateur : "+err.Error(), hasConsole)
		os.Exit(1)
	}
	select {}
}
