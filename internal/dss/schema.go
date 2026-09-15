package dss

// Output schemas.
//
// A SQL recipe writes whatever columns its SELECT returns, and DSS does not work
// that out until it is asked to. Its own interface asks on every save — the
// dialog offering to update the output dataset's schema — and a client that
// saves without asking leaves the project in exactly the state that dialog
// exists to prevent: a recipe writing columns its output does not declare. The
// build that follows fails, or worse, succeeds against a stale schema, and from
// a flow view it reads as a build that broke for no reason.
//
// Client-only endpoints: Dataiku's Python client reaches them as
// recipe.compute_schema_updates() and RequiredSchemaUpdates.apply(), and neither
// appears in the published REST reference. Both the read and the write therefore
// hand DSS's own payload back rather than modelling it field by field — the same
// rule the recipe round-trip follows, and for the same reason.

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// SchemaUpdate is one output whose schema no longer matches what the recipe
// writes, and what would change if it were updated.
//
// Added, Removed and Changed are worked out here rather than read from DSS: the
// payload carries the schema the recipe would write, and the list of what is
// wrong with the current one is free text that differs between versions. A
// person deciding whether to accept an update needs the columns, not a message.
type SchemaUpdate struct {
	Object  string   `json:"object"`
	Type    string   `json:"type"` // DATASET, MANAGED_FOLDER…
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
	Changed []string `json:"changed,omitempty"`

	// schema is what DSS said the output should become, passed back untouched
	// when the update is applied. It is not exported: nothing outside this
	// package should be building one.
	schema map[string]any
}

// Empty reports an update that would change nothing. DSS sometimes lists a
// computable whose schema already matches; offering that to someone as a
// decision would be asking them to approve a no-op.
func (u SchemaUpdate) Empty() bool {
	return len(u.Added) == 0 && len(u.Removed) == 0 && len(u.Changed) == 0
}

// OutputSchemaUpdates asks DSS whether a recipe's outputs still declare what the
// recipe writes.
//
// An instance that does not answer this endpoint at all is not an error worth
// showing anyone: the client asked a question it could have skipped, and the
// caller carries on without it. Only a failure that plainly is not "no such
// endpoint" comes back.
func (c *Client) OutputSchemaUpdates(ctx context.Context, projectKey, recipe string) ([]SchemaUpdate, error) {
	var raw map[string]any
	path := "/projects/" + escape(projectKey) + "/recipes/" + escape(recipe) + "/schema-update"
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}

	computables, _ := raw["computables"].([]any)
	out := make([]SchemaUpdate, 0, len(computables))
	for _, item := range computables {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		u := SchemaUpdate{
			Object: firstString(entry, "datasetName", "computableId", "id", "name"),
			Type:   strings.ToUpper(firstString(entry, "type", "computableType")),
		}
		if u.Object == "" {
			continue
		}
		if u.Type == "" {
			u.Type = "DATASET"
		}
		u.schema, _ = entry["newSchema"].(map[string]any)
		if u.schema == nil {
			// Nothing to apply, so nothing to offer.
			continue
		}
		// What the output declares today. Read from the object rather than from
		// the answer, because the answer only carries what it would become.
		var current map[string]any
		if u.Type == "DATASET" {
			if def, err := c.Dataset(ctx, projectKey, u.Object); err == nil {
				current, _ = def["schema"].(map[string]any)
			}
		}
		u.Added, u.Removed, u.Changed = diffColumns(current, u.schema)
		if u.Empty() {
			continue
		}
		out = append(out, u)
	}
	return out, nil
}

// ApplyOutputSchema accepts one update, which is what the dialog's yes does.
//
// dropAndRecreate is DSS's own word for it: a managed table whose columns change
// cannot be altered in place on every connection, so the table is dropped and
// rebuilt empty. That destroys the data currently in it, which is why it is a
// parameter rather than a default — and why the caller that sets it is the one
// that has said so on screen.
func (c *Client) ApplyOutputSchema(ctx context.Context, projectKey, recipe string, u SchemaUpdate, dropAndRecreate bool) error {
	if u.schema == nil {
		return fmt.Errorf("schéma manquant pour %s: l'analyse doit être refaite", u.Object)
	}
	body := map[string]any{
		"computableType":       u.Type,
		"computableId":         u.Object,
		"newSchema":            u.schema,
		"dropAndRecreate":      dropAndRecreate,
		"synchronizeMetastore": true,
	}
	path := "/projects/" + escape(projectKey) + "/recipes/" + escape(recipe) + "/actions/updateOutputSchema"
	return c.post(ctx, path, nil, body, nil)
}

// diffColumns says what changes between two schemas, by name and by type.
func diffColumns(current, next map[string]any) (added, removed, changed []string) {
	was := columnTypes(current)
	will := columnTypes(next)
	for name, typ := range will {
		old, ok := was[name]
		switch {
		case !ok:
			added = append(added, name)
		case !strings.EqualFold(old, typ):
			changed = append(changed, fmt.Sprintf("%s (%s → %s)", name, old, typ))
		}
	}
	for name := range was {
		if _, ok := will[name]; !ok {
			removed = append(removed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	return added, removed, changed
}

func columnTypes(schema map[string]any) map[string]string {
	out := map[string]string{}
	if schema == nil {
		return out
	}
	columns, _ := schema["columns"].([]any)
	for _, item := range columns {
		col, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := col["name"].(string)
		if name == "" {
			continue
		}
		typ, _ := col["type"].(string)
		out[name] = typ
	}
	return out
}

// firstString reads the first of several spellings a payload might use.
func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}
