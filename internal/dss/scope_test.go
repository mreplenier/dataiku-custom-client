package dss

import (
	"strings"
	"testing"
)

var scopeInputs = []InputSchema{
	{Dataset: "clients", Table: `"AN"."DKU"."CLIENTS"`, Columns: []Column{
		{Name: "client_id", Type: "bigint"}, {Name: "nom", Type: "string", Comment: "nom complet"}, {Name: "ville", Type: "string"},
	}},
	{Dataset: "contrats", Table: `"AN"."DKU"."CONTRATS"`, Columns: []Column{
		{Name: "contrat_id", Type: "bigint"}, {Name: "client_id", Type: "bigint"}, {Name: "montant", Type: "double"},
	}},
}

// scopeAt asks at the `|` in the text.
func scopeAt(t *testing.T, text, ask string) *Scope {
	t.Helper()
	at := strings.Index(text, "|")
	if at < 0 {
		t.Fatal("no caret in " + text)
	}
	return ScopeAt(ScopeAsk{Text: text[:at] + text[at+1:], Caret: len([]rune(text[:at])), Ask: ask, SQL: true, Inputs: scopeInputs})
}

func columnNames(s *Scope) map[string][]string {
	out := map[string][]string{}
	for _, r := range s.Relations {
		for _, c := range r.Columns {
			out[r.Label] = append(out[r.Label], c.Name)
		}
	}
	return out
}

func tableNames(s *Scope) []string {
	var out []string
	for _, t := range s.Tables {
		out = append(out, t.Kind+":"+t.Name)
	}
	return out
}

func same(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

func TestColumnsAreThoseOfTheTablesTheFromReads(t *testing.T) {
	s := scopeAt(t, "SELECT | FROM clients c", "columns")
	got := columnNames(s)
	if len(got) != 1 || !same(got["clients (c)"], []string{"client_id", "nom", "ville"}) {
		t.Fatalf("got %v", got)
	}
	if s.Open {
		t.Error("a FROM was written, the scope is not open")
	}
}

func TestSeveralTablesAreQualifiedByTheirAlias(t *testing.T) {
	s := scopeAt(t, "SELECT | FROM clients c JOIN contrats k ON c.client_id = k.client_id", "columns")
	if len(s.Relations) != 2 || s.Relations[0].Prefix != "c" || s.Relations[1].Prefix != "k" {
		t.Fatalf("prefixes: %+v", s.Relations)
	}
}

func TestATableWithoutAliasIsQualifiedByItsName(t *testing.T) {
	s := scopeAt(t, `SELECT | FROM "AN"."DKU"."CLIENTS" JOIN contrats USING (client_id)`, "columns")
	if len(s.Relations) != 2 || s.Relations[0].Prefix != `"CLIENTS"` || s.Relations[1].Prefix != "contrats" {
		t.Fatalf("prefixes: %+v", s.Relations)
	}
}

func TestOneTableIsNotQualified(t *testing.T) {
	s := scopeAt(t, "SELECT | FROM clients", "columns")
	if s.Relations[0].Prefix != "" {
		t.Errorf("prefix %q", s.Relations[0].Prefix)
	}
}

func TestWithoutAFromEverythingInReachIsOffered(t *testing.T) {
	s := scopeAt(t, "WITH base AS (SELECT client_id AS id FROM clients)\nSELECT |", "columns")
	if !s.Open {
		t.Fatal("no FROM: the scope is open")
	}
	got := columnNames(s)
	if !same(got["CTE base"], []string{"id"}) || len(got["clients"]) != 3 || len(got["contrats"]) != 3 {
		t.Errorf("got %v", got)
	}
	if len(s.Notes) == 0 {
		t.Error("an open scope says so")
	}
}

func TestACTEHandsOverWhatItSelectsNotWhatItReads(t *testing.T) {
	s := scopeAt(t, `WITH base AS (
    SELECT client_id AS id, UPPER(nom) AS nom_maj, COUNT(*) AS n
    FROM clients GROUP BY 1, 2
)
SELECT | FROM base`, "columns")
	got := columnNames(s)
	if len(got) != 1 || !same(got["CTE base"], []string{"id", "nom_maj", "n"}) {
		t.Fatalf("got %v", got)
	}
	var id, maj ScopeColumn
	for _, c := range s.Relations[0].Columns {
		switch c.Name {
		case "id":
			id = c
		case "nom_maj":
			maj = c
		}
	}
	if id.Type != "bigint" || id.Via != "renommée de client_id" || id.Derived {
		t.Errorf("a rename keeps the type: %+v", id)
	}
	if !maj.Derived || !strings.Contains(maj.Via, "nom") || maj.Type != "" {
		t.Errorf("a computed column is marked, with no type of its own: %+v", maj)
	}
}

func TestAStarThroughACTEFollowsTheLineageToTheInput(t *testing.T) {
	s := scopeAt(t, `WITH a AS (SELECT * FROM clients),
b AS (SELECT a.*, 1 AS un FROM a)
SELECT | FROM b`, "columns")
	got := columnNames(s)
	if !same(got["CTE b"], []string{"client_id", "nom", "ville", "un"}) {
		t.Fatalf("got %v", got)
	}
	if s.Relations[0].Columns[1].Type != "string" {
		t.Errorf("the type travels through two stars: %+v", s.Relations[0].Columns[1])
	}
}

func TestAJoinedCTEAndTableBothAreInScope(t *testing.T) {
	s := scopeAt(t, `WITH tot AS (SELECT client_id, SUM(montant) AS total FROM contrats GROUP BY 1)
SELECT | FROM clients c JOIN tot t ON t.client_id = c.client_id`, "columns")
	got := columnNames(s)
	if !same(got["clients (c)"], []string{"client_id", "nom", "ville"}) || !same(got["CTE tot (t)"], []string{"client_id", "total"}) {
		t.Fatalf("got %v", got)
	}
}

func TestACTEOnlySeesTheOnesDeclaredAboveIt(t *testing.T) {
	text := `WITH a AS (SELECT client_id FROM clients),
b AS (SELECT | FROM a),
c AS (SELECT 1 AS x)
SELECT * FROM b`
	s := scopeAt(t, text, "columns")
	if got := columnNames(s); !same(got["CTE a"], []string{"client_id"}) || len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	s = scopeAt(t, strings.Replace(text, "SELECT | FROM a", "SELECT * FROM |", 1), "tables")
	if want := []string{"cte:a", `input:"AN"."DKU"."CLIENTS"`, `input:"AN"."DKU"."CONTRATS"`}; !same(tableNames(s), want) {
		t.Errorf("tables = %v, want %v", tableNames(s), want)
	}
}

func TestACTEWithTheNameOfAnInputReadsTheInput(t *testing.T) {
	s := scopeAt(t, "WITH clients AS (SELECT client_id FROM clients)\nSELECT | FROM clients", "columns")
	got := columnNames(s)
	if !same(got["CTE clients"], []string{"client_id"}) {
		t.Fatalf("got %v", got)
	}
}

func TestTablesAfterAJoinIncludeTheCTEs(t *testing.T) {
	s := scopeAt(t, `WITH tot AS (SELECT 1 AS x), par_ville AS (SELECT 2 AS y)
SELECT * FROM clients c JOIN |`, "")
	if s.Want != "tables" {
		t.Fatalf("after JOIN a table is meant, got %q", s.Want)
	}
	if want := []string{"cte:tot", "cte:par_ville", `input:"AN"."DKU"."CLIENTS"`, `input:"AN"."DKU"."CONTRATS"`}; !same(tableNames(s), want) {
		t.Errorf("tables = %v", tableNames(s))
	}
}

func TestTheClauseDecidesWhatIsWanted(t *testing.T) {
	for text, want := range map[string]string{
		"SELECT a, | FROM clients":                     "columns",
		"SELECT a FROM |":                              "tables",
		"SELECT a FROM clients, |":                     "tables",
		"SELECT a FROM clients c |":                    "none",
		"SELECT a FROM clients c JOIN contrats |":      "none",
		"SELECT a FROM clients c JOIN contrats k ON |": "columns",
		"SELECT a FROM clients WHERE |":                "columns",
		"SELECT a FROM clients GROUP BY |":             "columns",
		"SELECT a FROM clients c JOIN con|":            "tables",
		"|":                                            "any",
	} {
		if got := scopeAt(t, text, "").Want; got != want {
			t.Errorf("%q: want %q, got %q", text, want, got)
		}
	}
}

func TestAnAliasPrefixKeepsThatTableOnly(t *testing.T) {
	s := scopeAt(t, "SELECT k.| FROM clients c JOIN contrats k ON 1 = 1", "")
	got := columnNames(s)
	if len(got) != 1 || !same(got["contrats (k)"], []string{"contrat_id", "client_id", "montant"}) {
		t.Fatalf("got %v", got)
	}
	if s.Relations[0].Prefix != "" {
		t.Error("the alias is already typed")
	}
}

func TestAPrefixThatNamesNothingIsSaid(t *testing.T) {
	s := scopeAt(t, "SELECT zz.| FROM clients c", "")
	if len(s.Notes) == 0 || len(s.Relations) != 1 {
		t.Errorf("an unplaceable qualifier offers what is in scope and says so: %+v", s)
	}
}

func TestASubqueryInTheFromHandsOverItsOwnColumns(t *testing.T) {
	s := scopeAt(t, "SELECT | FROM (SELECT client_id AS id, ville FROM clients) x", "columns")
	got := columnNames(s)
	if !same(got["sous-requête x"], []string{"id", "ville"}) {
		t.Fatalf("got %v", got)
	}
}

func TestADerivedTableDoesNotSeeTheOuterFrom(t *testing.T) {
	s := scopeAt(t, "SELECT * FROM clients c JOIN (SELECT | FROM contrats) k ON 1 = 1", "columns")
	got := columnNames(s)
	if len(got) != 1 || len(got["contrats"]) != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestACorrelatedSubqueryAlsoSeesTheOuterFrom(t *testing.T) {
	s := scopeAt(t, "SELECT * FROM clients c WHERE EXISTS (SELECT 1 FROM contrats k WHERE k.client_id = |)", "columns")
	got := columnNames(s)
	if len(got["contrats (k)"]) != 3 || len(got["clients (c)"]) != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestWhatCannotBeReadIsSaid(t *testing.T) {
	s := scopeAt(t, `WITH b AS (SELECT client_id, nom + ville FROM clients)
SELECT | FROM b JOIN mystere m ON 1 = 1`, "columns")
	notes := strings.Join(s.Notes, "\n")
	if !strings.Contains(notes, "sans alias") || !strings.Contains(notes, "mystere") {
		t.Errorf("notes: %q", notes)
	}
	if got := columnNames(s); !same(got["CTE b"], []string{"client_id"}) {
		t.Errorf("got %v", got)
	}
}

func TestACTEColumnListRenamesByPosition(t *testing.T) {
	s := scopeAt(t, "WITH r(a, b) AS (SELECT client_id, nom FROM clients)\nSELECT | FROM r", "columns")
	if got := columnNames(s); !same(got["CTE r"], []string{"a", "b"}) {
		t.Errorf("got %v", got)
	}
}

func TestAUnionNamesItsColumnsAfterTheFirstBranch(t *testing.T) {
	s := scopeAt(t, `WITH u AS (SELECT client_id AS k FROM clients UNION ALL SELECT contrat_id FROM contrats)
SELECT | FROM u`, "columns")
	if got := columnNames(s); !same(got["CTE u"], []string{"k"}) {
		t.Errorf("got %v", got)
	}
}

func TestAnUnknownTableBeingTypedIsNotReportedAsUnknown(t *testing.T) {
	s := scopeAt(t, "SELECT a FROM clients c JOIN mys|", "columns")
	for _, n := range s.Notes {
		if strings.Contains(n, "mys") {
			t.Errorf("being typed, not read: %q", n)
		}
	}
}

func TestOnlyTheStatementUnderTheCaretIsRead(t *testing.T) {
	s := scopeAt(t, "WITH x AS (SELECT 1 AS un);\nSELECT | FROM clients", "columns")
	if got := columnNames(s); len(got) != 1 || len(got["clients"]) != 3 {
		t.Errorf("got %v", got)
	}
}

func TestCommentsAndStringsAreNotSyntax(t *testing.T) {
	s := scopeAt(t, "SELECT '(from x)' AS s, -- from nowhere\n | FROM clients /* , contrats */", "columns")
	if got := columnNames(s); len(got) != 1 || len(got["clients"]) != 3 {
		t.Errorf("got %v", got)
	}
}

func TestTheCaretIsAnUTF16Offset(t *testing.T) {
	// An emoji is two UTF-16 units and four bytes.
	text := "-- 😀 é\nSELECT  FROM clients"
	at := strings.Index(text, "SELECT ") + len("SELECT ")
	caret := len(utf16Of(text[:at]))
	s := ScopeAt(ScopeAsk{Text: text, Caret: caret, Ask: "columns", SQL: true, Inputs: scopeInputs})
	if got := columnNames(s); len(got["clients"]) != 3 {
		t.Errorf("got %v", got)
	}
}

func utf16Of(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			out = append(out, 0, 0)
		} else {
			out = append(out, 0)
		}
	}
	return out
}

func TestCodeThatIsNotSQLGetsEveryInput(t *testing.T) {
	s := ScopeAt(ScopeAsk{Text: "df = ", Caret: 5, Ask: "columns", Inputs: scopeInputs})
	if s.Want != "columns" || len(s.Relations) != 2 || len(s.Tables) != 0 {
		t.Errorf("got %+v", s)
	}
	s = ScopeAt(ScopeAsk{Text: "df = ", Caret: 5, Ask: "tables", Inputs: scopeInputs})
	if len(s.Tables) != 2 || len(s.Relations) != 0 {
		t.Errorf("got %+v", s)
	}
}

func TestAnInputWithoutASchemaSaysSo(t *testing.T) {
	in := []InputSchema{{Dataset: "vide", Note: "aucun schéma déclaré"}}
	s := ScopeAt(ScopeAsk{Text: "SELECT  FROM vide", Caret: 7, Ask: "columns", SQL: true, Inputs: in})
	if len(s.Relations) != 0 || len(s.Notes) == 0 {
		t.Errorf("got %+v", s)
	}
}

func TestARecursiveCTENeverLoops(t *testing.T) {
	s := scopeAt(t, `WITH RECURSIVE r AS (SELECT 1 AS n UNION ALL SELECT n + 1 AS n FROM r WHERE n < 5)
SELECT | FROM r`, "columns")
	if got := columnNames(s); !same(got["CTE r"], []string{"n"}) {
		t.Errorf("got %v", got)
	}
}

func TestNestingIsBounded(t *testing.T) {
	text := "WITH a AS (SELECT * FROM a) SELECT | FROM a"
	// a reads the input of that name, which does not exist: said, not looped.
	s := ScopeAt(ScopeAsk{Text: strings.Replace(text, "|", "", 1), Caret: strings.Index(text, "|"), Ask: "columns", SQL: true})
	if len(s.Notes) == 0 {
		t.Errorf("got %+v", s)
	}
}

func TestCTEsInAJoinAreQualifiedByTheirNameOrAlias(t *testing.T) {
	s := scopeAt(t, "WITH a AS (SELECT client_id FROM clients), b AS (SELECT client_id FROM contrats)\nSELECT | FROM a JOIN b x ON a.client_id = x.client_id", "columns")
	if len(s.Relations) != 2 || s.Relations[0].Prefix != "a" || s.Relations[1].Prefix != "x" {
		t.Fatalf("prefixes: %+v", s.Relations)
	}
}

func TestACommaJoinIsQualifiedToo(t *testing.T) {
	s := scopeAt(t, "SELECT | FROM clients c, contrats k", "columns")
	if len(s.Relations) != 2 || s.Relations[0].Prefix != "c" || s.Relations[1].Prefix != "k" {
		t.Fatalf("prefixes: %+v", s.Relations)
	}
}

func TestACorrelatedSubqueryOverOneTableIsNotQualified(t *testing.T) {
	s := scopeAt(t, "SELECT * FROM clients c WHERE EXISTS (SELECT | FROM contrats k)", "columns")
	for _, r := range s.Relations {
		if r.Prefix != "" {
			t.Errorf("%s prefixed %q with no join anywhere", r.Label, r.Prefix)
		}
	}
}

func TestACorrelatedSubqueryUnderAJoinKeepsTheOuterPrefixes(t *testing.T) {
	s := scopeAt(t, "SELECT * FROM clients c JOIN contrats k ON 1=1 WHERE EXISTS (SELECT | FROM contrats z)", "columns")
	if len(s.Relations) != 3 || s.Relations[0].Prefix != "z" {
		t.Fatalf("prefixes: %+v", s.Relations)
	}
}

func TestTheFromsAliasesAreOfferedWithTheTablesAsked(t *testing.T) {
	s := scopeAt(t, `SELECT | FROM "AN"."DKU"."CLIENTS" cl LEFT JOIN contrats AS "ct" ON 1=1`, "tables")
	var got []string
	for _, a := range s.Aliases {
		got = append(got, a.Name)
	}
	if !same(got, []string{"cl", `"ct"`}) {
		t.Fatalf("got %v", got)
	}
	if s.Aliases[0].Target != "CLIENTS" || s.Aliases[1].Target != "contrats" {
		t.Errorf("targets: %+v", s.Aliases)
	}
	if len(s.Relations) != 0 {
		t.Errorf("columns came with the tables: %v", s.Relations)
	}
	// Asking for columns does not carry them.
	if s := scopeAt(t, "SELECT | FROM clients cl", "columns"); len(s.Aliases) != 0 {
		t.Errorf("aliases among the columns: %v", s.Aliases)
	}
	if s := scopeAt(t, "SELECT | FROM clients", "tables"); len(s.Aliases) != 0 {
		t.Errorf("aliases without any: %v", s.Aliases)
	}
}

// The completion writes the columns and the tables an input provides in the case
// asked for. A name in quotes is another name to the database once its case
// changes, and a CTE is what the person wrote: both stay as they are.
func TestRecasingTheScopeLeavesQuotedNamesAndCTEsAlone(t *testing.T) {
	scope := &Scope{
		Tables: []ScopeTable{
			{Kind: "input", Name: "Clients"},
			{Kind: "input", Name: `"DB"."Sc"."Clients"`},
			{Kind: "cte", Name: "Base"},
		},
		Relations: []ScopeRelation{{Columns: []ScopeColumn{{Name: "Client_Id"}, {Name: `"Mixed"`}}}},
	}
	scope.Recase(KeywordsLower)
	var names []string
	for _, tb := range scope.Tables {
		names = append(names, tb.Name)
	}
	cols := scope.Relations[0].Columns
	if got := strings.Join(names, " "); got != `clients "DB"."Sc"."Clients" Base` {
		t.Errorf("tables = %s", got)
	}
	if cols[0].Name != "client_id" || cols[1].Name != `"Mixed"` {
		t.Errorf("columns = %+v", cols)
	}
	scope.Recase(KeywordsUpper)
	if scope.Tables[0].Name != "CLIENTS" || scope.Relations[0].Columns[0].Name != "CLIENT_ID" {
		t.Errorf("upper: %+v", scope)
	}
	scope.Recase(KeywordsKeep)
	if scope.Tables[0].Name != "CLIENTS" {
		t.Errorf("keep changed a name: %+v", scope.Tables)
	}
}

// DSS stores a table as `${projectKey}_CLIENTS` and a recipe reads it under
// that name; the input arrives with its table substituted, which no longer
// reads like what the recipe wrote.
func TestAnInputIsFoundByTheTableNameItsDefinitionWrites(t *testing.T) {
	in := []InputSchema{{
		Dataset: "clients_joined", Table: `"AN"."DKU"."PROJ_CLIENTS_JOINED"`, Written: "${projectKey}_clients_joined",
		Columns: []Column{{Name: "client_id"}, {Name: "nom"}},
	}}
	text := "WITH c AS (SELECT * FROM ${DB}.${SCHEMA}.${projectKey}_clients_joined)\nSELECT | FROM c"
	at := strings.Index(text, "|")
	s := ScopeAt(ScopeAsk{Text: text[:at] + text[at+1:], Caret: at, Ask: "columns", SQL: true, Inputs: in})
	if got := columnNames(s); !same(got["CTE c"], []string{"client_id", "nom"}) || len(s.Notes) != 0 {
		t.Errorf("got %v, notes %v", got, s.Notes)
	}
}

func TestInputSchemasKeepTheTableAsWritten(t *testing.T) {
	def := map[string]any{"type": "Snowflake", "params": map[string]any{
		"connection": "sf", "schema": "DKU", "table": "${projectKey}_CLIENTS",
	}}
	got := InputSchemas([]string{"clients"}, map[string]map[string]any{"clients": def}, VarSources{})
	if got[0].Written != "${projectKey}_CLIENTS" {
		t.Errorf("got %+v", got[0])
	}
}
