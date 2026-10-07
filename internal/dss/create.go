package dss

// Creating objects.
//
// Reading a flow, editing a recipe and re-pointing a dataset all start from
// something DSS already holds. Creation does not, and that is the whole
// difficulty: a dataset definition is thirty fields deep, most of them specific
// to one connector, and a client that invented one from a struct of four would
// be writing a dataset that works on the connection it was tested against and
// nowhere else.
//
// So creation follows the same rule as every other write here: **what is sent is
// what a read returned.** A new dataset is built from the definition of a
// dataset that already sits on the target connection, with its identity, its
// history and its data replaced — never from a literal. The project being
// written into is its own documentation of what a working dataset looks like
// there, and it is right by construction on the connectors this client has never
// heard of.
//
// The literal template further down is the fallback for the one case that has no
// sibling to copy: the first dataset a project puts on a connection.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// NewDataset is a dataset about to exist.
type NewDataset struct {
	Name string `json:"name"`

	// Type is the connector — Snowflake, PostgreSQL, S3. Empty means "whatever
	// the connection this lands on already uses", which is the answer in every
	// case where a sibling is found.
	Type string `json:"type"`

	// Storage is the address, in the same shape the settings panel reads and
	// writes: a connection, and then whatever locates a table on it.
	Storage []DatasetField `json:"storage"`

	// Managed says DSS owns the data, not just the definition. True for
	// something a recipe writes, false for a table someone else fills.
	Managed bool `json:"managed"`
}

// NewRecipe is a recipe about to exist.
type NewRecipe struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Inputs  []string `json:"inputs"`
	Outputs []string `json:"outputs"`
	Payload string   `json:"payload"`
}

// NewDerivation is the ordinary way a flow grows: some inputs, an output, and
// the code between them.
type NewDerivation struct {
	Inputs     []string   `json:"inputs"`
	Output     NewDataset `json:"output"`
	RecipeName string     `json:"recipeName"`
	RecipeType string     `json:"recipeType"`
	Payload    string     `json:"payload"`

	// ReuseOutput says the output already exists and is to be written by this
	// recipe rather than created. A real flow does this constantly — filling a
	// table that was declared first, or replacing the recipe that used to write
	// one — and a client that could only ever create the output would be a
	// client you leave to do half the work you came for.
	ReuseOutput bool `json:"reuseOutput"`
}

// CreateDataset creates one dataset and returns its settings as DSS stored them.
//
// The definition is a copy of a dataset already on the target connection, with
// the address and identity replaced. See the file comment for why.
func (c *Client) CreateDataset(ctx context.Context, projectKey string, in NewDataset) (*DatasetSettings, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("nom de dataset vide")
	}
	if err := validName(name); err != nil {
		return nil, err
	}

	def, err := c.newDatasetDef(ctx, projectKey, name, in)
	if err != nil {
		return nil, err
	}
	path := "/projects/" + escape(projectKey) + "/datasets/"
	if err := c.post(ctx, path, nil, def, nil); err != nil {
		return nil, err
	}
	return c.DatasetSettings(ctx, projectKey, name)
}

// newDatasetDef builds the definition to send.
func (c *Client) newDatasetDef(ctx context.Context, projectKey, name string, in NewDataset) (map[string]any, error) {
	connection := fieldValue(in.Storage, "connection")

	def := c.templateFor(ctx, projectKey, connection, in.Type)
	if def == nil {
		// Nothing on this connection in the project — its first dataset, or
		// the first on a new connection: the copy is looked for in the
		// instance's other projects before falling back on a literal.
		def = c.templateElsewhere(ctx, projectKey, connection)
	}
	if def == nil {
		var err error
		def, err = literalTemplate(in, connection)
		if err != nil {
			return nil, err
		}
	}

	def["name"] = name
	def["projectKey"] = projectKey
	def["managed"] = in.Managed
	if in.Type != "" {
		def["type"] = in.Type
	}

	params, _ := def["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
		def["params"] = params
	}
	// The address is written whole here, unlike a save: on an existing dataset a
	// key that is absent means the connector has no such notion, and inventing
	// one would be inventing a field. On a copy it means the sibling left it
	// empty, and the schema someone just typed has to land all the same.
	for _, f := range in.Storage {
		if !known(f.Key) {
			continue
		}
		params[f.Key] = f.Value
	}
	return def, nil
}

// templateFor finds a dataset to copy: one on the same connection first, then
// one of the same connector type, then nothing.
//
// Same connection is what is wanted — the schema, the catalog, the format
// options and the dozen flags that make a dataset readable are properties of the
// connection far more than of the connector. Same type is the consolation prize
// for a project putting its first dataset on a new connection, and it is still a
// much better answer than a literal: it carries that DSS version's own field
// names.
//
// A listing that cannot be read is not an error. It costs the copy, and the
// literal template takes over.
func (c *Client) templateFor(ctx context.Context, projectKey, connection, datasetType string) map[string]any {
	datasets, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return nil
	}
	var sameType map[string]any
	for _, def := range datasets {
		params, _ := def["params"].(map[string]any)
		if params == nil {
			continue
		}
		if connection != "" && firstString(params, "connection") == connection {
			return cleanTemplate(def)
		}
		if sameType == nil && datasetType != "" && firstString(def, "type") == datasetType {
			sameType = def
		}
	}
	if sameType != nil {
		return cleanTemplate(sameType)
	}
	return nil
}

// cleanTemplate strips from a copied definition everything that belonged to the
// dataset it was copied from rather than to the connection it sits on.
//
// Two kinds of thing go. What identifies the original — its name, its
// description, its tags, the version DSS is tracking it at — because a copy that
// kept them would be a second dataset claiming to be the first. And what
// describes its *data* — the declared columns, the partitioning, the metrics
// probes — because the new dataset has no data yet, and a schema copied from a
// neighbour is a lie that the first build would then have to argue with.
func cleanTemplate(def map[string]any) map[string]any {
	out := deepCopy(def)
	for _, key := range []string{
		"name", "shortDesc", "description", "longDesc", "tags", "checklists",
		"versionTag", "creationTag", "metrics", "metricsChecks", "customFields",
		"lastBuiltOn", "objectImgHash",
	} {
		delete(out, key)
	}
	// Not deleted but emptied: DSS reads both, and a definition arriving without
	// them is a definition that has to be repaired at the other end.
	out["schema"] = map[string]any{"columns": []any{}, "userModified": false}
	out["partitioning"] = map[string]any{"dimensions": []any{}}
	return out
}

// literalTemplate is the last resort: the first dataset a project puts on a
// connection has no sibling to copy.
//
// It only knows how to write the two shapes this client can talk about at all —
// a table on a SQL connection, and a file tree — and it refuses anything else
// rather than posting a definition it made up. A refusal here is a dataset that
// has to be created once in DSS; a wrong definition is a dataset that looks
// created and fails at build time.
func literalTemplate(in NewDataset, connection string) (map[string]any, error) {
	if connection == "" {
		return nil, fmt.Errorf("aucune connexion indiquée, et rien à copier dans ce projet")
	}
	if in.Type == "" {
		return nil, fmt.Errorf("type de connexion inconnu pour %s : créez-en un premier dans DSS, les suivants s'en inspireront", connection)
	}
	switch {
	case fieldValue(in.Storage, "table") != "":
		return map[string]any{
			"type":       in.Type,
			"params":     map[string]any{"mode": "table"},
			"formatType": nil,
			"schema":     map[string]any{"columns": []any{}, "userModified": false},
		}, nil
	case fieldValue(in.Storage, "path") != "" || fieldValue(in.Storage, "prefix") != "":
		return map[string]any{
			"type":         in.Type,
			"params":       map[string]any{},
			"formatType":   "csv",
			"formatParams": map[string]any{"style": "excel", "parseHeaderRow": true, "separator": "\t"},
			"schema":       map[string]any{"columns": []any{}, "userModified": false},
		}, nil
	}
	return nil, fmt.Errorf("adresse incomplète : indiquez au moins une table ou un chemin")
}

// CreateRecipe creates a recipe and writes its code.
//
// Two calls, because DSS wants them separate: the creation endpoint takes the
// wiring — what the recipe reads, what it writes, what type it is — and the
// payload goes through the ordinary save afterwards. The save is built on a read
// of the recipe that was just created, which is the same round-trip rule as
// everywhere else and matters here too: DSS fills a new recipe's settings with
// defaults this client has never heard of.
//
// Client-only endpoint: POST /projects/{key}/recipes/ is what the Python
// client's DSSRecipeCreator posts to, and it is absent from the published REST
// reference.
func (c *Client) CreateRecipe(ctx context.Context, projectKey string, in NewRecipe) (string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", fmt.Errorf("nom de recipe vide")
	}
	if err := validName(name); err != nil {
		return "", err
	}
	if in.Type == "" {
		return "", fmt.Errorf("type de recipe vide")
	}
	if len(in.Inputs) == 0 || len(in.Outputs) == 0 {
		return "", fmt.Errorf("une recipe a besoin d'au moins une entrée et une sortie")
	}

	body := map[string]any{
		"recipePrototype": map[string]any{
			"projectKey": projectKey,
			"name":       name,
			"type":       in.Type,
			"inputs":     roleItems(in.Inputs, "deps"),
			"outputs":    roleItems(in.Outputs, ""),
		},
		// Empty on purpose. creationSettings is where DSS is asked to create the
		// outputs as well, and this client creates them itself, one endpoint at a
		// time: a failure then names which half failed, and the dataset that was
		// created is a dataset someone can see.
		"creationSettings": map[string]any{},
	}
	var out struct {
		Name string `json:"name"`
	}
	path := "/projects/" + escape(projectKey) + "/recipes/"
	if err := c.post(ctx, path, nil, body, &out); err != nil {
		return "", err
	}
	if out.Name != "" {
		name = out.Name
	}
	if in.Payload == "" {
		return name, nil
	}

	rp, err := c.Recipe(ctx, projectKey, name)
	if err != nil {
		return name, fmt.Errorf("recipe %s créée, mais sa relecture a échoué: %w", name, err)
	}
	rp.Payload = in.Payload
	if err := c.SaveRecipe(ctx, projectKey, name, rp); err != nil {
		return name, fmt.Errorf("recipe %s créée, mais son code n'a pas été écrit: %w", name, err)
	}
	return name, nil
}

// roleItems builds the inputs/outputs block of a recipe prototype. DSS groups
// them by role — "main" is the one every recipe type has — and each item is a
// reference plus, for inputs, the partition dependencies.
func roleItems(refs []string, deps string) map[string]any {
	items := make([]any, 0, len(refs))
	for _, ref := range refs {
		item := map[string]any{"ref": ref}
		if deps != "" {
			item[deps] = []any{}
		}
		items = append(items, item)
	}
	return map[string]any{"main": map[string]any{"items": items}}
}

// CreateDerivation adds a step to a flow: the dataset it writes, then the recipe
// that writes it.
//
// In that order, and not the other way round, because a recipe pointing at an
// output that does not exist is refused by DSS while a dataset nothing writes is
// merely an empty dataset. If the recipe fails, what is left behind is visible
// on the flow and can be deleted or reused; the reverse would leave a recipe
// that cannot be opened.
//
// With ReuseOutput the first half is a read instead of a write: the dataset is
// looked up rather than created, and nothing about it is touched. Not even its
// address — the caller may well be sending back the address the panel read off
// it, and writing that address again would turn "write into this table" into a
// save nobody asked for.
func (c *Client) CreateDerivation(ctx context.Context, projectKey string, in NewDerivation) (string, string, error) {
	if len(in.Inputs) == 0 {
		return "", "", fmt.Errorf("aucune entrée : une recipe se crée à partir de ce qu'elle lit")
	}
	var settings *DatasetSettings
	var err error
	if in.ReuseOutput {
		settings, err = c.DatasetSettings(ctx, projectKey, strings.TrimSpace(in.Output.Name))
		if err != nil {
			if IsNotFound(err) {
				return "", "", fmt.Errorf("%s n'existe pas : décochez la sortie existante pour la créer", in.Output.Name)
			}
			return "", "", err
		}
	} else {
		out := in.Output
		out.Managed = true
		settings, err = c.CreateDataset(ctx, projectKey, out)
		if err != nil {
			return "", "", err
		}
	}
	name := in.RecipeName
	if name == "" {
		name = "compute_" + settings.Name
	}
	recipe, err := c.CreateRecipe(ctx, projectKey, NewRecipe{
		Name:    name,
		Type:    in.RecipeType,
		Inputs:  in.Inputs,
		Outputs: []string{settings.Name},
		Payload: in.Payload,
	})
	if err != nil {
		return settings.Name, "", err
	}
	return settings.Name, recipe, nil
}

// OutputExists answers whether a name is already a dataset of this project,
// which is what decides between creating the output and writing into it.
func (c *Client) OutputExists(ctx context.Context, projectKey, name string) (bool, error) {
	_, err := c.Dataset(ctx, projectKey, strings.TrimSpace(name))
	if err == nil {
		return true, nil
	}
	if IsNotFound(err) {
		return false, nil
	}
	return false, err
}

// validName keeps a creation to the names DSS accepts for an object. It is not a
// guess at their rules: it is the subset every DSS version agrees on, which is
// what a client should be proposing anyway.
func validName(name string) error {
	if len(name) > 255 {
		return fmt.Errorf("nom trop long")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("caractère interdit dans un nom d'objet : %q — lettres, chiffres, _ - et . seulement", string(r))
		}
	}
	return nil
}

func fieldValue(fields []DatasetField, key string) string {
	for _, f := range fields {
		if f.Key == key {
			return strings.TrimSpace(f.Value)
		}
	}
	return ""
}

// deepCopy detaches a definition from the one it was read out of, so that
// clearing the copy's schema cannot empty the original's.
func deepCopy(in map[string]any) map[string]any {
	raw, err := json.Marshal(in)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}
