package dss

// InputSchema is what the editor can offer to complete about one input of a
// recipe: the dataset's name, the table it is read from as the query has to
// write it, and its declared columns with their types.
//
// Computed here, once per opening of the editor, from definitions the server
// already reads; the page only filters it under the caret.
type InputSchema struct {
	Dataset string   `json:"dataset"`
	Table   string   `json:"table,omitempty"`
	Columns []Column `json:"columns"`

	// Written is the table as the definition names it, variables left in:
	// `${projectKey}_CLIENTS`. A recipe usually spells it that way too, and
	// Table, substituted, no longer reads like it. It is also the only name
	// left when another part of the address needs a variable with no value.
	Written string `json:"written,omitempty"`

	// Note says why a part is missing: no schema declared, or a table name
	// that needs a variable this window cannot resolve.
	Note string `json:"note,omitempty"`
}

// InputSchemas reads the inputs' definitions into what can be completed. An
// input whose definition could not be read is still offered by name.
func InputSchemas(inputs []string, defs map[string]map[string]any, src VarSources) []InputSchema {
	out := make([]InputSchema, 0, len(inputs))
	for _, ref := range inputs {
		in := InputSchema{Dataset: ref, Columns: []Column{}}
		def := defs[ref]
		if def == nil {
			in.Note = "définition illisible"
			out = append(out, in)
			continue
		}
		in.Columns = append(in.Columns, SchemaOf(def)...)
		if len(in.Columns) == 0 {
			in.Note = "aucun schéma déclaré"
		}
		params, _ := def["params"].(map[string]any)
		in.Written = firstString(params, "table")
		if plan, _ := PlanTable(def, src); plan != nil {
			in.Table = plan.Table
		}
		out = append(out, in)
	}
	return out
}
