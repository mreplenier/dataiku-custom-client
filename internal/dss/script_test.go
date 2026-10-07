package dss

import (
	"strings"
	"testing"
)

func TestAScriptKeepsItsSessionStatementsAndLimitsOnlyTheLast(t *testing.T) {
	steps := SplitStatements("SET d = '2026-01-01';\nCREATE TEMPORARY TABLE tmp AS SELECT 1 AS n;\nSELECT n FROM tmp;\nDROP TABLE IF EXISTS tmp;\nSELECT n FROM tmp")
	p, err := PrepareScript(steps, "Snowflake", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := "SET d = '2026-01-01';\nCREATE TEMPORARY TABLE tmp AS SELECT 1 AS n;\nSELECT n FROM tmp;\nDROP TABLE IF EXISTS tmp;\nSELECT * FROM (\nSELECT n FROM tmp\n) dku_apercu LIMIT 101"
	if p.SQL != want || !p.Bounded {
		t.Fatalf("sent %q bounded=%v", p.SQL, p.Bounded)
	}
}

func TestAScriptThatWritesBeyondItsSessionIsNotSent(t *testing.T) {
	for name, text := range map[string]string{
		"insert":          "INSERT INTO t VALUES (1);\nSELECT 1",
		"persistent":      "CREATE TABLE t AS SELECT 1;\nSELECT * FROM t",
		"transient":       "CREATE TRANSIENT TABLE t AS SELECT 1;\nSELECT * FROM t",
		"drop of a real":  "DROP TABLE t;\nSELECT 1",
		"drop before":     "DROP TABLE tmp;\nCREATE TEMP TABLE tmp AS SELECT 1;\nSELECT * FROM tmp",
		"hidden in a set": "SET x = (DELETE FROM t);\nSELECT 1",
		"temp with write": "CREATE TEMP TABLE t AS SELECT 1; \nSELECT 1; DELETE FROM t;\nSELECT 2",
		"alter table":     "ALTER TABLE t ADD COLUMN c INT;\nSELECT 1",
		"call":            "CALL proc();\nSELECT 1",
	} {
		_, err := PrepareScript(SplitStatements(text), "Snowflake", 100)
		if err == nil || !strings.Contains(err.Error(), "rien n'a été lancé") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAScriptNeedsItsLastStatementToBeARead(t *testing.T) {
	_, err := PrepareScript(SplitStatements("SELECT 1;\nSET x = 1"), "Snowflake", 100)
	if err == nil || !strings.Contains(err.Error(), "dernière") {
		t.Fatalf("%v", err)
	}
}

func TestAWordInsideAStringIsNotAWrite(t *testing.T) {
	if _, err := PrepareScript(SplitStatements("SET s = 'DELETE';\nSELECT 'DROP' AS w"), "Snowflake", 100); err != nil {
		t.Fatal(err)
	}
}
