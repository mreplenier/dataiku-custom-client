package main

import (
	"strings"
	"testing"

	"dku/internal/dss"
)

// Every query this demo generates, read by the column parser.
//
// It is the best material available for the parser without an instance: a
// hundred and fifty lines of CTEs, window functions, CASE blocks and aligned
// aliases, written to look like something a person wrote rather than like
// something a generator emitted. If it reads these, it reads a real project's.
func TestParserReadsEveryGeneratedQuery(t *testing.T) {
	projects := map[string]*project{
		"SINISTRES":    syntheticProject(1),
		"TARIFICATION": tarificationProject(),
		"RISQUE":       risqueProject(),
	}
	read, skipped := 0, 0
	for key, p := range projects {
		p.settleSchemas()
		for _, ref := range p.order {
			if p.recipeTypes[ref] != "sql_query" {
				continue
			}
			sql := p.payload(ref)
			q := dss.ReadQueryColumns(sql)
			if !q.Parsed {
				t.Errorf("%s/%s illisible: %s", key, ref, q.Reason)
				continue
			}
			read++

			// Every query reads at least one table, and none of them is a CTE
			// that was left unresolved.
			if len(q.From) == 0 && !q.Star {
				t.Errorf("%s/%s ne lit aucune table", key, ref)
			}
			for _, f := range q.From {
				if strings.Contains(f.Table, "(") || f.Table == "" {
					t.Errorf("%s/%s lit une table nommée %q", key, ref, f.Table)
				}
			}

			// And no output column claims a source that is a keyword — the way
			// a parser that is guessing gives itself away.
			for _, c := range q.Columns {
				for _, src := range c.Sources {
					if dss.LooksLikeKeyword(src.Column) {
						t.Errorf("%s/%s : %s prétend venir de %q", key, ref, c.Name, src.Column)
					}
				}
				if c.Name == "" {
					skipped++
				}
			}
		}
	}
	if read < 20 {
		t.Fatalf("seulement %d requêtes lues, le test ne prouve rien", read)
	}
	t.Logf("%d requêtes lues, %d colonnes sans nom lisible", read, skipped)
}

// The two readers in this repository are independent — the demo's own, which
// exists to give a dataset its schema, and the parser, which exists to follow a
// column. They should agree on what a query outputs, and where they do not it is
// worth knowing which.
func TestTheTwoReadersAgreeOnTheOutputColumns(t *testing.T) {
	p := syntheticProject(1)
	p.settleSchemas()

	var checked, agreed int
	for _, ref := range p.order {
		if p.recipeTypes[ref] != "sql_query" {
			continue
		}
		sql := p.payload(ref)
		q := dss.ReadQueryColumns(sql)
		if !q.Parsed || q.Star {
			continue
		}
		mine := map[string]bool{}
		for _, c := range outputColumns(sql) {
			mine[strings.ToLower(c.Name)] = true
		}
		if len(mine) == 0 {
			continue
		}
		checked++
		missing := []string{}
		for _, c := range q.Columns {
			if c.Name != "" && !mine[strings.ToLower(c.Name)] {
				missing = append(missing, c.Name)
			}
		}
		if len(missing) == 0 {
			agreed++
			continue
		}
		t.Errorf("%s : le parseur voit %v que le lecteur de schéma ne voit pas", ref, missing)
	}
	if checked == 0 {
		t.Fatal("aucune requête comparée")
	}
	t.Logf("%d requêtes comparées, %d d'accord", checked, agreed)
}
