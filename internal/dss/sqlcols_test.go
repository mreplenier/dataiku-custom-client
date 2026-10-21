package dss

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// origins renders a parse as "out <- src, src" lines, which is the whole of what
// the trail needs and reads as the claim being made.
func origins(q *QueryColumns) string {
	var b strings.Builder
	for _, c := range q.Columns {
		fmt.Fprintf(&b, "%s <-", c.Name)
		for _, s := range c.Sources {
			if s.Qualifier != "" {
				fmt.Fprintf(&b, " %s.%s", s.Qualifier, s.Column)
			} else {
				fmt.Fprintf(&b, " %s", s.Column)
			}
		}
		if c.Derived {
			b.WriteString(" (calculé)")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func tables(q *QueryColumns) string {
	var out []string
	for _, f := range q.From {
		if f.Alias != "" {
			out = append(out, f.Table+" "+f.Alias)
			continue
		}
		out = append(out, f.Table)
	}
	return strings.Join(out, ", ")
}

// The four shapes a SELECT item can take, which is most of what a real query is
// made of.
func TestReadsPlainColumnsAndRenames(t *testing.T) {
	q := ReadQueryColumns(`
		SELECT client_id,
		       c."nom",
		       c.client_id AS id,
		       "montant prime" AS montant
		FROM clients AS c`)
	if !q.Parsed {
		t.Fatalf("non lue: %s", q.Reason)
	}
	want := "client_id <- client_id\nnom <- c.nom\nid <- c.client_id\nmontant <- montant prime\n"
	if got := origins(q); got != want {
		t.Errorf("origines =\n%s\nattendait\n%s", got, want)
	}
	// A rename is not a computation, and the trail says so.
	for _, c := range q.Columns {
		if c.Derived {
			t.Errorf("%s est marquée calculée alors que c'est un renommage", c.Name)
		}
	}
}

// The case the whole feature exists for: a name that changes on the way through.
func TestFollowsARenameThroughAnExpression(t *testing.T) {
	q := ReadQueryColumns(`
		SELECT SUM(montant_prime) AS ca,
		       COALESCE(t.remise, 0) AS remise,
		       CASE WHEN nb_sinistres > 3 THEN 'RISQUE' ELSE segment END AS classe,
		       CURRENT_DATE AS date_calcul
		FROM contrats t`)
	if !q.Parsed {
		t.Fatalf("non lue: %s", q.Reason)
	}
	got := origins(q)
	for _, want := range []string{
		"ca <- montant_prime (calculé)",
		"remise <- t.remise (calculé)",
		"classe <- nb_sinistres segment (calculé)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q absent de:\n%s", want, got)
		}
	}
	// A column made of nothing reads nothing, and is not given an invented
	// source to make the trail look continuous.
	if !strings.Contains(got, "date_calcul <- (calculé)") {
		t.Errorf("date_calcul a des sources qu'elle n'a pas:\n%s", got)
	}
}

func TestReadsStarAndItsQualifier(t *testing.T) {
	q := ReadQueryColumns(`SELECT b.*, h.nb AS nb_evenements FROM base b LEFT JOIN hist h ON h.id = b.id`)
	if !q.Star || strings.Join(q.StarQualifiers, ",") != "b" {
		t.Errorf("étoile = %v %v", q.Star, q.StarQualifiers)
	}
	if got := origins(q); got != "nb_evenements <- h.nb\n" {
		t.Errorf("origines = %q", got)
	}
	if got := tables(q); got != "base b, hist h" {
		t.Errorf("tables = %q", got)
	}
}

// The FROM is read for what a caller has to match against a dataset's address:
// the last segment of the name, and the alias.
func TestReadsQualifiedTableNames(t *testing.T) {
	q := ReadQueryColumns(`
		SELECT s."contrat_id"
		FROM "ANALYTICS"."DKU"."SINISTRES_GARANTIES" AS s
		LEFT JOIN "ANALYTICS"."DKU"."QUITTANCES" q ON q."contrat_id" = s."contrat_id"
		WHERE s."date_effet" IS NOT NULL`)
	if got := tables(q); got != "SINISTRES_GARANTIES s, QUITTANCES q" {
		t.Errorf("tables = %q", got)
	}
	// The WHERE is not a source of columns: only the output list is.
	if got := origins(q); got != "contrat_id <- s.contrat_id\n" {
		t.Errorf("origines = %q", got)
	}
}

// A database and a schema written as variables are still a database and a
// schema: what is left to match against the dataset's table is the last part,
// variable and all, as DSS stores it.
func TestReadsTableNamesWrittenWithVariables(t *testing.T) {
	q := ReadQueryColumns(`
		WITH aux AS (
			SELECT * FROM ${DB}.${SCHEMA}.${projectKey}_stg_auxiliaires
		)
		SELECT aux.code, n.libelle
		FROM aux
		LEFT JOIN ${DB}.${SCHEMA}.${projectKey}_stg_natures n ON n.code = aux.code`)
	if got := tables(q); got != "${projectKey}_stg_auxiliaires, ${projectKey}_stg_natures n" {
		t.Errorf("tables = %q", got)
	}
	if got := origins(q); got != "code <- ${projectKey}_stg_auxiliaires.code\nlibelle <- n.libelle\n" {
		t.Errorf("origines = %q", got)
	}
}

// A query written with WITH names none of its real tables in the final SELECT.
// Without following through, every trail would stop at a CTE nobody can find.
func TestFollowsThroughCTEs(t *testing.T) {
	q := ReadQueryColumns(`
		WITH base AS (
		    SELECT client_id AS cid, montant_prime FROM clients
		),
		agrege AS (
		    SELECT cid, SUM(montant_prime) AS total FROM base GROUP BY cid
		)
		SELECT a.cid AS identifiant, a.total AS ca
		FROM agrege a`)
	if !q.Parsed {
		t.Fatalf("non lue: %s", q.Reason)
	}
	got := origins(q)
	// Two hops: identifiant <- cid <- client_id, and ca <- total <- montant_prime.
	// Qualified with the table they really came from, not with the CTE's own
	// alias — an alias means nothing outside the query that declared it, and a
	// trail that carried one outward would report a table called "a".
	if !strings.Contains(got, "identifiant <- clients.client_id") {
		t.Errorf("le renommage à travers deux CTE est perdu:\n%s", got)
	}
	if !strings.Contains(got, "ca <- clients.montant_prime (calculé)") {
		t.Errorf("l'agrégation à travers deux CTE est perdue:\n%s", got)
	}
	// And the tables it really reads, not the CTEs.
	if got := tables(q); !strings.Contains(got, "clients") || strings.Contains(got, "agrege") {
		t.Errorf("tables = %q, attendait la vraie table", got)
	}
}

// A CTE that passes everything through keeps the trail going rather than
// stopping it at a name it does not list.
func TestACTEThatSelectsStarPassesNamesThrough(t *testing.T) {
	q := ReadQueryColumns(`
		WITH tout AS (SELECT * FROM clients)
		SELECT t.nom AS libelle FROM tout t`)
	if got := origins(q); got != "libelle <- clients.nom\n" {
		t.Errorf("origines = %q", got)
	}
	if got := tables(q); got != "clients" {
		t.Errorf("tables = %q", got)
	}
}

// A star over a CTE whose list is known is that list. The join key is the case
// that matters: every table declares it, and the CTE says which one it took.
func TestAStarOverAKnownCTEIsItsColumns(t *testing.T) {
	q := ReadQueryColumns(`
WITH
clients AS (SELECT * FROM raw_clients),
contrats AS (SELECT * FROM raw_contrats),
emails AS (SELECT * FROM raw_emails),
avec_email AS (
    SELECT
    clients.id_client
    , clients.nom
    -- emails
    , emails.adresse
    FROM clients
    LEFT JOIN emails ON TRUE AND emails.id_client = clients.id_client
    QUALIFY ROW_NUMBER() OVER (PARTITION BY clients.id_client ORDER BY emails.maj DESC) = 1
),
avec_contrat AS (
    SELECT
        avec_email.*
        , contrats.numero
    FROM avec_email
    LEFT JOIN contrats ON contrats.id_client = avec_email.id_client
)
SELECT DISTINCT * FROM avec_contrat`)
	if q.Star {
		t.Errorf("étoile restée : %+v", q)
	}
	want := "id_client <- raw_clients.id_client\n" +
		"nom <- raw_clients.nom\n" +
		"adresse <- raw_emails.adresse\n" +
		"numero <- raw_contrats.numero\n"
	if got := origins(q); got != want {
		t.Errorf("origines =\n%s\nattendu\n%s", got, want)
	}
}

// The statements a Snowflake recipe opens with set up the session and produce
// nothing: the WITH after them is the query, and its CTEs are CTEs.
func TestASessionPreambleDoesNotHideTheCTEs(t *testing.T) {
	q := ReadQueryColumns(`ALTER session SET timezone = 'UTC';
-- DKU_END_STATEMENT
use database ${PROJET_DB};
-- DKU_END_STATEMENT
use schema ${PROJET_SCHEMA};
-- DKU_END_STATEMENT

WITH clients AS (SELECT * FROM raw_clients)
, emails AS (SELECT * FROM raw_emails)
, joined AS (
    SELECT clients.id_client, emails.adresse
    FROM clients LEFT JOIN emails ON emails.id_client = clients.id_client
)
SELECT DISTINCT * FROM joined`)
	want := "id_client <- raw_clients.id_client\nadresse <- raw_emails.adresse\n"
	if got := origins(q); got != want || q.Star {
		t.Errorf("origines =\n%s(étoile %v)", got, q.Star)
	}
	if got := tables(q); got != "raw_clients, raw_emails" {
		t.Errorf("tables = %q", got)
	}
}

// A star over a CTE that is itself a star over a real table stays a star, said
// by the real table rather than by an alias that names nothing here.
func TestAStarOverAStarCTENamesTheRealTable(t *testing.T) {
	q := ReadQueryColumns(`
WITH base AS (SELECT * FROM raw_clients)
SELECT b.*, h.nb FROM base b JOIN hist h ON h.id = b.id`)
	if !q.Star || q.StarBare || strings.Join(q.StarQualifiers, ",") != "raw_clients" {
		t.Errorf("étoile = %v %v %v", q.Star, q.StarBare, q.StarQualifiers)
	}
	if got := origins(q); got != "nb <- h.nb\n" {
		t.Errorf("origines = %q", got)
	}
}

// Comments carry commas, quotes and the word SELECT. None of it is syntax.
func TestCommentsAreNotSyntax(t *testing.T) {
	q := ReadQueryColumns(`
		-- SELECT a, b FROM autre_chose
		SELECT montant /* , remise */ AS m
		FROM contrats -- WHERE faux
		`)
	if got := origins(q); got != "m <- montant\n" {
		t.Errorf("origines = %q", got)
	}
	if got := tables(q); got != "contrats" {
		t.Errorf("tables = %q", got)
	}
}

// A comma inside a call is not a separator, and a quoted string is not a name.
func TestBracketsAndStringsAreNotSeparators(t *testing.T) {
	q := ReadQueryColumns(`
		SELECT COALESCE(a, b, 'valeur, avec virgule') AS x,
		       ROUND(AVG(montant), 2) AS moyenne
		FROM t`)
	if len(q.Columns) != 2 {
		t.Fatalf("%d colonnes, en attendait 2: %s", len(q.Columns), origins(q))
	}
	got := origins(q)
	if !strings.Contains(got, "x <- a b (calculé)") {
		t.Errorf("la chaîne a été lue comme une colonne:\n%s", got)
	}
	if !strings.Contains(got, "moyenne <- montant (calculé)") {
		t.Errorf("moyenne =\n%s", got)
	}
}

// The rule the file rests on: never guess.
func TestRefusesWhatItCannotRead(t *testing.T) {
	for _, sql := range []string{"", "   ", "INSERT INTO t VALUES (1)", "DROP TABLE t"} {
		q := ReadQueryColumns(sql)
		if q.Parsed {
			t.Errorf("%q a été lue alors qu'elle n'est pas un SELECT", sql)
		}
		if q.Reason == "" {
			t.Errorf("%q refusée sans dire pourquoi", sql)
		}
	}
}

// A subquery written in the FROM is the same problem as a CTE — a name in the
// output list that resolves to another query's output list — and is followed the
// same way. It is how anyone writes a window function they then filter on, which
// makes it far too common to stop at.
func TestFollowsIntoASubqueryInTheFrom(t *testing.T) {
	q := ReadQueryColumns(`SELECT x.a AS v FROM (SELECT b AS a FROM t) x`)
	if !q.Parsed {
		t.Fatalf("non lue: %s", q.Reason)
	}
	if got := origins(q); got != "v <- t.b\n" {
		t.Errorf("origines = %q, attendait la colonne de la vraie table", got)
	}
	if got := tables(q); got != "t" {
		t.Errorf("tables = %q", got)
	}
}

// The shape the demo's own generated SQL uses, and the one that found this: a
// CTE whose body is a subquery, read through twice over.
func TestFollowsThroughACTEOverASubquery(t *testing.T) {
	q := ReadQueryColumns(`
		WITH dedoublonnees AS (
		    SELECT * FROM (
		        SELECT r.*, ROW_NUMBER() OVER (PARTITION BY "contrat_id") AS n
		        FROM "portefeuille_tarife" AS r
		    ) AS x
		    WHERE x.n = 1
		),
		cumuls AS (
		    SELECT "statut", SUM("nb_lignes") AS nb_lignes_total
		    FROM dedoublonnees GROUP BY "statut"
		)
		SELECT c."statut", c.nb_lignes_total
		FROM cumuls AS c`)
	if got := tables(q); got != "portefeuille_tarife" {
		t.Errorf("tables = %q, attendait la table au bout de la chaîne", got)
	}
	if got := origins(q); !strings.Contains(got, "nb_lignes_total <- portefeuille_tarife.nb_lignes (calculé)") {
		t.Errorf("origines =\n%s", got)
	}
}

// And the limit, stated rather than hidden: a subquery this cannot read leaves
// the source where it was instead of inventing one.
func TestAnUnreadableSubqueryLeavesTheSourceAlone(t *testing.T) {
	q := ReadQueryColumns(`SELECT x.a AS v FROM (INSERT INTO t VALUES (1)) x`)
	if !q.Parsed {
		t.Fatalf("non lue: %s", q.Reason)
	}
	if got := origins(q); got != "v <- x.a\n" {
		t.Errorf("origines = %q", got)
	}
	if got := tables(q); got != "" {
		t.Errorf("tables = %q, attendait rien plutôt qu'une invention", got)
	}
}

// The outer SELECT is the one that writes the output; one in a WHERE is not it.
func TestTakesTheOutermostSelect(t *testing.T) {
	q := ReadQueryColumns(`
		SELECT contrat_id, montant
		FROM contrats
		WHERE client_id IN (SELECT id FROM clients_actifs)`)
	if got := origins(q); got != "contrat_id <- contrat_id\nmontant <- montant\n" {
		t.Errorf("origines = %q", got)
	}
	if got := tables(q); got != "contrats" {
		t.Errorf("tables = %q", got)
	}
}

// A CTE read from inside a subquery. The shape is everywhere on a real
// instance — `FROM ( SELECT r.*, ROW_NUMBER() … FROM retenues r ) AS x` — and
// without the WITH block carried into the subquery, the trail came out saying
// the column comes from a table called `retenues`: a name no dataset on any
// instance carries, so the trail died at the hop that was meant to cross the
// query.
func TestSubqueryReadsTheQuerysCTEs(t *testing.T) {
	q := ReadQueryColumns(`
WITH retenues AS (
    SELECT * FROM "ANALYTICS"."DKU"."PORTEFEUILLE" WHERE statut <> 'RESILIE'
), dedoublonnees AS (
    SELECT * FROM (
        SELECT r.*, ROW_NUMBER() OVER (PARTITION BY r.contrat_id ORDER BY r.date_effet DESC) AS n
        FROM retenues r
    ) AS x
    WHERE x.n = 1
)
SELECT d.contrat_id, d.taux FROM dedoublonnees d`)

	if !q.Parsed {
		t.Fatalf("non lue : %s", q.Reason)
	}
	if len(q.From) != 1 || q.From[0].Table != "PORTEFEUILLE" {
		t.Errorf("tables = %+v, attendait la vraie table et non le nom de la CTE", q.From)
	}
	for _, col := range q.Columns {
		if len(col.Sources) != 1 || col.Sources[0].Qualifier != "PORTEFEUILLE" {
			t.Errorf("%s ← %+v", col.Name, col.Sources)
		}
	}
}

// A UNION is several queries, and SQL lines their output lists up by position.
// Reading one of them — which is what taking the last SELECT amounted to —
// dropped half the lineage without saying so.
func TestUnionReadsEveryBranch(t *testing.T) {
	q := ReadQueryColumns(`
SELECT id, nom FROM "DB"."S"."CLIENTS"
UNION ALL
SELECT client_id AS id, raison_sociale AS nom FROM "DB"."S"."PROSPECTS"`)

	if !q.Parsed {
		t.Fatalf("non lue : %s", q.Reason)
	}
	if len(q.Columns) != 2 {
		t.Fatalf("colonnes = %+v", q.Columns)
	}
	got := map[string]bool{}
	for _, src := range q.Columns[0].Sources {
		got[src.Qualifier+"."+src.Column] = true
	}
	// Each branch says where its own column comes from: the first branch reads
	// CLIENTS.id, the second PROSPECTS.client_id, and the result reads both.
	if !got["CLIENTS.id"] || !got["PROSPECTS.client_id"] {
		t.Errorf("sources de id = %+v", q.Columns[0].Sources)
	}
	if len(q.From) != 2 {
		t.Errorf("tables = %+v, attendait les deux branches", q.From)
	}
}

// A union whose branches are stars carries both tables too — the case a flow
// splits an upsert into: the rows kept on one side, the deletions on the other.
func TestUnionOfStarsCarriesBothTables(t *testing.T) {
	q := ReadQueryColumns(`
SELECT * FROM "DB"."S"."UPDATES" WHERE op <> 'nc'
UNION ALL
SELECT * FROM "DB"."S"."DELETIONS"`)

	if !q.Star || !q.StarBare {
		t.Errorf("étoile = %+v", q)
	}
	if len(q.From) != 2 {
		t.Errorf("tables = %+v", q.From)
	}
}

// `INSERT INTO cible (a, b) SELECT x, y …` is how a SQL script writes its
// output: the names that come out are the ones in the brackets.
func TestInsertNamesItsOutputColumns(t *testing.T) {
	q := ReadQueryColumns(`
INSERT INTO "DB"."S"."CIBLE" (id, nom)
SELECT client_id, raison_sociale FROM "DB"."S"."CLIENTS"`)

	if len(q.Columns) != 2 || q.Columns[0].Name != "id" || q.Columns[1].Name != "nom" {
		t.Fatalf("colonnes = %+v", q.Columns)
	}
	if q.Columns[0].Sources[0].Column != "client_id" {
		t.Errorf("source de id = %+v", q.Columns[0].Sources)
	}
}

// A Snowflake script that picks its table at run time — a SET, a CALL that
// fills a partition variable, then `FROM IDENTIFIER($t)` — still has one query
// in it, and the table it reads is written in the script.
func TestReadsAScriptThatNamesItsTableThroughASessionVariable(t *testing.T) {
	q := ReadQueryColumns(`ALTER SESSION SET TIMEZONE = 'UTC';
-- DKU_END_STATEMENT
USE DATABASE ${DB};
-- DKU_END_STATEMENT
SET full_table_name = '${RAW_DB}.${RAW_SCHEMA}.B_R_GARAGES';
-- DKU_END_STATEMENT
CALL GET_LATEST_PARTITION($full_table_name, '${RUN_START_DATE}'::DATE)
->> SET year_month_partition = (SELECT GET_LATEST_PARTITION FROM $1)
;
-- DKU_END_STATEMENT
WITH source AS (
    SELECT * FROM IDENTIFIER($full_table_name)
    WHERE dt_partition = $year_month_partition
)
, renamed AS (
    SELECT BLANK_STRING_TO_NULL(garc) AS code_garage, dt_partition
    FROM source
)
SELECT * FROM renamed`)
	if !q.Parsed || q.Star {
		t.Fatalf("lu = %v, étoile = %v (%s)", q.Parsed, q.Star, q.Reason)
	}
	if got := tables(q); got != "B_R_GARAGES" {
		t.Errorf("tables = %q", got)
	}
	if got := origins(q); got != "code_garage <- B_R_GARAGES.garc (calculé)\ndt_partition <- B_R_GARAGES.dt_partition\n" {
		t.Errorf("origines = %q", got)
	}
}

// Snowflake's star modifiers: over a real table the star stays one, without
// the names it gave back; over a CTE they act on the CTE's own list.
func TestReadsTheModifiersOfAStar(t *testing.T) {
	q := ReadQueryColumns(`SELECT * REPLACE (CURRENT_TIMESTAMP() AS built_at) FROM "DKU"."CLIENTS"`)
	if !q.Star || q.StarCarries("built_at") || !q.StarCarries("nom") {
		t.Errorf("REPLACE sur une table : étoile = %v, sauf %v", q.Star, q.StarExcept)
	}
	if got := origins(q); got != "built_at <- (calculé)\n" {
		t.Errorf("REPLACE : origines = %q", got)
	}

	q = ReadQueryColumns(`
		WITH c AS (SELECT client_id, nom, ville, UPPER(code) AS code FROM "DKU"."CLIENTS")
		SELECT * EXCLUDE (ville) RENAME (nom AS nom_client), 1 AS un FROM c`)
	if q.Star {
		t.Errorf("une étoile sur un CTE lu est restée une étoile : %v", q.StarQualifiers)
	}
	want := "client_id <- CLIENTS.client_id\ncode <- CLIENTS.code (calculé)\nnom_client <- CLIENTS.nom\nun <- (calculé)\n"
	if got := origins(q); got != want {
		t.Errorf("EXCLUDE et RENAME sur un CTE :\n%s\nattendait\n%s", got, want)
	}

	q = ReadQueryColumns(`SELECT c.* EXCLUDE ville FROM "DKU"."CLIENTS" c`)
	if !q.Star || q.StarCarries("ville") || len(q.Columns) != 0 {
		t.Errorf("EXCLUDE sans parenthèses : %+v", q)
	}
	q = ReadQueryColumns(`SELECT * ILIKE '%id%' FROM "DKU"."CLIENTS"`)
	if !q.Star || !q.Parsed {
		t.Errorf("ILIKE : %+v", q)
	}
}

// A long chain of CTEs is read to its end, and one that each step reads twice
// is read once per step rather than once per path.
func TestALongChainOfCTEsIsReadToTheTable(t *testing.T) {
	var b strings.Builder
	b.WriteString("WITH c0 AS (SELECT client_id, nom FROM DKU.CLIENTS)")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&b, ", c%d AS (SELECT l.client_id, r.nom FROM c%d l JOIN c%d r ON l.client_id = r.client_id)", i, i-1, i-1)
	}
	b.WriteString(" SELECT client_id, nom FROM c20")

	done := make(chan *QueryColumns, 1)
	go func() { done <- ReadQueryColumns(b.String()) }()
	select {
	case q := <-done:
		if got := origins(q); got != "client_id <- CLIENTS.client_id\nnom <- CLIENTS.nom\n" {
			t.Errorf("origines = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("vingt CTE en losange ne sont pas lus en cinq secondes")
	}
}
