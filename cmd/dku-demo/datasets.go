package main

// Dataset settings, demo side.
//
// The client can now change what a dataset is — its connection, its table, its
// name — so the demo has to hold those and answer for them. It keeps them the
// way a real instance does: in the dataset's own definition, round-tripped, with
// the connection's name derived from the connection type the flow already gives
// each dataset.
//
// Renaming is the interesting one, and the reason it is here rather than faked:
// DSS rewrites every recipe that reads or writes the dataset, and a demo that
// renamed the object alone would show a flow coming apart at exactly the moment
// the feature is supposed to hold it together.

import (
	"sort"
	"strings"
)

// connectionNames is what a connection of each type is called on this pretend
// instance. A real one names them anything at all; these are named the way a
// team that set them up once would have named them.
var connectionNames = map[string]string{
	"PostgreSQL": "pg_dwh",
	"Snowflake":  "snowflake_prod",
	"S3":         "s3_datalake",
	"Filesystem": "fs_local",
}

// instanceConnections is what the instance answers when asked for its
// connections of one type: a second one beside each the project uses, so that
// a set of datasets has somewhere to be moved to. Keyed the way DSS types a
// connection, which is not always how it types a dataset on it — an S3 dataset
// sits on an "EC2" connection, and asking for "S3" gets nothing, as it does on
// a real instance.
var instanceConnections = map[string][]string{
	"PostgreSQL": {"pg_dwh", "pg_recette"},
	"Snowflake":  {"snowflake_prod", "snowflake_recette"},
	"EC2":        {"s3_datalake"},
	"Filesystem": {"fs_local", "fs_archive"},
}

// datasetDef is one dataset's definition, in the shape DSS answers with.
func (p *project) datasetDef(name string) map[string]any {
	n := p.nodes[name]
	params := map[string]any{"connection": connectionNames[n.DatasetType]}
	switch n.DatasetType {
	case "Filesystem":
		params["path"] = "/data/" + strings.ToLower(name)
	case "S3":
		params["bucket"] = "dku-datalake"
		params["prefix"] = "raw/" + strings.ToLower(name) + "/"
	case "Snowflake":
		// A Snowflake table is addressed by four things, not two, and the panel
		// is built from whatever the definition carries — so the demo has to
		// carry the catalog, or the case that matters most in practice is the
		// one case it never shows.
		params["catalog"] = "ANALYTICS"
		params["schema"] = "DKU"
		params["table"] = strings.ToUpper(name)
	default:
		params["schema"] = "dku"
		params["table"] = name
	}
	if over, ok := p.datasetParams[name]; ok {
		for k, v := range over {
			params[k] = v
		}
	}
	columns := p.columnsOf(name)
	if p.uncomputed[name] {
		columns = nil
	}
	cols := make([]map[string]any, 0, len(columns))
	for _, c := range columns {
		col := map[string]any{"name": c.Name, "type": c.Type}
		if note := p.columnNotes[name][c.Name]; note != "" {
			col["comment"] = note
		}
		cols = append(cols, col)
	}
	// Managed is what the flow already says: a dataset a recipe writes is one
	// DSS owns, a source read from a connection is not.
	managed := len(n.Predecessors) > 0
	return map[string]any{
		"projectKey": "",
		"name":       name,
		"type":       n.DatasetType,
		"managed":    managed,
		"params":     params,
		"tags":       p.datasetTags[name],
		"shortDesc":  p.datasetDesc[name],
		"schema":     map[string]any{"columns": cols},
	}
}

// saveDatasetDef keeps what a save changed, and nothing else: the fields the
// panel edits, read back out of the definition it sent.
func (p *project) saveDatasetDef(name string, def map[string]any) {
	if params, ok := def["params"].(map[string]any); ok {
		over := p.datasetParams[name]
		if over == nil {
			over = map[string]any{}
			p.datasetParams[name] = over
		}
		// Every address field, not the four the single panel shows most: the
		// storage change of a selection sets a catalog or a bucket as readily.
		for _, key := range []string{"connection", "catalog", "database", "project", "bucket", "container",
			"schema", "keyspace", "table", "collection", "index", "topic", "path", "prefix"} {
			if v, ok := params[key]; ok {
				over[key] = v
			}
		}
	}
	// The columns of a schema the client declared from the table. Only a
	// non-empty list: a save of a dataset that declares nothing sends back
	// nothing, and must not turn "never computed" into "computed empty".
	if schema, ok := def["schema"].(map[string]any); ok {
		var cols []column
		items, _ := schema["columns"].([]any)
		for _, item := range items {
			c, _ := item.(map[string]any)
			n, _ := c["name"].(string)
			t, _ := c["type"].(string)
			if n != "" {
				cols = append(cols, column{n, t})
			}
		}
		if len(cols) > 0 {
			p.schemaOverride[name] = cols
			delete(p.uncomputed, name)
		}
	}
	if desc, ok := def["shortDesc"].(string); ok {
		p.datasetDesc[name] = desc
	}
	if raw, ok := def["tags"].([]any); ok {
		tags := make([]string, 0, len(raw))
		for _, t := range raw {
			if s, ok := t.(string); ok && s != "" {
				tags = append(tags, s)
			}
		}
		p.datasetTags[name] = tags
	}
}

// renameDataset moves a dataset and every reference to it, which is the whole
// point of the action: a rename that left the recipes behind would be a rename
// that broke the flow.
func (p *project) renameDataset(oldName, newName string) bool {
	n, ok := p.nodes[oldName]
	if !ok || newName == "" || newName == oldName {
		return false
	}
	if _, taken := p.nodes[newName]; taken {
		return false
	}
	n.Ref, n.Name = newName, newName
	delete(p.nodes, oldName)
	p.nodes[newName] = n

	rename := func(refs []string) []string {
		for i, r := range refs {
			if r == oldName {
				refs[i] = newName
			}
		}
		return refs
	}
	for ref, node := range p.nodes {
		node.Predecessors = rename(node.Predecessors)
		node.Successors = rename(node.Successors)
		p.nodes[ref] = node
	}
	p.order = rename(p.order)
	p.datasets = rename(p.datasets)
	p.datasetIdx = map[string]int{}
	for i, name := range p.datasets {
		p.datasetIdx[name] = i
	}
	if zone, ok := p.zoneOf[oldName]; ok {
		p.zoneOf[newName] = zone
		delete(p.zoneOf, oldName)
	}
	for _, m := range []map[string]string{p.datasetDesc} {
		if v, ok := m[oldName]; ok {
			m[newName] = v
			delete(m, oldName)
		}
	}
	if v, ok := p.schemaOverride[oldName]; ok {
		p.schemaOverride[newName] = v
		delete(p.schemaOverride, oldName)
	}
	if v, ok := p.tables[oldName]; ok {
		p.tables[newName] = v
		delete(p.tables, oldName)
	}
	if v, ok := p.datasetParams[oldName]; ok {
		p.datasetParams[newName] = v
		delete(p.datasetParams, oldName)
	}
	if v, ok := p.datasetTags[oldName]; ok {
		p.datasetTags[newName] = v
		delete(p.datasetTags, oldName)
	}
	// The table follows the name unless someone has set one by hand, the way a
	// managed dataset's table does in DSS.
	if over := p.datasetParams[newName]; over != nil {
		if _, set := over["table"]; !set {
			delete(over, "table")
		}
	}
	return true
}

// connectionsUsed is what the panel suggests: the connections this project's own
// datasets already sit on, most used first.
func (p *project) connectionsUsed() []string {
	count := map[string]int{}
	for _, name := range p.datasets {
		def := p.datasetDef(name)
		params, _ := def["params"].(map[string]any)
		if conn, _ := params["connection"].(string); conn != "" {
			count[conn]++
		}
	}
	out := make([]string, 0, len(count))
	for c := range count {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if count[out[i]] != count[out[j]] {
			return count[out[i]] > count[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}
