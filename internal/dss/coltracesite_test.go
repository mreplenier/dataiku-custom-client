package dss

import (
	"strings"
	"testing"
)

func TestASiteIsTheSelectItemAsWritten(t *testing.T) {
	code := "SELECT\n    c.client_id,\n    SUM(k.montant) AS total\nFROM clients c\nJOIN contrats k ON k.id = c.id"
	site := LocateColumn(code, "total")
	if site == nil {
		t.Fatal("pas de site")
	}
	if got := code[site.From:site.To]; got != "SUM(k.montant) AS total" {
		t.Errorf("site = %q", got)
	}
	if site.Line != 3 {
		t.Errorf("ligne = %d", site.Line)
	}
	if len(site.Refs) != 1 || code[site.Refs[0].From:site.Refs[0].To] != "k.montant" {
		t.Errorf("refs = %+v", site.Refs)
	}
}

// The word `total` after AS is an alias; without AS it still is.
func TestASiteDoesNotCountAnAliasAsAColumnRead(t *testing.T) {
	code := "SELECT a + b total FROM t"
	site := LocateColumn(code, "total")
	if site == nil || len(site.Refs) != 2 {
		t.Fatalf("site = %+v", site)
	}
	for _, r := range site.Refs {
		if w := code[r.From:r.To]; w != "a" && w != "b" {
			t.Errorf("ref = %q", w)
		}
	}
}

// Accented text before the column moves byte offsets away from the page's.
func TestASiteIsInUTF16UnitsOfTheCode(t *testing.T) {
	code := "-- éàü « note » 😀\nSELECT nom AS libellé FROM t"
	site := LocateColumn(code, "libellé")
	if site == nil {
		t.Fatal("pas de site")
	}
	// 😀 is two UTF-16 units: the page's offsets count it twice.
	if got := string(utf16Slice(stringsToUTF16(code), site.From, site.To)); got != "nom AS libellé" {
		t.Errorf("site = %q", got)
	}
}

func TestASiteFollowsARecopiedColumnIntoItsCTE(t *testing.T) {
	code := "WITH base AS (\n  SELECT SUM(m) AS total FROM t\n)\nSELECT total AS ca FROM base"
	site := LocateColumn(code, "ca")
	if site == nil {
		t.Fatal("pas de site")
	}
	if got := code[site.From:site.To]; got != "SUM(m) AS total" {
		t.Errorf("le site n'est pas dans la CTE : %q", got)
	}
	if site.Line != 2 {
		t.Errorf("ligne = %d", site.Line)
	}
}

func TestASiteFollowsARenameIntoASubquery(t *testing.T) {
	code := "SELECT x.n AS nb FROM (SELECT COUNT(id) AS n FROM t) x"
	site := LocateColumn(code, "nb")
	if site == nil || code[site.From:site.To] != "COUNT(id) AS n" {
		t.Errorf("site = %+v", site)
	}
}

// A wrapped column is computed where it is wrapped.
func TestASiteStaysOnAnExpressionThatWrapsACTEColumn(t *testing.T) {
	code := "WITH base AS (SELECT SUM(m) AS total FROM t) SELECT ROUND(total, 2) AS ca FROM base"
	site := LocateColumn(code, "ca")
	if site == nil || code[site.From:site.To] != "ROUND(total, 2) AS ca" {
		t.Errorf("site = %+v", site)
	}
}

func TestASiteOfAColumnCarriedByAStarIsTheStar(t *testing.T) {
	code := "SELECT * FROM clients"
	site := LocateColumn(code, "email")
	if site == nil || !site.Star || code[site.From:site.To] != "*" {
		t.Errorf("site = %+v", site)
	}
}

func TestNoSiteForAColumnTheQueryDoesNotWrite(t *testing.T) {
	if site := LocateColumn("SELECT a FROM t", "zz"); site != nil {
		t.Errorf("site inventé : %+v", site)
	}
}

// An INSERT names its columns by position: the site is the item in that place.
func TestASiteInAnInsertIsFoundByPosition(t *testing.T) {
	code := "INSERT INTO cible (a, b) SELECT x, SUM(y) FROM t"
	site := LocateColumn(code, "b")
	if site == nil || code[site.From:site.To] != "SUM(y)" {
		t.Errorf("site = %+v", site)
	}
}

func TestASiteInAUnionIsInTheBranchThatNamesIt(t *testing.T) {
	code := "SELECT a AS k FROM t1 UNION ALL SELECT b FROM t2"
	site := LocateColumn(code, "k")
	if site == nil || code[site.From:site.To] != "a AS k" {
		t.Errorf("site = %+v", site)
	}
}

func TestColumnAtTheCaret(t *testing.T) {
	code := "WITH base AS (SELECT 1 AS un) SELECT a, SUM(b) AS total FROM base"
	caret := strings.Index(code, "SUM") + 2
	name, site := ColumnAt(code, caret)
	if name != "total" || site == nil || code[site.From:site.To] != "SUM(b) AS total" {
		t.Errorf("name = %q site = %+v", name, site)
	}
	// A CTE's column is not a column of the output.
	if name, _ := ColumnAt(code, strings.Index(code, "1 AS")); name != "" {
		t.Errorf("la colonne d'une CTE a été prise pour une colonne de la sortie : %q", name)
	}
}

func stringsToUTF16(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

func utf16Slice(u []uint16, from, to int) []rune {
	var out []rune
	for i := from; i < to; i++ {
		if u[i] >= 0xD800 && u[i] < 0xDC00 && i+1 < to {
			out = append(out, rune(u[i]-0xD800)<<10+rune(u[i+1]-0xDC00)+0x10000)
			i++
			continue
		}
		out = append(out, rune(u[i]))
	}
	return out
}

// Most of a recipe's work is in its CTEs: the caret there is on the output
// column that item ends up in.
func TestColumnAtInACTEIsTheOutputColumnItEndsIn(t *testing.T) {
	code := "WITH base AS (SELECT SUM(m) AS total, k FROM t GROUP BY k)\nSELECT total AS ca, k FROM base"
	name, site := ColumnAt(code, strings.Index(code, "SUM")+1)
	if name != "ca" || site == nil || code[site.From:site.To] != "SUM(m) AS total" {
		t.Errorf("name = %q site = %+v", name, site)
	}
}

func TestColumnAtInACTEReachedByAStarKeepsItsName(t *testing.T) {
	code := "WITH a AS (SELECT SUM(m) AS total FROM t), b AS (SELECT * FROM a)\nSELECT * FROM b"
	name, _ := ColumnAt(code, strings.Index(code, "SUM")+1)
	if name != "total" {
		t.Errorf("name = %q", name)
	}
}

// An item the output does not come from is not guessed at.
func TestColumnAtInACTEThatFeedsNoOutputColumnSaysNothing(t *testing.T) {
	code := "WITH base AS (SELECT SUM(m) AS total, k FROM t GROUP BY k)\nSELECT k FROM base"
	if name, _ := ColumnAt(code, strings.Index(code, "SUM")+1); name != "" {
		t.Errorf("name = %q", name)
	}
}
