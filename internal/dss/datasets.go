package dss

// A dataset's settings.
//
// Reading a flow is one thing; changing what an object *is* — which connection
// it lives on, which table it writes, what it is called — is another, and it is
// the part of DSS people leave the flow view for. So it is here, against the
// documented dataset endpoints, with one rule: everything written back is what
// a read returned, with only the fields someone typed replaced.
//
// That rule matters more on a dataset than anywhere else. A dataset definition
// carries partitioning, format parameters, custom flags and whatever the
// instance's version happens to add; a save built from a struct of the six
// fields this client shows would quietly delete the rest.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"dku/internal/model"
)

// DatasetSettings is the part of a dataset definition this client shows, lifted
// out of the definition map and put back into it on save.
type DatasetSettings struct {
	Name string `json:"name"`
	Type string `json:"type"` // the connection's kind: PostgreSQL, S3, Filesystem…

	// Storage is the address, and it is read from the dataset rather
	// than listed here: what locates a table is not the same from one connection
	// to the next. A Snowflake dataset is a catalog, a schema and a table; a
	// PostgreSQL one has no catalog; a filesystem one has a path and no table at
	// all. A panel built on a fixed list of fields would be missing a field on
	// half the instances and offering an empty one on the other half — so the
	// fields shown are the fields the definition actually carries.
	Storage []DatasetField `json:"storage"`

	ShortDesc string   `json:"shortDesc"`
	Tags      []string `json:"tags"`

	// Managed says whether DSS owns the data as well as the definition. It is
	// not editable and is here to be said out loud: renaming or re-pointing a
	// managed dataset is a different act from doing it to one that only reads a
	// table someone else owns.
	Managed bool `json:"managed"`

	// Columns is the declared schema, shown read-only. It is changed by the
	// recipe that writes the dataset, or read again from its table.
	Columns []DatasetColumn `json:"columns"`

	// ReadsTable says the dataset is a table this client can query itself, so
	// its schema can be read from the database. Said without the variables a
	// table name may use: whether they resolve is answered when it is asked.
	ReadsTable bool `json:"readsTable,omitempty"`
}

// DatasetField is one part of a dataset's address, ready to be put on screen.
type DatasetField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`

	// Wide asks for a field of its own on a row. A table name or a path is long
	// and worth reading whole; a schema or a catalog is a word.
	Wide bool `json:"wide,omitempty"`
}

// storageFields are the params that say *where* a dataset is, in the order they
// read in — the widest container first, the object itself last.
//
// It is a list rather than everything the params carry, because a definition
// also holds how the data is read: modes, quoting, type inference, a dozen flags
// per connection type. Those are settings, not an address, and a panel that
// offered them all would be a worse version of DSS's own form rather than the
// short answer to "where does this live".
var storageFields = []DatasetField{
	// The connection comes first and takes a row of its own: it is what every
	// other field here is relative to, and the only one with suggestions behind
	// it.
	{Key: "connection", Label: "Connexion", Wide: true},
	{Key: "catalog", Label: "Base (catalog)"},
	{Key: "database", Label: "Base"},
	{Key: "project", Label: "Projet"},
	{Key: "bucket", Label: "Bucket"},
	{Key: "container", Label: "Conteneur"},
	{Key: "schema", Label: "Schéma"},
	{Key: "keyspace", Label: "Keyspace"},
	{Key: "table", Label: "Table", Wide: true},
	{Key: "collection", Label: "Collection", Wide: true},
	{Key: "index", Label: "Index", Wide: true},
	{Key: "topic", Label: "Topic", Wide: true},
	{Key: "path", Label: "Chemin", Wide: true},
	{Key: "prefix", Label: "Préfixe", Wide: true},
}

// DatasetColumn is one declared column.
type DatasetColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// DatasetSettings reads one dataset's settings out of its definition.
func (c *Client) DatasetSettings(ctx context.Context, projectKey, name string) (*DatasetSettings, error) {
	def, err := c.Dataset(ctx, projectKey, name)
	if err != nil {
		return nil, err
	}
	return readDatasetSettings(name, def), nil
}

func readDatasetSettings(name string, def map[string]any) *DatasetSettings {
	s := &DatasetSettings{Name: name}
	s.Name = firstString(def, "name")
	if s.Name == "" {
		s.Name = name
	}
	s.Type = firstString(def, "type")
	s.ShortDesc = firstString(def, "shortDesc", "description")
	s.Managed, _ = def["managed"].(bool)
	s.ReadsTable = readsTable(def)
	for _, t := range stringsOf(def["tags"]) {
		s.Tags = append(s.Tags, t)
	}
	if params, ok := def["params"].(map[string]any); ok {
		for _, f := range storageFields {
			v, ok := params[f.Key]
			if !ok {
				continue
			}
			// Present but not a string — a nested object under the same name on
			// some connector — is not an address this panel can edit.
			text, ok := v.(string)
			if !ok {
				continue
			}
			f.Value = text
			s.Storage = append(s.Storage, f)
		}
	}
	if schema, ok := def["schema"].(map[string]any); ok {
		if columns, ok := schema["columns"].([]any); ok {
			for _, item := range columns {
				col, ok := item.(map[string]any)
				if !ok {
					continue
				}
				name := firstString(col, "name")
				if name == "" {
					continue
				}
				s.Columns = append(s.Columns, DatasetColumn{Name: name, Type: firstString(col, "type")})
			}
		}
	}
	return s
}

// SaveDatasetSettings writes the editable fields back into the dataset's own
// definition and saves it.
//
// The definition is re-read here rather than taken from the caller: a save built
// on what the panel was opened with would revert whatever else has changed on
// the dataset since — a tag added from DSS, a partitioning rule, a format
// option — and none of that is visible from where the save was started.
func (c *Client) SaveDatasetSettings(ctx context.Context, projectKey, name string, in *DatasetSettings) error {
	def, err := c.Dataset(ctx, projectKey, name)
	if err != nil {
		return err
	}
	def["shortDesc"] = in.ShortDesc
	def["tags"] = in.Tags

	params, _ := def["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
		def["params"] = params
	}
	// Only the fields the dataset already had are written, and only the ones this
	// client shows. A dataset whose connection has no tables must not come back
	// from a save with a table in its definition — whether the request asking for
	// one came from a stale panel or was written by hand.
	for _, f := range in.Storage {
		if !known(f.Key) {
			continue
		}
		if _, ok := params[f.Key]; !ok {
			continue
		}
		params[f.Key] = f.Value
	}

	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name)
	return c.put(ctx, path, nil, def, nil)
}

// known keeps a save to the addresses this client shows. The body of a request
// is not a source of field names.
func known(key string) bool {
	for _, f := range storageFields {
		if f.Key == key {
			return true
		}
	}
	return false
}

// RenameDataset changes a dataset's name, and with it every reference to it.
//
// This is the one action here that reaches beyond the object: DSS rewrites the
// recipes that read and write the dataset so the flow still holds together,
// which is exactly why it is done through its own endpoint rather than by
// writing a new name into the definition — that would leave a flow full of
// recipes pointing at something that no longer exists.
//
// Client-only endpoint, as the Python client's DSSDataset.rename() reaches it:
// on the project, not on the dataset, with both names in the body. A path
// under /datasets/{name}/ looks as plausible and is answered 404 by DSS.
// Checked against dataikuapi 15.0.2.
func (c *Client) RenameDataset(ctx context.Context, projectKey, name, newName string) error {
	newName = strings.TrimSpace(newName)
	if newName == "" || newName == name {
		return fmt.Errorf("nouveau nom vide ou identique")
	}
	body := map[string]any{"oldName": name, "newName": newName}
	path := "/projects/" + escape(projectKey) + "/actions/renameDataset"
	return c.post(ctx, path, nil, body, nil)
}

// ProjectConnections is the set of connections the project's own datasets sit
// on, with how many use each.
//
// Not the instance's list of connections: that endpoint is an administrator's,
// and most people using this client are not one. What a project already reads
// from is both available to everyone and a better suggestion — a dataset being
// re-pointed almost always moves to a connection the project is using already.
func (c *Client) ProjectConnections(ctx context.Context, projectKey string) ([]string, error) {
	datasets, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	seen := map[string]int{}
	for _, def := range datasets {
		params, _ := def["params"].(map[string]any)
		if params == nil {
			continue
		}
		if name := firstString(params, "connection"); name != "" {
			seen[name]++
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if seen[out[i]] != seen[out[j]] {
			return seen[out[i]] > seen[out[j]]
		}
		return out[i] < out[j]
	})
	return out, nil
}

func stringsOf(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Details are the dataset's inspector lines, **in summary**: the connection,
// and where the data is on it, and what the dataset is for. The rest — tags,
// the storage field by field, whether DSS owns the data — is the settings
// panel's; the inspector answers "what is it, and where", not everything.
//
// Nothing is invented: each line comes from a field the instance returned.
func (s *DatasetSettings) Details() []model.Detail {
	out := []model.Detail{}
	var conn *DatasetField
	var parts []DatasetField
	for i, f := range s.Storage {
		if f.Value == "" {
			continue
		}
		if f.Key == "connection" && conn == nil {
			conn = &s.Storage[i]
			continue
		}
		parts = append(parts, f)
	}
	if conn != nil {
		out = append(out, model.Detail{Label: conn.Label, Value: conn.Value})
	}
	// The parts of the address glued into one line, in the order the server
	// gives them — widest to narrowest. It is the form one pastes into a SQL
	// client or a ticket. The separator follows what is addressed: a dot for a
	// table, a slash for a path, because `bucket.raw/x/` means nothing.
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		dotted := last.Key == "table" || last.Key == "collection" || last.Key == "index" || last.Key == "topic"
		// The label is the narrowest part's when it alone names what is
		// addressed — "Table", "Chemin". Glued with slashes, a bucket and a
		// prefix are neither any more, and the line says "Emplacement".
		label := "Emplacement"
		if len(parts) == 1 || dotted {
			label = last.Label
		}
		sep := "/"
		if dotted {
			sep = "."
		}
		values := make([]string, len(parts))
		for i, p := range parts {
			values[i] = p.Value
		}
		out = append(out, model.Detail{Label: label, Value: strings.Join(values, sep)})
	}
	if s.ShortDesc != "" {
		out = append(out, model.Detail{Label: "Description", Value: s.ShortDesc, Kind: "prose"})
	}
	return out
}
