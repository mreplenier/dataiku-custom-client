package dss

import (
	"strings"
	"testing"
)

func testSources() VarSources {
	return VarSources{
		Project:  "SINISTRES",
		Standard: map[string]any{"date_arrete": "2026-06-30", "schema_cible": "DKU_DEV", "seuil": float64(12)},
		Local:    map[string]any{"date_arrete": "2026-09-30", "codes": []any{"A", "B"}},
	}
}

func TestALocalVariableWinsAndSaysWhatItHides(t *testing.T) {
	r := testSources().Lookup("date_arrete")
	if r.Scope != ScopeLocal || r.Value != "2026-09-30" {
		t.Fatalf("got %+v, want the local value", r)
	}
	if len(r.Shadows) != 1 || r.Shadows[0].Scope != ScopeStandard || r.Shadows[0].Value != "2026-06-30" {
		t.Fatalf("shadows = %+v, want the standard value named", r.Shadows)
	}
}

func TestAVariableNobodyDefinesIsUnknownAndSaysWhereItLooked(t *testing.T) {
	src := testSources()
	src.InstanceUnread = "403"
	r := src.Lookup("nulle_part")
	if !r.Unknown || !strings.Contains(r.Note, "d'instance n'ont pas pu être lues") {
		t.Fatalf("got %+v, want unknown with the unread instance said", r)
	}
	src.InstanceUnread = ""
	src.Instance = map[string]any{}
	if r := src.Lookup("nulle_part"); !r.Unknown || !strings.Contains(r.Note, "nulle part") {
		t.Fatalf("got %+v, want unknown everywhere", r)
	}
}

func TestAPartitionVariableHasNoValueBeforeTheBuild(t *testing.T) {
	r := testSources().Lookup("DKU_DST_DATE")
	if r.Scope != ScopePartition || r.Value != "" || r.Unknown {
		t.Fatalf("got %+v", r)
	}
}

func TestProjectKeyIsBuiltIn(t *testing.T) {
	if r := testSources().Lookup("projectKey"); r.Scope != ScopeBuiltin || r.Value != "SINISTRES" {
		t.Fatalf("got %+v", r)
	}
}

func TestValuesThatAreNotTextAreWrittenAsJSONAndSaidSo(t *testing.T) {
	src := testSources()
	if r := src.Lookup("seuil"); r.Value != "12" || r.Note != "" {
		t.Fatalf("number: %+v", r)
	}
	if r := src.Lookup("codes"); r.Value != `["A","B"]` || r.Note == "" {
		t.Fatalf("list: %+v", r)
	}
}

func TestUsedVariablesAreListedOnceWithTheirLines(t *testing.T) {
	sql := "SELECT *\nFROM ${schema_cible}.contrats\nWHERE date_effet <= '${date_arrete}'\n  AND date_maj <= '${date_arrete}' AND x > ${seuil}"
	refs := UsedVariables(sql, testSources())
	if len(refs) != 3 {
		t.Fatalf("got %d refs, want 3: %+v", len(refs), refs)
	}
	if refs[0].Name != "schema_cible" || refs[1].Name != "date_arrete" || refs[2].Name != "seuil" {
		t.Fatalf("order: %+v", refs)
	}
	if got := refs[1].Lines; len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("lines of date_arrete = %v", got)
	}
}

func TestSubstituteRefusesRatherThanRunWithAHole(t *testing.T) {
	out, _, missing := Substitute("WHERE d = '${date_arrete}' AND p = '${DKU_DST_DATE}'", testSources())
	if out != "" || len(missing) != 1 || missing[0] != "DKU_DST_DATE" {
		t.Fatalf("out=%q missing=%v", out, missing)
	}
	out, _, missing = Substitute("FROM ${schema_cible}.t WHERE d = '${date_arrete}'", testSources())
	if len(missing) != 0 || out != "FROM DKU_DEV.t WHERE d = '2026-09-30'" {
		t.Fatalf("out=%q missing=%v", out, missing)
	}
}

func TestResolvedRowsCoverEveryScopeOnce(t *testing.T) {
	rows := ResolvedRows(testSources())
	names := []string{}
	for _, r := range rows {
		names = append(names, r.Name+"="+r.Scope)
	}
	want := "codes=local date_arrete=local schema_cible=standard seuil=standard"
	if strings.Join(names, " ") != want {
		t.Fatalf("rows = %v, want %s", names, want)
	}
}

func TestParseScopeSaysWhereTheJSONBroke(t *testing.T) {
	_, err := ParseScope("{\n  \"a\": 1,\n  \"b\": \n}")
	if err == nil || !strings.Contains(err.Error(), "ligne 4") {
		t.Fatalf("err = %v, want the line", err)
	}
	if _, err := ParseScope(`["a"]`); err == nil {
		t.Fatal("a list is not a scope")
	}
	got, err := ParseScope(`{"n": 12, "s": "x"}`)
	if err != nil || got["n"] != float64(12) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestSameScopeIgnoresLayoutAndOrder(t *testing.T) {
	if !SameScope(`{"a":1,"b":"x"}`, "{\n  \"b\": \"x\",\n  \"a\": 1\n}") {
		t.Fatal("same values, different layout, should be the same scope")
	}
	if SameScope(`{"a":1}`, `{"a":2}`) {
		t.Fatal("different values")
	}
}

func TestScopeTextOfAMissingScopeIsAnEmptyObject(t *testing.T) {
	if got := ScopeText(map[string]any{}, "local"); got != "{}" {
		t.Fatalf("got %q", got)
	}
}

func TestSubstituteExpandsVariablesThatUseVariables(t *testing.T) {
	src := VarSources{Local: map[string]any{
		"db": "${env}_DB", "env": "DEV", "loop_a": "${loop_b}", "loop_b": "${loop_a}", "hole": "${nowhere}_x",
	}}
	out, refs, missing := Substitute("FROM ${db}.t", src)
	if out != "FROM DEV_DB.t" || len(missing) != 0 || len(refs) != 2 {
		t.Fatalf("out=%q refs=%+v missing=%v", out, refs, missing)
	}
	if _, _, missing = Substitute("${hole}", src); len(missing) != 1 || missing[0] != "nowhere" {
		t.Fatalf("missing = %v, want the inner variable named", missing)
	}
	if out, _, missing = Substitute("${loop_a}", src); out != "" || len(missing) == 0 {
		t.Fatalf("a variable that refers to itself must be refused, got %q %v", out, missing)
	}
}

func TestADeclaredInstanceVariableFillsInWhatTheKeyCannotRead(t *testing.T) {
	src := VarSources{
		Standard:       map[string]any{"db": "${snowflake_env}_DB"},
		Declared:       map[string]string{"snowflake_env": "DEV"},
		InstanceUnread: "réservées aux administrateurs",
	}
	out, refs, missing := Substitute("FROM ${db}", src)
	if out != "FROM DEV_DB" || len(missing) != 0 {
		t.Fatalf("out=%q missing=%v", out, missing)
	}
	if refs[1].Name != "snowflake_env" || refs[1].Scope != ScopeDeclared {
		t.Fatalf("refs = %+v, want the declared value named as such", refs)
	}
	src.Instance = map[string]any{"snowflake_env": "PRD"}
	if r := src.Lookup("snowflake_env"); r.Value != "PRD" || len(r.Shadows) != 1 {
		t.Fatalf("a value DSS gave must win: %+v", r)
	}
}
