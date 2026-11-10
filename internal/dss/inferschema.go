package dss

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// A table imported into a project has no recipe upstream, and the recipe is
// what gives a dataset its schema: DSS computes it from the code that writes
// the dataset. Pointed at a table that already exists, the dataset is born with
// no columns, and everything downstream that reads declared columns — the
// draft of the next recipe, the editor's completion, the column trace — finds
// nothing to read. The table is the only place that knows them.

// InferSchema reads the columns of a dataset's table and declares them as its
// schema. It returns the columns written.
//
// The dataset is re-read and written back whole with only its columns replaced,
// like every other write here. A dataset that already declares columns is
// refused: replacing a schema someone computed or edited with whatever the
// table says right now is a decision, not an inference. A column whose type the
// database did not give is refused too — DSS needs a type, and one invented
// here would be believed.
func (c *Client) InferSchema(ctx context.Context, projectKey, name string, src VarSources) ([]Column, error) {
	def, err := c.Dataset(ctx, projectKey, name)
	if err != nil {
		return nil, err
	}
	if len(SchemaOf(def)) > 0 {
		return nil, fmt.Errorf("%s déclare déjà un schéma : il n'est pas remplacé par celui de la table", name)
	}
	plan, why := PlanTable(def, src)
	if plan == nil {
		return nil, fmt.Errorf("%s", why)
	}
	cols, err := c.TableColumns(ctx, projectKey, plan)
	if err != nil {
		return nil, err
	}
	if err := refuseUntyped(cols); err != nil {
		return nil, err
	}
	declared := make([]any, 0, len(cols))
	for _, col := range cols {
		declared = append(declared, map[string]any{"name": col.Name, "type": col.Type})
	}

	schema, _ := def["schema"].(map[string]any)
	if schema == nil {
		schema = map[string]any{"userModified": false}
		def["schema"] = schema
	}
	schema["columns"] = declared
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name)
	if err := c.put(ctx, path, nil, def, nil); err != nil {
		return nil, err
	}
	return cols, nil
}

func refuseUntyped(cols []Column) error {
	var untyped []string
	for _, col := range cols {
		if col.Type == "" {
			untyped = append(untyped, col.Name)
		}
	}
	if len(untyped) > 0 {
		return fmt.Errorf("la base n'a pas donné le type de %s : le schéma n'est pas écrit", strings.Join(untyped, ", "))
	}
	return nil
}

// A table someone else fills changes under its dataset: a column is added
// upstream, and the declared schema — read once, when the dataset was made —
// goes on saying what the table used to be. Reading it again replaces a schema
// that exists, so it is two steps, like every other write here that undoes
// something: what would change is shown, and only that is written.

// SchemaRefresh is what reading a dataset's schema again from its table would
// change. In its columns, here is the table and there the declared schema: "+"
// is a column the table has gained, "-" one it no longer has.
type SchemaRefresh struct {
	Table     string       `json:"table"`
	Columns   []ColumnDiff `json:"columns"`
	Identical bool         `json:"identical"`
	Summary   string       `json:"summary"`

	// Token stands for both schemas as compared. The replace sends it back and
	// is refused if either has changed since, so that what is written is what
	// was on screen and not what the table says a minute later.
	Token string `json:"token"`
}

// ErrSchemaMoved refuses a replace whose comparison is no longer true.
var ErrSchemaMoved = errors.New("le schéma ou la table ont changé depuis la lecture : relire avant de remplacer")

// PreviewSchema compares a dataset's declared schema with its table's.
func (c *Client) PreviewSchema(ctx context.Context, projectKey, name string, src VarSources) (*SchemaRefresh, error) {
	_, _, r, err := c.readSchemaRefresh(ctx, projectKey, name, src)
	return r, err
}

// ReplaceSchema declares the table's columns as the dataset's schema, if the
// comparison token names is still the one that holds. Columns the table and
// the schema share keep everything the schema said about them — a comment, a
// meaning — and take the table's type; the table gives the order.
func (c *Client) ReplaceSchema(ctx context.Context, projectKey, name string, src VarSources, token string) (*SchemaRefresh, error) {
	def, table, r, err := c.readSchemaRefresh(ctx, projectKey, name, src)
	if err != nil {
		return nil, err
	}
	if r.Token != token {
		return nil, ErrSchemaMoved
	}
	if r.Identical {
		return r, nil
	}
	replaceColumns(def, table)
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name)
	if err := c.put(ctx, path, nil, def, nil); err != nil {
		return nil, err
	}
	return r, nil
}

func (c *Client) readSchemaRefresh(ctx context.Context, projectKey, name string, src VarSources) (map[string]any, []Column, *SchemaRefresh, error) {
	def, err := c.Dataset(ctx, projectKey, name)
	if err != nil {
		return nil, nil, nil, err
	}
	// A recipe declares a managed dataset's schema on every build, and would
	// put back over whatever was read here.
	if managed, _ := def["managed"].(bool); managed {
		return nil, nil, nil, fmt.Errorf("%s est managé : son schéma est celui que calcule la recipe qui l'écrit", name)
	}
	plan, why := PlanTable(def, src)
	if plan == nil {
		return nil, nil, nil, fmt.Errorf("%s", why)
	}
	table, err := c.TableColumns(ctx, projectKey, plan)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := refuseUntyped(table); err != nil {
		return nil, nil, nil, err
	}
	declared := SchemaOf(def)
	r := &SchemaRefresh{
		Table:     plan.Table,
		Columns:   lineUpColumns(table, declared),
		Identical: true,
		Token:     schemaToken(declared, table),
	}
	r.Summary = refreshSummary(r.Columns)
	r.Identical = r.Summary == ""
	return def, table, r, nil
}

// refreshSummary says what a replace would change, or nothing when it would
// change nothing.
func refreshSummary(cols []ColumnDiff) string {
	var added, removed, retyped, moved int
	for _, col := range cols {
		switch col.Kind {
		case "+":
			added++
		case "-":
			removed++
		case "~":
			retyped++
		}
		if col.Moved {
			moved++
		}
	}
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	count(added, "colonne ajoutée", "colonnes ajoutées")
	count(removed, "retirée", "retirées")
	count(retyped, "type changé", "types changés")
	count(moved, "déplacée", "déplacées")
	return strings.Join(parts, ", ")
}

func schemaToken(declared, table []Column) string {
	pair := [2][]Column{declared, table}
	raw, _ := json.Marshal(pair)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// replaceColumns puts the table's columns in the definition, keeping the
// schema's own entry for each column it already declares.
func replaceColumns(def map[string]any, table []Column) {
	schema, _ := def["schema"].(map[string]any)
	if schema == nil {
		schema = map[string]any{"userModified": false}
		def["schema"] = schema
	}
	known := map[string]map[string]any{}
	old, _ := schema["columns"].([]any)
	for _, item := range old {
		if col, ok := item.(map[string]any); ok {
			if n := firstString(col, "name"); n != "" {
				known[strings.ToLower(n)] = col
			}
		}
	}
	out := make([]any, 0, len(table))
	for _, col := range table {
		kept, ok := known[strings.ToLower(col.Name)]
		switch {
		case !ok:
			out = append(out, map[string]any{"name": col.Name, "type": col.Type})
		case strings.EqualFold(firstString(kept, "type"), col.Type):
			out = append(out, kept)
		default:
			next := maps.Clone(kept)
			next["type"] = col.Type
			// A length is a property of the old type: a string's, said of
			// what is now a number, would be read as a constraint on it.
			delete(next, "maxLength")
			out = append(out, next)
		}
	}
	schema["columns"] = out
}
