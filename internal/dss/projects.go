package dss

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// Project is the summary DSS returns from the project list endpoint.
type Project struct {
	Key        string `json:"projectKey"`
	Name       string `json:"name"`
	OwnerLogin string `json:"ownerLogin"`
	// OwnerName is the owner as people know them; the login is only a badge number.
	OwnerName   string   `json:"ownerDisplayName,omitempty"`
	Description string   `json:"shortDesc"`
	Tags        []string `json:"tags"`
	// ModifiedOn is the project's last modification in epoch milliseconds, read
	// from the versionTag DSS puts on every summary. Zero means the instance did
	// not say, and the interface then shows no date rather than a made-up one.
	ModifiedOn int64 `json:"modifiedOn,omitempty"`
}

// UnmarshalJSON lifts versionTag.lastModifiedOn out of the summary: the rest of
// versionTag is not something this client has a use for.
func (p *Project) UnmarshalJSON(b []byte) error {
	type plain Project
	aux := struct {
		*plain
		VersionTag struct {
			LastModifiedOn int64 `json:"lastModifiedOn"`
		} `json:"versionTag"`
	}{plain: (*plain)(p)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if p.ModifiedOn == 0 {
		p.ModifiedOn = aux.VersionTag.LastModifiedOn
	}
	return nil
}

// ListProjects returns every project the API key can read.
//
// DSS documents no pagination on this endpoint and returns the complete array,
// so there is no cursor to follow.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out []Project
	if err := c.get(ctx, "/projects/", nil, &out); err != nil {
		return nil, err
	}
	// DSS returns creation order; alphabetical is what a picker needs.
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// DuplicateOptions mirrors the body of the project duplication endpoint.
//
// Connection and code-environment remapping are the fields that matter for
// per-developer sandboxes: a sandbox should read the same sources but must not
// write over the shared project's managed datasets.
type DuplicateOptions struct {
	TargetProjectKey    string `json:"targetProjectKey"`
	TargetProjectName   string `json:"targetProjectName,omitempty"`
	TargetProjectFolder string `json:"targetProjectFolderId,omitempty"`

	// DuplicationMode is MINIMAL, SHARING, FULL or NONE. Dataiku documents the
	// accepted values but not their semantics, so this client defaults to
	// MINIMAL — the least data-copying of them — and leaves the choice
	// explicit rather than guessing on the caller's behalf.
	DuplicationMode string `json:"duplicationMode,omitempty"`

	ExportAnalysisModels bool `json:"exportAnalysisModels"`
	ExportSavedModels    bool `json:"exportSavedModels"`
	ExportGitRepository  bool `json:"exportGitRepository"`
	ExportInsightsData   bool `json:"exportInsightsData"`
	ExportUploads        bool `json:"exportUploads"`

	Remapping *Remapping `json:"remapping,omitempty"`
}

// Remapping redirects connections and code environments in the duplicate.
type Remapping struct {
	Connections []RemapEntry `json:"connections,omitempty"`
	CodeEnvs    []RemapEntry `json:"codeEnvs,omitempty"`
}

// RemapEntry maps one source name to a target name.
type RemapEntry struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// DuplicateResult is what the duplication endpoint returns.
type DuplicateResult struct {
	ProjectKey          string `json:"projectKey"`
	TargetProjectKey    string `json:"targetProjectKey"`
	TargetProjectFolder string `json:"targetProjectFolderId"`
}

// Duplicate copies a project into a new project key.
//
// This requires ADMIN on the *source* project — notably not the global
// right to create projects, which is a separate permission. That distinction
// is what decides whether per-branch sandbox projects can be created without
// an administrator's involvement, so callers should surface a 403 here as a
// permission to request rather than as a failure.
func (c *Client) Duplicate(ctx context.Context, projectKey string, opts DuplicateOptions) (*DuplicateResult, error) {
	if opts.DuplicationMode == "" {
		opts.DuplicationMode = "MINIMAL"
	}
	var out DuplicateResult
	path := "/projects/" + escape(projectKey) + "/duplicate/"
	if err := c.post(ctx, path, nil, opts, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RecipeAndPayload is a recipe's settings together with its code.
//
// Payload is a string in the API for both flavours of recipe: the script itself
// for code recipes, and a JSON-encoded blob of type-specific settings for
// visual ones. The mirror writes the two to separate files so that code recipes
// diff line by line.
type RecipeAndPayload struct {
	Recipe  map[string]any `json:"recipe"`
	Payload string         `json:"payload"`
}

// Recipe reads a recipe's settings and payload.
//
// DSS warns that responses may carry attributes beyond the documented ones and
// that a write must be based on an object obtained from the matching read, so
// the settings are kept as a generic map: unmarshalling into a struct would
// silently discard whatever this DSS version happens to add, and writing it
// back would erase those fields.
func (c *Client) Recipe(ctx context.Context, projectKey, name string) (*RecipeAndPayload, error) {
	var out RecipeAndPayload
	path := "/projects/" + escape(projectKey) + "/recipes/" + escape(name)
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SaveRecipe writes a recipe's settings and payload back.
//
// What is written must be what a matching read returned, with only the intended
// change applied: DSS responses carry attributes beyond the documented ones, and
// a write built from a struct rather than from the read would erase whatever
// this DSS version happens to add. Callers get that for free by passing back the
// value Recipe returned.
func (c *Client) SaveRecipe(ctx context.Context, projectKey, name string, rp *RecipeAndPayload) error {
	path := "/projects/" + escape(projectKey) + "/recipes/" + escape(name)
	return c.put(ctx, path, nil, rp, nil)
}

// RenameRecipe changes a recipe's name. A name written into the definition and
// saved would not move the recipe: DSS keeps it under the name in the path, in
// files named after it, and commits the move as "Renamed recipe old to new" —
// the message FollowRenames reads to keep its history in one piece.
//
// Client-only endpoint, the twin of renameDataset: on the project, both names
// in the body. Checked against dataikuapi 15.0.2 (DSSRecipe.rename).
func (c *Client) RenameRecipe(ctx context.Context, projectKey, name, newName string) error {
	newName = strings.TrimSpace(newName)
	if newName == "" || newName == name {
		return fmt.Errorf("nouveau nom vide ou identique")
	}
	if err := validName(newName); err != nil {
		return err
	}
	body := map[string]any{"oldName": name, "newName": newName}
	path := "/projects/" + escape(projectKey) + "/actions/renameRecipe"
	return c.post(ctx, path, nil, body, nil)
}

// codeRecipeTypes are the recipe types whose payload is a script a person wrote
// and can edit as text.
//
// The others — join, group, prepare, sync and the rest of the visual recipes —
// carry a JSON blob of settings in the same field. Handing that to a text editor
// would be handing someone a way to corrupt a recipe with a stray comma, so
// those are shown read-only instead.
var codeRecipeTypes = map[string]bool{
	"python":                true,
	"r":                     true,
	"sql_query":             true,
	"sql_script":            true,
	"hive":                  true,
	"impala":                true,
	"spark_sql_query":       true,
	"pyspark":               true,
	"sparkr":                true,
	"spark_scala":           true,
	"shell":                 true,
	"streaming_spark_scala": true,
	"cpython":               true,
	"julia":                 true,
}

// IsCodeRecipe reports whether a recipe type's payload is editable source code.
//
// The list above is what DSS 12 ships, but recipe types are strings a plugin can
// add to, and every SQL flavour DSS has grown so far has been named after it. A
// type this client has never heard of whose name says sql is far more likely to
// be a query than a settings blob, so it is treated as code — the worst case is
// an editor over text the user can see is not code, which is recoverable, while
// the other way round hides a recipe behind a refusal.
func IsCodeRecipe(recipeType string) bool {
	if codeRecipeTypes[recipeType] {
		return true
	}
	return strings.Contains(strings.ToLower(recipeType), "sql")
}

// Type returns the recipe's type, which decides whether its payload is code.
// It lives in the settings map rather than in a field of its own because the
// whole map is round-tripped verbatim; see Recipe.
func (r *RecipeAndPayload) Type() string {
	if r == nil || r.Recipe == nil {
		return ""
	}
	t, _ := r.Recipe["type"].(string)
	return t
}

// Labels are what the recipe says about itself: its description and its tags,
// the same two fields a dataset's settings carry.
func (r *RecipeAndPayload) Labels() (string, []string) {
	if r == nil || r.Recipe == nil {
		return "", nil
	}
	// Read from DSS the tags are a JSON list; written by SetLabels, a Go one.
	if tags, ok := r.Recipe["tags"].([]string); ok {
		return firstString(r.Recipe, "shortDesc", "description"), tags
	}
	return firstString(r.Recipe, "shortDesc", "description"), stringsOf(r.Recipe["tags"])
}

// SetLabels writes a description and tags into the definition as read, and says
// whether that changed anything: an unchanged save is a commit in the project's
// history for nothing, and is not sent.
func (r *RecipeAndPayload) SetLabels(desc string, tags []string) bool {
	if tags == nil {
		tags = []string{}
	}
	oldDesc, oldTags := r.Labels()
	if oldDesc == desc && strings.Join(oldTags, "\x00") == strings.Join(tags, "\x00") {
		return false
	}
	r.Recipe["shortDesc"] = desc
	r.Recipe["tags"] = tags
	return true
}

// Dataset reads a dataset's full definition, kept as a generic map for the same
// round-tripping reason as Recipe.
func (c *Client) Dataset(ctx context.Context, projectKey, name string) (map[string]any, error) {
	var out map[string]any
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name)
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GitStatus is the working-copy state of a project's internal Git repository.
type GitStatus struct {
	CurrentBranch         string   `json:"currentBranch"`
	Clean                 bool     `json:"clean"`
	HasUncommittedChanges bool     `json:"hasUncommittedChanges"`
	TrackingCount         int      `json:"trackingCount"`
	Added                 []string `json:"added"`
	Changed               []string `json:"changed"`
	Removed               []string `json:"removed"`
	Missing               []string `json:"missing"`
	Modified              []string `json:"modified"`
	Conflicting           []string `json:"conflicting"`
	Untracked             []string `json:"untracked"`
}

// GitStatus reads the project's internal Git state.
//
// This is informational only. The checkout it describes is global to the
// project and shared by every collaborator, which is precisely why this tool
// does not drive branches through it; it is read so the UI can warn when
// someone has left a project on an unexpected branch.
//
// Client-only endpoint: present in Dataiku's Python client from 12.4.2 but
// absent from the published REST reference.
func (c *Client) GitStatus(ctx context.Context, projectKey string) (*GitStatus, error) {
	var out GitStatus
	path := "/projects/" + escape(projectKey) + "/git/status"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Bundle creates an exported bundle on a design node.
func (c *Client) Bundle(ctx context.Context, projectKey, bundleID string) error {
	path := "/projects/" + escape(projectKey) + "/bundles/exported/" + escape(bundleID)
	return c.put(ctx, path, nil, map[string]string{"bundleId": bundleID}, nil)
}

// Column is one field of a dataset's schema.
type Column struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment,omitempty"`
}

// DatasetSchema is a dataset and the columns it holds.
type DatasetSchema struct {
	Name    string   `json:"name"`
	Type    string   `json:"type,omitempty"`
	Columns []Column `json:"columns"`
}

// Schemas returns every dataset in a project with its columns.
//
// One request, not one per dataset: the dataset listing already carries each
// schema, and a project with three hundred datasets would otherwise mean three
// hundred round trips to answer a single search.
//
// A dataset whose schema DSS does not know — an unconfigured external table, a
// dataset never built — comes back with no columns rather than being dropped, so
// that "this dataset has no columns here" stays distinguishable from "this
// dataset does not exist".
func (c *Client) Schemas(ctx context.Context, projectKey string) ([]DatasetSchema, error) {
	defs, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	return schemasOf(defs), nil
}

// schemasOf reads the column index out of a dataset listing, so that the flow,
// which reads that listing anyway, gets it without a request of its own.
func schemasOf(defs []map[string]any) []DatasetSchema {
	out := make([]DatasetSchema, 0, len(defs))
	for _, def := range defs {
		name := firstString(def, "name")
		if name == "" {
			continue
		}
		d := DatasetSchema{Name: name, Type: firstString(def, "type"), Columns: []Column{}}
		schema, _ := def["schema"].(map[string]any)
		items, _ := schema["columns"].([]any)
		for _, item := range items {
			col, ok := item.(map[string]any)
			if !ok {
				continue
			}
			d.Columns = append(d.Columns, Column{
				Name:    firstString(col, "name"),
				Type:    firstString(col, "type"),
				Comment: firstString(col, "comment"),
			})
		}
		out = append(out, d)
	}
	// Alphabetical: the listing order is DSS's own and means nothing to a reader.
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ObjectTypes is what each object of a project is, read from the listings.
//
// The flow graph is supposed to carry this on each node — `recipeType` on a
// recipe, `datasetType` on a dataset — and on the instances probed so far it
// carries neither: a node has a ref, a type that only says dataset-or-recipe,
// and its neighbours. Which left every recipe without its operation, every
// dataset without its connection, the flow comparison with nothing to compare,
// and the code search unable to tell a SQL recipe from a visual one — so it
// indexed nothing at all.
//
// The listings do carry it, one request each, and that is cheap enough to pay
// for every flow. Keyed by bare name and split by kind, because the graph
// spells an object of the current project either way and a recipe may share a
// name with a dataset.
type ObjectTypes struct {
	Recipes  map[string]string
	Datasets map[string]string

	// Details are each dataset's inspector lines, from the same listing the
	// types come from: it carries every definition whole, so reading them
	// costs nothing more than the types already did.
	Details map[string][]model.Detail

	// Schemas is the project's column index, from that same listing. Nil when
	// the listing could not be read, which is not the same as a project with
	// no datasets.
	Schemas []DatasetSchema
}

// RecipeTypes is each recipe of a project and what kind it is. One request.
func (c *Client) RecipeTypes(ctx context.Context, projectKey string) (map[string]string, error) {
	return c.listTypes(ctx, "/projects/"+escape(projectKey)+"/recipes/")
}

func (c *Client) listTypes(ctx context.Context, path string) (map[string]string, error) {
	var raw []map[string]any
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for _, entry := range raw {
		name, kind := firstString(entry, "name"), firstString(entry, "type")
		if name != "" && kind != "" {
			out[name] = kind
		}
	}
	return out, nil
}

// ObjectTypes reads both listings, together.
func (c *Client) ObjectTypes(ctx context.Context, projectKey string) (*ObjectTypes, error) {
	out := &ObjectTypes{Recipes: map[string]string{}, Datasets: map[string]string{}, Details: map[string][]model.Detail{}}
	var recipeErr, datasetErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if m, err := c.RecipeTypes(ctx, projectKey); err != nil {
			recipeErr = err
		} else {
			out.Recipes = m
		}
	}()
	go func() {
		defer wg.Done()
		defs, err := c.ListDatasets(ctx, projectKey)
		if err != nil {
			datasetErr = err
			return
		}
		for _, def := range defs {
			name, kind := firstString(def, "name"), firstString(def, "type")
			if name == "" {
				continue
			}
			if kind != "" {
				out.Datasets[name] = kind
			}
			out.Details[name] = readDatasetSettings(name, def).Details()
		}
		out.Schemas = schemasOf(defs)
	}()
	wg.Wait()

	// Half an answer is worth having: recipes without dataset types still give
	// the chips and the code search.
	if recipeErr != nil && datasetErr != nil {
		return nil, recipeErr
	}
	return out, nil
}

// AttachTypes fills in what the flow graph left empty. Anything it has no entry
// for keeps the empty type it already had, which is how an object that is in
// the flow and not in the listing stays unmarked rather than mislabelled.
func (t *ObjectTypes) AttachTypes(g *model.Graph) {
	if t == nil || g == nil {
		return
	}
	for i := range g.Nodes {
		// An object of another project is not in this project's listing, and
		// a local dataset may share its bare name.
		if g.Nodes[i].Kind == model.KindDataset && !g.Nodes[i].Foreign() {
			if d, ok := t.Details[g.Nodes[i].Name]; ok {
				g.Nodes[i].Details = d
			}
		}
		if g.Nodes[i].SubType != "" {
			continue
		}
		switch g.Nodes[i].Kind {
		case model.KindRecipe:
			g.Nodes[i].SubType = t.Recipes[g.Nodes[i].Name]
		case model.KindDataset:
			g.Nodes[i].SubType = t.Datasets[g.Nodes[i].Name]
		}
	}
}
