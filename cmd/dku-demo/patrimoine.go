package main

import "strings"

// patrimoineProject is a project organised the way a large warehouse is: many
// small zones, one per source system or business entity, and the zones'
// colours saying what kind each one is — sources, entities, aggregates,
// summaries, exports. It is the shape the zone overview is built for, and the
// only one of the demo projects where several zones share a colour.
func patrimoineProject() *project {
	p := newProject()
	const (
		source    = "#b05cc8"
		entity    = "#4c6fd8"
		aggregate = "#16a394"
		summary   = "#e08a1e"
		export    = "#e86a8c"
	)

	// Sources: one zone per system, each landing a few raw tables.
	systems := map[string][]string{
		"SRC_GESTION":     {"g_contrats", "g_garanties", "g_supports"},
		"SRC_COMPTA":      {"c_ecritures", "c_comptes"},
		"SRC_CRM":         {"crm_personnes", "crm_adresses", "crm_contacts", "crm_interactions"},
		"SRC_EPARGNE":     {"e_mouvements", "e_encours"},
		"SRC_PREVOYANCE":  {"p_adhesions", "p_beneficiaires"},
		"SRC_RESEAU":      {"r_agences", "r_conseillers"},
		"SRC_GED":         {"ged_documents"},
		"SRC_REFERENTIEL": {"ref_pays", "ref_produits"},
	}
	order := []string{"SRC_GESTION", "SRC_COMPTA", "SRC_CRM", "SRC_EPARGNE",
		"SRC_PREVOYANCE", "SRC_RESEAU", "SRC_GED", "SRC_REFERENTIEL"}
	conns := []string{"PostgreSQL", "Snowflake", "S3", "Filesystem"}
	raw := map[string]string{}
	for i, sys := range order {
		z := p.zone("z-"+strings.ToLower(sys), sys, source)
		for j, t := range systems[sys] {
			raw[t] = p.source(z, "raw_"+t, conns[(i+j)%len(conns)])
		}
	}

	// Entities: one zone per business object, built from the systems that
	// know about it. Each reads its sources in another zone, so each one
	// carries proxies, and the overview a fan of links from the sources.
	entities := []struct {
		name   string
		inputs []string
	}{
		{"PERSONNES", []string{"crm_personnes", "p_beneficiaires"}},
		{"ADRESSES", []string{"crm_adresses", "ref_pays"}},
		{"CONTACTS", []string{"crm_contacts"}},
		{"INTERACTIONS", []string{"crm_interactions", "r_conseillers"}},
		{"CONTRATS", []string{"g_contrats", "p_adhesions"}},
		{"GARANTIES", []string{"g_garanties", "ref_produits"}},
		{"SUPPORTS", []string{"g_supports", "ref_produits"}},
		{"MOUVEMENTS", []string{"e_mouvements", "c_ecritures"}},
		{"ENCOURS", []string{"e_encours", "g_supports"}},
		{"COMPTES", []string{"c_comptes"}},
		{"BENEFICIAIRES", []string{"p_beneficiaires", "crm_personnes"}},
		{"AGENCES", []string{"r_agences", "ref_pays"}},
		{"CONSEILLERS", []string{"r_conseillers", "r_agences"}},
		{"DOCUMENTS", []string{"ged_documents", "crm_personnes"}},
	}
	built := map[string]string{}
	for _, e := range entities {
		z := p.zone("z-"+strings.ToLower(e.name), e.name, entity)
		var ins []string
		for _, in := range e.inputs {
			ins = append(ins, raw[in])
		}
		name := strings.ToLower(e.name)
		kind := "join"
		if len(ins) == 1 {
			kind = "clean"
		}
		base := p.derive(z, name, kind, ins...)
		built[e.name] = p.derive(z, name+"_hist", "aggregate", base)
	}

	// Aggregates: the views the business reads, each across several entities.
	clients := p.derive(p.zone("z-clients", "CLIENTS", aggregate), "clients", "join",
		built["PERSONNES"], built["ADRESSES"], built["CONTACTS"], built["DOCUMENTS"])
	produits := p.derive(p.zone("z-produits", "PRODUITS", aggregate), "produits", "join",
		built["GARANTIES"], built["SUPPORTS"])
	distribution := p.derive(p.zone("z-distribution", "DISTRIBUTION", aggregate), "distribution", "join",
		built["AGENCES"], built["CONSEILLERS"], built["INTERACTIONS"])
	positions := p.derive(p.zone("z-positions", "POSITIONS", aggregate), "positions", "join",
		built["CONTRATS"], built["ENCOURS"], built["MOUVEMENTS"], built["COMPTES"], built["BENEFICIAIRES"])

	// Summaries: a chain, each built on the one before.
	s1 := p.derive(p.zone("z-synth-clients", "SYNTHESE_CLIENTS", summary), "synthese_clients", "aggregate",
		clients, positions)
	s2 := p.derive(p.zone("z-synth-produits", "SYNTHESE_PRODUITS", summary), "synthese_produits", "aggregate",
		s1, produits)
	s3 := p.derive(p.zone("z-synth-reseau", "SYNTHESE_RESEAU", summary), "synthese_reseau", "aggregate",
		s2, distribution)
	p.derive(p.zone("z-tableau", "TABLEAU_DE_BORD", summary), "tableau_de_bord", "report", s3)

	// Exports: two small zones per entity, all at the same depth — the shape of
	// a project that hands every entity to a graph database. Twenty-eight zones
	// in one rank is what makes the layout wrap it into a grid rather than
	// stand it as a column four times the height of the rest.
	for _, e := range entities {
		name := strings.ToLower(e.name)
		for _, part := range []string{"NOEUDS", "LIENS"} {
			z := p.zone("z-export-"+name+"-"+strings.ToLower(part), "EXPORT_"+e.name+"_"+part, export)
			p.derive(z, "exp_"+name+"_"+strings.ToLower(part), "clean", built[e.name])
		}
	}
	return p
}
