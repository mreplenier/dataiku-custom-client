package main

// entrepotProject is a data warehouse cut into many small zones, which is the
// shape the zone map meets on a real instance and the one none of the other
// projects has: a referential read by every core zone, staging zones each
// feeding one or two of them, and marts reading the core column — one of them
// reaching back past it to the referential. It is what draws a zone feeding
// five, a link skipping a column, and one running back: the pilotage mart sets
// the branches' targets, which the core branch zone reads.
func entrepotProject() *project {
	p := newProject()
	ref := p.zone("z-ref", "REF_GEOGRAPHIE", "#4c8dff")
	stgContrats := p.zone("z-stg-contrats", "STG_CONTRATS", "#9b7fe8")
	stgClients := p.zone("z-stg-clients", "STG_CLIENTS", "#9b7fe8")
	stgMouvements := p.zone("z-stg-mouvements", "STG_MOUVEMENTS", "#9b7fe8")
	coreClient := p.zone("z-core-client", "CORE_CLIENT", "#46c0a0")
	coreContrat := p.zone("z-core-contrat", "CORE_CONTRAT", "#46c0a0")
	coreAgence := p.zone("z-core-agence", "CORE_AGENCE", "#46c0a0")
	coreEpargne := p.zone("z-core-epargne", "CORE_DOMAINE_EPARGNE", "#46c0a0")
	coreCredit := p.zone("z-core-credit", "CORE_DOMAINE_CREDIT", "#46c0a0")
	martPilotage := p.zone("z-mart-pilotage", "MART_PILOTAGE", "#e5a83b")
	martRegl := p.zone("z-mart-regl", "MART_REGLEMENTAIRE", "#e5a83b")

	communes := p.derive(ref, "ref_communes", "clean", p.source(ref, "raw_communes", "PostgreSQL"))
	pays := p.derive(ref, "ref_pays", "clean", p.source(ref, "raw_pays", "PostgreSQL"))

	contrats := p.derive(stgContrats, "stg_contrats", "clean", p.source(stgContrats, "raw_contrats", "Snowflake"))
	clients := p.derive(stgClients, "stg_clients", "clean", p.source(stgClients, "raw_clients", "Snowflake"))
	mouvements := p.derive(stgMouvements, "stg_mouvements", "clean", p.source(stgMouvements, "raw_mouvements", "S3"))

	client := p.derive(coreClient, "core_client", "join", clients, communes, pays)
	contrat := p.derive(coreContrat, "core_contrat", "join", contrats, pays)
	objectifs := p.derive(martPilotage, "objectifs_agence", "clean", p.source(martPilotage, "raw_objectifs", "S3"))
	agence := p.derive(coreAgence, "core_agence", "join", communes, objectifs)
	epargne := p.derive(coreEpargne, "core_epargne", "join", contrats, mouvements, pays)
	credit := p.derive(coreCredit, "core_credit", "join", mouvements, communes)

	p.derive(martPilotage, "mart_encours_agence", "aggregate", agence, epargne, credit)
	p.derive(martPilotage, "mart_agences_ouvertes", "aggregate", agence)
	p.derive(martPilotage, "mart_clients_actifs", "aggregate", client, contrat)
	p.derive(martRegl, "mart_expositions_pays", "aggregate", credit, pays)
	return p
}
