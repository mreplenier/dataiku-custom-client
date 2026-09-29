package main

// What each table of this pretend insurer holds.
//
// The columns used to be handed out by arithmetic: a dataset's position in the
// project decided which of eleven names it got, modulo four. It was
// deterministic, which was the only thing asked of it — and it produced a tariff
// reference table carrying an agency code, a guarantee table counting claims,
// and queries that read them, because the SQL is generated *from* these columns.
//
// A flow whose recipes read columns their inputs have no business holding is a
// flow nobody can read, and every feature that followed — the column search, the
// trail through the SQL — inherited the nonsense. So the columns now come from
// what the table *is*, matched on its name, and everything downstream follows:
// a derived dataset's schema is already whatever its recipe's SELECT produces.
//
// Two properties are deliberate. The keys are **shared across entities that
// really are related** — a contract carries its client's id, a claim carries its
// contract's — so a join is a join and a column trail has somewhere to go. And no
// table carries a column that belongs to another: that is the whole point.

import "strings"

// entity is a kind of thing, the fragments of a name that identify one, and the
// columns such a table has.
type entity struct {
	match []string
	cols  []column
}

// vocabulary is read in order: the first entity whose fragment appears in the
// name wins, so the more specific entries come first.
var vocabulary = []entity{
	// Ce qu'une vraie instance sert, et que ce démo n'avait nulle part : des
	// noms en MAJUSCULES_AVEC_UNDERSCORES qui passent les trente caractères.
	// C'est le cas que l'inspecteur coupait au milieu d'un mot.
	{[]string{"releves_dossiers"}, []column{
		{"CODE_APPLICATION_SOURCE", "string"},
		{"LIBELLE_APPLICATION_SOURCE", "string"},
		{"NUMERO_DOSSIER_ETABLISSEMENT_REFERENT", "string"},
		{"CODE_NATURE_RELEVE_DOSSIER", "string"},
		{"CODE_SECTEUR_RATTACHEMENT_AGENCE", "string"},
		{"DATE_VALEUR_OPERATION_ENREGISTREE", "date"},
		{"NOM_COURT_TITULAIRE", "string"},
	}},

	// — assurance —
	{[]string{"quittance"}, []column{
		{"quittance_id", "bigint"}, {"contrat_id", "bigint"}, {"client_id", "bigint"},
		{"date_effet", "date"}, {"montant_prime", "double"}, {"statut", "string"},
		{"date_maj", "date"},
	}},
	{[]string{"sinistre"}, []column{
		{"sinistre_id", "bigint"}, {"contrat_id", "bigint"}, {"client_id", "bigint"},
		{"date_survenance", "date"}, {"montant_sinistre", "double"}, {"nb_sinistres", "int"},
		{"libelle_garantie", "string"}, {"statut", "string"},
	}},
	{[]string{"garantie"}, []column{
		{"garantie_id", "bigint"}, {"libelle_garantie", "string"},
		{"taux_remise", "double"}, {"date_maj", "date"},
	}},
	{[]string{"agence"}, []column{
		{"code_agence", "string"}, {"libelle_agence", "string"},
		{"region", "string"}, {"date_maj", "date"},
	}},
	{[]string{"tarif", "grille"}, []column{
		{"code_tarif", "string"}, {"libelle_tarif", "string"},
		{"taux_base", "double"}, {"date_effet", "date"},
	}},
	{[]string{"contrat", "police", "portefeuille"}, []column{
		{"contrat_id", "bigint"}, {"client_id", "bigint"}, {"code_tarif", "string"},
		{"date_effet", "date"}, {"montant_prime", "double"}, {"statut", "string"},
		{"code_agence", "string"},
	}},
	{[]string{"client"}, []column{
		{"client_id", "bigint"}, {"nom_client", "string"}, {"segment", "string"},
		{"code_agence", "string"}, {"date_entree", "date"},
	}},

	// — tarification —
	{[]string{"zonier", "zone"}, []column{
		{"code_zone", "string"}, {"libelle_zone", "string"},
		{"coefficient", "double"}, {"date_maj", "date"},
	}},
	{[]string{"concurrence"}, []column{
		{"code_zone", "string"}, {"code_tarif", "string"},
		{"prix_concurrent", "double"}, {"date_releve", "date"},
	}},
	{[]string{"meteo"}, []column{
		{"code_zone", "string"}, {"date_releve", "date"},
		{"temperature", "double"}, {"precipitations", "double"},
	}},

	// — risque, qui est une banque et pas un assureur —
	{[]string{"contrepartie"}, []column{
		{"contrepartie_id", "bigint"}, {"nom_contrepartie", "string"},
		{"secteur", "string"}, {"notation", "string"}, {"pays", "string"},
	}},
	{[]string{"notation"}, []column{
		{"contrepartie_id", "bigint"}, {"notation", "string"},
		{"date_notation", "date"}, {"agence_notation", "string"},
	}},
	{[]string{"limite"}, []column{
		{"contrepartie_id", "bigint"}, {"limite_montant", "double"}, {"devise", "string"},
	}},
	{[]string{"collateral"}, []column{
		{"collateral_id", "bigint"}, {"contrepartie_id", "bigint"},
		{"valeur_collateral", "double"}, {"devise", "string"}, {"date_valeur", "date"},
	}},
	{[]string{"credit", "depot", "derive", "titre", "core_banking", "exposition"}, []column{
		{"contrat_id", "bigint"}, {"contrepartie_id", "bigint"},
		{"montant_expose", "double"}, {"devise", "string"},
		{"date_valeur", "date"}, {"statut", "string"},
	}},
	{[]string{"marche"}, []column{
		{"code_marche", "string"}, {"date_valeur", "date"},
		{"cours", "double"}, {"devise", "string"},
	}},
}

// columnsFor is the schema of a table nothing in the project computes.
//
// A name this vocabulary does not know gets a table of its own shape rather than
// somebody else's columns: an id named after it, a label, a value and a date.
// That is what an unfamiliar extract looks like, and it is honest about being
// unfamiliar.
func columnsFor(name string) []column {
	bare := strings.ToLower(name)
	for _, prefix := range []string{"src_", "ref_", "raw_", "stg_"} {
		bare = strings.TrimPrefix(bare, prefix)
	}
	for _, e := range vocabulary {
		for _, fragment := range e.match {
			if strings.Contains(bare, fragment) {
				return append([]column{}, e.cols...)
			}
		}
	}
	root := strings.SplitN(bare, "_", 2)[0]
	if root == "" {
		root = "objet"
	}
	return []column{
		{root + "_id", "bigint"},
		{"libelle_" + root, "string"},
		{"valeur", "double"},
		{"date_maj", "date"},
	}
}
