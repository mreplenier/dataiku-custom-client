package main

import (
	"fmt"
	"strings"
)

// plateformeProject is a data platform of some forty zones, the size of the
// zone maps that came out as a net of hairlines on a real instance: a common
// referential read by every domain, ingestion zones each feeding a handful of
// domains, a wide column of domains, a few aggregates and a global mart that
// reads most domains directly — past the aggregates' column — then an export
// and its distribution. One studies zone reads nothing and feeds nothing.
//
// The links are drawn from a fixed sequence, so the project is the same on
// every run.
func plateformeProject() *project {
	p := newProject()
	seed := uint32(7)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}

	ref := p.zone("z-ref", "REF_COMMUN", "#4c8dff")
	refs := []string{
		p.derive(ref, "ref_calendrier", "clean", p.source(ref, "raw_calendrier", "PostgreSQL")),
		p.derive(ref, "ref_structures", "clean", p.source(ref, "raw_structures", "PostgreSQL")),
		p.derive(ref, "ref_produits", "clean", p.source(ref, "raw_produits", "PostgreSQL")),
	}

	sources := []string{"CRM", "GESTION", "COMPTA", "PAIEMENTS", "WEB", "CENTRE_APPELS", "PARTENAIRES", "RH"}
	var ingested []string
	for _, s := range sources {
		z := p.zone("z-src-"+s, "SRC_"+s, "#9b7fe8")
		name := "src_" + strings.ToLower(s)
		ingested = append(ingested, p.derive(z, name, "clean", p.source(z, "raw_"+strings.ToLower(s), "Snowflake")))
	}

	domains := []string{"CLIENTS", "PROSPECTS", "CONTRATS", "AVENANTS", "PRIMES", "SINISTRES", "REGLEMENTS",
		"RECOURS", "COMMISSIONS", "APPORTEURS", "AGENCES", "COLLABORATEURS", "CAMPAGNES", "CONTACTS",
		"RECLAMATIONS", "FACTURES", "ENCAISSEMENTS", "IMPAYES", "PROVISIONS", "REASSURANCE", "FRAUDE",
		"DOCUMENTS", "VEHICULES", "HABITATIONS", "SANTE", "PREVOYANCE"}
	var dom []string
	for i, d := range domains {
		z := p.zone("z-dom-"+d, "DOM_"+d, "#46c0a0")
		inputs := []string{refs[i%len(refs)]}
		for k := 0; k < 1+next(3); k++ {
			inputs = append(inputs, ingested[next(len(ingested))])
		}
		out := p.derive(z, "dom_"+strings.ToLower(d), "join", dedupe(inputs)...)
		if i%3 == 0 {
			out = p.derive(z, "dom_"+strings.ToLower(d)+"_hist", "clean", out)
		}
		dom = append(dom, out)
	}

	aggregates := []string{"ACTIVITE", "RENTABILITE", "QUALITE", "RISQUES"}
	var agg []string
	for i, a := range aggregates {
		z := p.zone("z-agg-"+a, "AGG_"+a, "#e5a83b")
		var inputs []string
		for k := 0; k < 3+next(4); k++ {
			inputs = append(inputs, dom[(i*7+k*5)%len(dom)])
		}
		agg = append(agg, p.derive(z, "agg_"+strings.ToLower(a), "aggregate", dedupe(inputs)...))
	}

	mart := p.zone("z-mart", "MART_GLOBAL", "#e86f8a")
	var direct []string
	for i, d := range dom {
		if i%5 != 4 {
			direct = append(direct, d)
		}
	}
	vue := p.derive(mart, "mart_vue_client", "join", direct[:len(direct)/2]...)
	vueContrat := p.derive(mart, "mart_vue_contrat", "join", direct[len(direct)/2:]...)
	pilotage := p.derive(mart, "mart_pilotage", "aggregate", append([]string{vue, vueContrat}, agg...)...)
	p.derive(mart, "mart_ref_actif", "clean", refs[1])

	export := p.zone("z-export", "EXPORT_REGULATEUR", "#e86f8a")
	envoi := p.derive(export, "export_etats", "aggregate", pilotage, agg[3])
	diffusion := p.zone("z-diffusion", "DIFFUSION", "#e86f8a")
	p.derive(diffusion, "diffusion_etats", "clean", envoi)

	etudes := p.zone("z-etudes", "ETUDES", "#8a8f98")
	p.source(etudes, fmt.Sprintf("etude_%d", 2026), "Filesystem")
	return p
}

func dedupe(refs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}
