package dss

// Reading a dataset's table in its own database.
//
// DSS's data endpoint streams a dataset through DSS: a filter is evaluated in
// DSS as the rows go by, so a rare value makes the whole table cross the wire
// before a hundred rows are found, and nothing can be sorted or counted
// without reading everything. When the dataset is a table on a database DSS
// can query, the same questions are asked of the database instead, through
// DSS's own query API on the dataset's connection — the database prunes,
// sorts and counts, and DSS's rights on the connection still apply.
//
// The SQL is written here, from terms, in a small number of dialects this
// file knows how to quote and limit. Anything outside them — another database,
// a dataset defined by a query, a column type whose comparisons differ from
// one database to the next — is not guessed at: the plan says why it cannot
// be made, and the read goes through DSS's endpoint as before.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// SortKey is a server-side order: one column, either way.
type SortKey struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// ReadSpec is what a read of a dataset asks for beyond its first rows.
type ReadSpec struct {
	Filter []FilterTerm `json:"filter,omitempty"`

	// Columns are the ones to show, in the schema's order; empty is all.
	Columns []string `json:"columns,omitempty"`

	Sort   *SortKey `json:"sort,omitempty"`
	Random bool     `json:"random,omitempty"`
}

// TablePlan is where a dataset's table is and how its database is spoken to.
type TablePlan struct {
	Target QueryTarget `json:"target"`

	// Table is the quoted, qualified name, variables substituted.
	Table   string `json:"table"`
	dialect string
	schema  []Column
}

// sqlDialects are the databases whose quoting, limit, null ordering and
// random order this file writes. Kept short on purpose: each one is a promise
// that the query sent is the query meant.
var sqlDialects = map[string]string{
	"snowflake":  "limit",
	"postgresql": "limit",
	"redshift":   "limit",
	"greenplum":  "limit",
	"oracle":     "rownum",
	"sqlserver":  "top",
}

// SchemaOf is a dataset definition's declared columns.
func SchemaOf(def map[string]any) []Column {
	var out []Column
	for _, c := range readDatasetSettings("", def).Columns {
		out = append(out, Column{Name: c.Name, Type: c.Type})
	}
	return out
}

// readsTable is the part of PlanTable that needs no variables.
func readsTable(def map[string]any) bool {
	if _, ok := sqlDialects[strings.ToLower(firstString(def, "type"))]; !ok {
		return false
	}
	params, _ := def["params"].(map[string]any)
	if mode := firstString(params, "mode"); mode != "" && mode != "table" {
		return false
	}
	return firstString(params, "connection") != "" && firstString(params, "table") != ""
}

// PlanTable works out how to query a dataset's table directly, or why it
// cannot be done. The reason is meant to be shown: it is why the read went
// through DSS instead.
func PlanTable(def map[string]any, src VarSources) (*TablePlan, string) {
	typ := firstString(def, "type")
	dialect := strings.ToLower(typ)
	if _, ok := sqlDialects[dialect]; !ok {
		return nil, fmt.Sprintf("un dataset %s ne s'interroge pas directement ici", nonEmpty(typ, "de type inconnu"))
	}
	params, _ := def["params"].(map[string]any)
	if mode := firstString(params, "mode"); mode != "" && mode != "table" {
		return nil, "ce dataset est défini par une requête, pas par une table"
	}
	conn := firstString(params, "connection")
	if conn == "" || firstString(params, "table") == "" {
		return nil, "la définition ne nomme pas de table"
	}
	var parts []string
	for _, key := range []string{"catalog", "schema", "table"} {
		v := firstString(params, key)
		if v == "" {
			continue
		}
		text, _, missing := Substitute(v, src)
		if len(missing) > 0 {
			why := fmt.Sprintf("le %s de la table utilise ${%s}, sans valeur ici", key, strings.Join(missing, "}, ${"))
			if src.InstanceUnread != "" {
				why += " (les variables d'instance n'ont pas pu être lues : " + src.InstanceUnread + ")"
			}
			return nil, why
		}
		if dialect == "oracle" && key == "catalog" {
			continue
		}
		parts = append(parts, quoteIdent(text))
	}
	return &TablePlan{
		Target:  QueryTarget{Connection: conn, Type: typ},
		Table:   strings.Join(parts, "."),
		dialect: dialect,
		schema:  SchemaOf(def),
	}, ""
}

// TableColumns asks the table itself what columns it has, for a dataset
// whose definition declares none — a table pointed at and never read by DSS,
// whose schema was never computed. One query that reads a single row; the
// columns come from the query's own schema, or from the header when the
// instance did not send one, typed as nothing rather than as a guess.
//
// The plan takes the answer as its schema, so filters, sorts and counts on
// that dataset work against the table's real columns.
func (c *Client) TableColumns(ctx context.Context, projectKey string, p *TablePlan) ([]Column, error) {
	sql, err := p.Select(ReadSpec{}, nil, 0)
	if err != nil {
		return nil, err
	}
	header, _, _, schema, err := c.queryRows(ctx, projectKey, p.Target, sql, 0)
	if err != nil {
		return nil, err
	}
	if len(schema) == 0 {
		for _, h := range header {
			schema = append(schema, Column{Name: h})
		}
	}
	if len(schema) == 0 {
		return nil, fmt.Errorf("la table %s n'a rendu aucune colonne", p.Table)
	}
	p.schema = schema
	return schema, nil
}

// quoteSQL is a string literal. A backslash is refused rather than written:
// Snowflake and Redshift read it as an escape and PostgreSQL does not, and a
// literal that means two things is not sent.
func quoteSQL(s string) (string, error) {
	if strings.Contains(s, `\`) {
		return "", fmt.Errorf("une valeur contient une barre oblique inverse, que les bases ne lisent pas toutes de la même façon")
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
}

// likeEscape escapes LIKE's wildcards with '!', which no dialect here treats
// specially inside a literal.
func likeEscape(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// textType is a declared type whose comparisons read the same in every
// dialect here. A date compared to a string literal, or a boolean, does not:
// such a term keeps the read on DSS's side.
func textType(t string) bool {
	return strings.EqualFold(t, "string") || t == ""
}

// Where writes the terms as a WHERE condition, or says why it cannot.
func (p *TablePlan) Where(terms []FilterTerm) (string, error) {
	types := map[string]string{}
	for _, c := range p.schema {
		types[c.Name] = c.Type
	}
	var parts []string
	for _, t := range terms {
		if t.Op == "search" {
			cond, err := p.searchSQL(t.Value)
			if err != nil {
				return "", err
			}
			parts = append(parts, cond)
			continue
		}
		typ, known := types[t.Column]
		if !known {
			return "", fmt.Errorf("la colonne %s n'est pas dans le schéma du dataset", t.Column)
		}
		numeric := numericType(typ)
		if t.Op == "in" {
			lits := make([]string, len(t.Values))
			for i, v := range t.Values {
				if numeric {
					n, err := parseNumber(v)
					if err != nil {
						return "", fmt.Errorf("%s est numérique : « %s » n'est pas un nombre", t.Column, v)
					}
					lits[i] = strconv.FormatFloat(n, 'f', -1, 64)
					continue
				}
				lit, err := quoteSQL(v)
				if err != nil {
					return "", err
				}
				lits[i] = lit
			}
			if len(lits) == 0 {
				return "", fmt.Errorf("aucune valeur à chercher dans %s", t.Column)
			}
			if !numeric && !textType(typ) {
				return "", fmt.Errorf("%s est de type %s, que les bases ne comparent pas toutes de la même façon", t.Column, typ)
			}
			parts = append(parts, fmt.Sprintf("%s IN (%s)", quoteIdent(t.Column), strings.Join(lits, ", ")))
			continue
		}
		if !numeric && !textType(typ) {
			return "", fmt.Errorf("%s est de type %s, que les bases ne comparent pas toutes de la même façon", t.Column, typ)
		}
		if _, ok := opOf(t.Op, numeric); !ok {
			return "", fmt.Errorf("l'opérateur %q ne s'applique pas à la colonne %s", t.Op, t.Column)
		}
		col := quoteIdent(t.Column)
		switch t.Op {
		case "empty":
			if numeric || p.dialect == "oracle" {
				// Oracle stores '' as NULL: the second half would be a
				// comparison with NULL, which is never true.
				parts = append(parts, col+" IS NULL")
			} else {
				parts = append(parts, fmt.Sprintf("(%s IS NULL OR %s = '')", col, col))
			}
			continue
		case "nonempty":
			if numeric || p.dialect == "oracle" {
				parts = append(parts, col+" IS NOT NULL")
			} else {
				parts = append(parts, fmt.Sprintf("(%s IS NOT NULL AND %s <> '')", col, col))
			}
			continue
		}
		if numeric {
			n, err := parseNumber(t.Value)
			if err != nil {
				return "", fmt.Errorf("%s est numérique : « %s » n'est pas un nombre", t.Column, t.Value)
			}
			lit := strconv.FormatFloat(n, 'f', -1, 64)
			if t.Op == "ne" {
				parts = append(parts, fmt.Sprintf("(%s <> %s OR %s IS NULL)", col, lit, col))
			} else {
				parts = append(parts, fmt.Sprintf("%s %s %s", col, sqlSymbol[t.Op], lit))
			}
			continue
		}
		switch t.Op {
		case "eq", "ne":
			lit, err := quoteSQL(t.Value)
			if err != nil {
				return "", err
			}
			if t.Op == "eq" {
				parts = append(parts, fmt.Sprintf("%s = %s", col, lit))
			} else {
				parts = append(parts, fmt.Sprintf("(%s <> %s OR %s IS NULL)", col, lit, col))
			}
		case "contains":
			lit, err := quoteSQL("%" + likeEscape(strings.ToLower(t.Value)) + "%")
			if err != nil {
				return "", err
			}
			parts = append(parts, fmt.Sprintf("LOWER(%s) LIKE %s ESCAPE '!'", col, lit))
		case "starts":
			lit, err := quoteSQL(likeEscape(t.Value) + "%")
			if err != nil {
				return "", err
			}
			parts = append(parts, fmt.Sprintf("%s LIKE %s ESCAPE '!'", col, lit))
		}
	}
	return strings.Join(parts, " AND "), nil
}

var sqlSymbol = map[string]string{"eq": "=", "gt": ">", "ge": ">=", "lt": "<", "le": "<="}

func (p *TablePlan) searchSQL(value string) (string, error) {
	lit, err := quoteSQL("%" + likeEscape(strings.ToLower(value)) + "%")
	if err != nil {
		return "", err
	}
	var ors []string
	for _, c := range p.schema {
		if strings.EqualFold(c.Type, "string") {
			ors = append(ors, fmt.Sprintf("LOWER(%s) LIKE %s ESCAPE '!'", quoteIdent(c.Name), lit))
		}
	}
	if len(ors) == 0 {
		return "", fmt.Errorf("aucune colonne texte où chercher")
	}
	return "(" + strings.Join(ors, " OR ") + ")", nil
}

// Select writes the read: the columns asked for, the filter, the order, and
// at most limit+1 rows — one more than shown, to know whether there are more.
func (p *TablePlan) Select(spec ReadSpec, columns []string, limit int) (string, error) {
	where, err := p.Where(spec.Filter)
	if err != nil {
		return "", err
	}
	list := "*"
	if len(columns) > 0 {
		q := make([]string, len(columns))
		for i, c := range columns {
			q[i] = quoteIdent(c)
		}
		list = strings.Join(q, ", ")
	}
	body := "FROM " + p.Table
	if where != "" {
		body += "\nWHERE " + where
	}
	switch {
	case spec.Random:
		body += "\nORDER BY " + p.random()
	case spec.Sort != nil:
		col := quoteIdent(spec.Sort.Column)
		dir := "ASC"
		if spec.Sort.Desc {
			dir = "DESC"
		}
		// Empty cells last both ways, as on screen; NULLS LAST is not
		// SQL Server's, a CASE is everyone's.
		body += fmt.Sprintf("\nORDER BY CASE WHEN %s IS NULL THEN 1 ELSE 0 END, %s %s", col, col, dir)
	}
	n := limit + 1
	switch sqlDialects[p.dialect] {
	case "top":
		return fmt.Sprintf("SELECT TOP %d %s\n%s", n, list, body), nil
	case "rownum":
		return fmt.Sprintf("SELECT * FROM (\nSELECT %s\n%s\n) WHERE ROWNUM <= %d", list, body, n), nil
	}
	return fmt.Sprintf("SELECT %s\n%s\nLIMIT %d", list, body, n), nil
}

// Count writes the number of rows that pass the filter.
func (p *TablePlan) Count(filter []FilterTerm) (string, error) {
	where, err := p.Where(filter)
	if err != nil {
		return "", err
	}
	sql := "SELECT COUNT(*) AS dku_lignes FROM " + p.Table
	if where != "" {
		sql += "\nWHERE " + where
	}
	return sql, nil
}

func (p *TablePlan) random() string {
	switch p.dialect {
	case "oracle":
		return "DBMS_RANDOM.VALUE"
	case "sqlserver":
		return "NEWID()"
	}
	return "RANDOM()"
}

// TableCount runs the plan's count and reads its one value.
func (c *Client) TableCount(ctx context.Context, projectKey string, p *TablePlan, filter []FilterTerm) (int64, string, error) {
	sql, err := p.Count(filter)
	if err != nil {
		return 0, "", err
	}
	res, err := c.RunQuery(ctx, projectKey, p.Target, PreparedQuery{SQL: sql, Bounded: true}, 1)
	if err != nil {
		return 0, sql, err
	}
	if len(res.Rows) != 1 || len(res.Rows[0]) < 1 {
		return 0, sql, fmt.Errorf("le comptage n'a pas rendu une seule valeur")
	}
	n, err := strconv.ParseInt(strings.TrimSpace(res.Rows[0][0]), 10, 64)
	if err != nil {
		return 0, sql, fmt.Errorf("le comptage a rendu « %s », qui n'est pas un nombre", res.Rows[0][0])
	}
	return n, sql, nil
}
