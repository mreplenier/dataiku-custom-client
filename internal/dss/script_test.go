package dss

import "testing"

func TestAScriptKeepsItsSessionStatementsAndLimitsOnlyTheLast(t *testing.T) {
	steps := SplitStatements("SET d = '2026-01-01';\nCREATE TEMPORARY TABLE tmp AS SELECT 1 AS n;\nSELECT n FROM tmp;\nDROP TABLE IF EXISTS tmp;\nSELECT n FROM tmp")
	p, writes, err := PrepareScript(steps, "Snowflake", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := "SET d = '2026-01-01';\nCREATE TEMPORARY TABLE tmp AS SELECT 1 AS n;\nSELECT n FROM tmp;\nDROP TABLE IF EXISTS tmp;\nSELECT * FROM (\nSELECT n FROM tmp\n) dku_apercu LIMIT 101"
	if p.SQL != want || !p.Bounded || len(writes) != 0 {
		t.Fatalf("sent %q bounded=%v writes=%v", p.SQL, p.Bounded, writes)
	}
}

// Nothing is refused: what can change more than the session is named, in
// order, and sent as written when it is asked for.
func TestAScriptNamesWhatChangesMoreThanItsSession(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want []int
	}{
		"insert":          {"INSERT INTO t VALUES (1);\nSELECT 1", []int{1}},
		"persistent":      {"CREATE TABLE t AS SELECT 1;\nSELECT * FROM t", []int{1}},
		"transient":       {"CREATE TRANSIENT TABLE t AS SELECT 1;\nSELECT * FROM t", []int{1}},
		"drop of a real":  {"DROP TABLE t;\nSELECT 1", []int{1}},
		"drop before":     {"DROP TABLE tmp;\nCREATE TEMP TABLE tmp AS SELECT 1;\nSELECT * FROM tmp", []int{1}},
		"hidden in a set": {"SET x = (DELETE FROM t);\nSELECT 1", []int{1}},
		"two of them":     {"DELETE FROM t;\nSELECT 1;\nALTER TABLE t ADD COLUMN c INT;\nSELECT 2", []int{1, 3}},
		"a write last":    {"SET x = 1;\nINSERT INTO t SELECT 1", []int{2}},
	} {
		p, writes, err := PrepareScript(SplitStatements(tc.text), "Snowflake", 100)
		if err != nil {
			t.Errorf("%s: refused: %v", name, err)
			continue
		}
		var got []int
		for _, w := range writes {
			got = append(got, w.Index)
		}
		if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) || (len(got) > 1 && got[1] != tc.want[1]) {
			t.Errorf("%s: writes %v, want %v", name, got, tc.want)
		}
		if name == "a write last" && p.SQL != "SET x = 1;\nINSERT INTO t SELECT 1" {
			t.Errorf("a write is sent as it is, not wrapped: %q", p.SQL)
		}
	}
}

func TestAWordInsideAStringIsNotAWrite(t *testing.T) {
	_, writes, err := PrepareScript(SplitStatements("SET s = 'DELETE';\nSELECT 'DROP' AS w"), "Snowflake", 100)
	if err != nil || len(writes) != 0 {
		t.Fatalf("%v %v", err, writes)
	}
}

// What the console is mostly used for: looking at what is there before writing
// the query. None of it changes anything, so none of it asks first.
func TestTheCataloguesStatementsAreReadsAndNeverAsked(t *testing.T) {
	for _, text := range []string{
		"SHOW TABLES IN SCHEMA ANALYTICS.PUBLIC",
		"USE SCHEMA ANALYTICS.PUBLIC;\nSHOW TABLES",
		"DESCRIBE TABLE ANALYTICS.PUBLIC.CLIENTS",
		"DESC TABLE clients",
		"EXPLAIN SELECT * FROM clients",
		"SHOW GRANTS ON TABLE clients",
		"LIST @stage",
	} {
		p, writes, err := PrepareScript(SplitStatements(text), "Snowflake", 100)
		if err != nil || len(writes) != 0 || !p.Bounded {
			t.Errorf("%q: writes %v bounded %v err %v", text, writes, p.Bounded, err)
		}
	}
	// A look that hides a write is still a write.
	_, writes, _ := PrepareScript(SplitStatements("EXPLAIN INSERT INTO t SELECT 1"), "Snowflake", 100)
	if len(writes) != 1 {
		t.Errorf("an EXPLAIN naming an INSERT must be named: %v", writes)
	}
}
