package dss

import (
	"context"
	"fmt"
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
	var untyped []string
	declared := make([]any, 0, len(cols))
	for _, col := range cols {
		if col.Type == "" {
			untyped = append(untyped, col.Name)
		}
		declared = append(declared, map[string]any{"name": col.Name, "type": col.Type})
	}
	if len(untyped) > 0 {
		return nil, fmt.Errorf("la base n'a pas donné le type de %s : le schéma n'est pas écrit", strings.Join(untyped, ", "))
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
