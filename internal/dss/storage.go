package dss

// Changing where several datasets live, at once.
//
// The day it is needed is a migration: a connection renamed by the platform
// team, a study moved from the sandbox schema to the shared one, forty tables
// pointed at the recette warehouse before a test campaign. One dataset at a time
// that is forty trips through the settings panel, and the one after the
// twentieth is where a schema gets typed with a missing letter.
//
// It is split like the zone move and the deletion: a plan that reads and writes
// nothing, worked out from the project's listing, then a write of exactly what
// the plan named. The write re-reads each dataset and checks the plan still
// describes it — a field changed in DSS between the two is refused for that
// dataset rather than overwritten.
//
// Two kinds of field, because they mean different things across a set. The
// connection and the containers above the object — catalog, schema, bucket —
// are shared by a set, and are set whole: "these go to dku_rec". The object
// itself — a table, a path — is each dataset's own, and setting forty tables to
// the same name is never what anyone means; it is changed by replacing a part of
// it ("/sandbox/" by "/shared/"), the way such a migration is actually written.

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// StorageEdit is one change asked of every dataset in a set. With Find empty it
// sets the field to Value; with Find, it replaces every occurrence of Find in
// the field by Value.
type StorageEdit struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Find  string `json:"find,omitempty"`
}

// StorageSurvey is what a set of datasets looks like now: which address fields
// they carry and with which values. It is what the panel opens on, before any
// edit is typed.
type StorageSurvey struct {
	// Datasets is how many of the objects asked about are this project's
	// datasets; Others is the rest of the selection — recipes, folders — which
	// a storage change has nothing to say about.
	Datasets int `json:"datasets"`
	Others   int `json:"others"`

	Fields      []StorageFieldSummary `json:"fields"`
	Connections []ConnectionChoice    `json:"connections"`

	// InstanceConnections says whether the instance answered the list of its
	// connections. When it did not — the endpoint is refused to some accounts —
	// the suggestions are this project's, and a connection nothing here uses
	// cannot have its type checked.
	InstanceConnections bool `json:"instanceConnections"`
}

// StorageFieldSummary is one address field across the set.
type StorageFieldSummary struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Wide  bool   `json:"wide,omitempty"`

	// Carried is how many datasets of the set have this field at all. A field
	// carried by three datasets out of ten will only change on those three, and
	// the panel says so next to it.
	Carried int          `json:"carried"`
	Values  []ValueCount `json:"values"`
}

// ValueCount is one value a field takes in the set, and on how many datasets.
type ValueCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// ConnectionChoice is a connection the set could be pointed at.
type ConnectionChoice struct {
	Name string `json:"name"`
	// Type is the connection's kind as a dataset on it is typed, empty when
	// nothing says it.
	Type string `json:"type,omitempty"`
	// Used is how many of the project's datasets already sit on it.
	Used int `json:"used"`
}

// StoragePlan is what the edits would do, dataset by dataset.
type StoragePlan struct {
	StorageSurvey

	Edits     []StorageEdit   `json:"edits"`
	Changing  []StorageChange `json:"changing"`
	Unchanged []StorageSkip   `json:"unchanged"`
	Refused   []StorageSkip   `json:"refused"`

	// Notes are what the plan could not settle or wants said before anything is
	// written: a connection whose type nothing confirms, managed data that will
	// not follow its definition.
	Notes []string `json:"notes"`
}

// StorageChange is one dataset that will change, field by field.
type StorageChange struct {
	Ref     string        `json:"ref"`
	Name    string        `json:"name"`
	Managed bool          `json:"managed,omitempty"`
	Fields  []FieldChange `json:"fields"`

	// Skipped are the edits that do not apply to this one, with why — a schema
	// asked of a dataset whose connector has none.
	Skipped []string `json:"skipped,omitempty"`
}

// FieldChange is one field of one dataset, before and after. From is also what
// the write checks the dataset still holds.
type FieldChange struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// StorageSkip is a dataset the edits leave as it is, and why. Already is the
// quiet case — it is already what was asked.
type StorageSkip struct {
	Ref     string `json:"ref"`
	Name    string `json:"name"`
	Reason  string `json:"reason"`
	Already bool   `json:"already,omitempty"`
}

// StorageWrite is one dataset to change, as a plan named it.
type StorageWrite struct {
	Name   string        `json:"name"`
	Fields []FieldChange `json:"fields"`
}

// StorageResult says how one write went.
type StorageResult struct {
	Name  string `json:"name"`
	Error string `json:"error,omitempty"`
}

// storageField finds the field a key names, among the ones this client shows.
func storageField(key string) (DatasetField, bool) {
	for _, f := range storageFields {
		if f.Key == key {
			return f, true
		}
	}
	return DatasetField{}, false
}

// checkEdits refuses what cannot be meant. A table set whole across a set would
// give forty datasets the same table, so the object fields only take a
// replacement; a container has no "part" anyone would replace, so it is set.
func checkEdits(edits []StorageEdit) ([]StorageEdit, error) {
	out := make([]StorageEdit, 0, len(edits))
	seen := map[string]bool{}
	for _, e := range edits {
		e.Key = strings.TrimSpace(e.Key)
		f, ok := storageField(e.Key)
		if !ok {
			return nil, fmt.Errorf("champ inconnu : %q", e.Key)
		}
		if seen[e.Key] {
			return nil, fmt.Errorf("%s demandé deux fois", f.Label)
		}
		seen[e.Key] = true
		e.Value = strings.TrimSpace(e.Value)
		if f.Wide && f.Key != "connection" {
			if e.Find == "" {
				return nil, fmt.Errorf("%s : indiquez ce qu'il faut remplacer — un même nom donné à tous les datasets ne désignerait qu'un seul objet", f.Label)
			}
		} else if e.Find != "" {
			return nil, fmt.Errorf("%s se remplace en entier", f.Label)
		}
		if e.Key == "connection" && e.Value == "" {
			return nil, fmt.Errorf("une connexion ne peut pas être vide")
		}
		out = append(out, e)
	}
	return out, nil
}

// PlanStorage works out what edits would do to the datasets refs name. Pure:
// defs is the project's dataset listing, and instance is what the instance said
// of its connections, by dataset type — nil, or a type missing from it, when it
// did not say.
//
// With no edits it is the survey alone.
func PlanStorage(g *model.Graph, defs []map[string]any, refs []string, edits []StorageEdit, instance map[string][]string) (*StoragePlan, error) {
	edits, err := checkEdits(edits)
	if err != nil {
		return nil, err
	}
	byName := map[string]map[string]any{}
	// What each connection is, as far as this project shows it: the type of the
	// datasets sitting on it. Two types on one name is possible in a listing
	// that has been edited by hand, and is kept as two.
	connTypes := map[string]map[string]bool{}
	connUsed := map[string]int{}
	for _, def := range defs {
		name := firstString(def, "name")
		if name == "" {
			continue
		}
		byName[name] = def
		params, _ := def["params"].(map[string]any)
		conn := firstString(params, "connection")
		if conn == "" {
			continue
		}
		connUsed[conn]++
		if typ := firstString(def, "type"); typ != "" {
			if connTypes[conn] == nil {
				connTypes[conn] = map[string]bool{}
			}
			connTypes[conn][typ] = true
		}
	}

	plan := &StoragePlan{
		Edits:     edits,
		Changing:  []StorageChange{},
		Unchanged: []StorageSkip{},
		Refused:   []StorageSkip{},
		Notes:     []string{},
	}
	plan.Fields = []StorageFieldSummary{}

	type member struct {
		ref, name string
		def       map[string]any
	}
	var members []member
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		node, ok := g.Node(ref)
		if !ok {
			plan.Refused = append(plan.Refused, StorageSkip{Ref: ref, Name: ref, Reason: "n'est plus dans le flow"})
			continue
		}
		if node.Kind != model.KindDataset {
			plan.Others++
			continue
		}
		if node.ForeignProject != "" {
			plan.Refused = append(plan.Refused, StorageSkip{Ref: ref, Name: node.Name,
				Reason: "appartient au projet " + node.ForeignProject + " : son stockage se règle depuis là-bas"})
			continue
		}
		def := byName[node.Name]
		if def == nil {
			plan.Refused = append(plan.Refused, StorageSkip{Ref: ref, Name: node.Name,
				Reason: "absent de la liste des datasets du projet : sa définition n'a pas pu être lue"})
			continue
		}
		members = append(members, member{ref: ref, name: node.Name, def: def})
	}
	plan.Datasets = len(members)

	// The survey: each field, in the order the address reads, with the values
	// it takes across the set — most frequent first.
	types := map[string]bool{}
	for _, f := range storageFields {
		counts := map[string]int{}
		carried := 0
		for _, m := range members {
			params, _ := m.def["params"].(map[string]any)
			v, ok := params[f.Key].(string)
			if !ok {
				continue
			}
			carried++
			counts[v]++
		}
		if carried == 0 {
			continue
		}
		sum := StorageFieldSummary{Key: f.Key, Label: f.Label, Wide: f.Wide, Carried: carried, Values: []ValueCount{}}
		for v, n := range counts {
			sum.Values = append(sum.Values, ValueCount{Value: v, Count: n})
		}
		sort.Slice(sum.Values, func(i, j int) bool {
			a, b := sum.Values[i], sum.Values[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Value < b.Value
		})
		plan.Fields = append(plan.Fields, sum)
	}
	for _, m := range members {
		if typ := firstString(m.def, "type"); typ != "" {
			types[typ] = true
		}
	}
	plan.Connections, plan.InstanceConnections = connectionChoices(connTypes, connUsed, types, instance)

	if len(edits) == 0 {
		return plan, nil
	}

	unverified := map[string]bool{}
	managed := 0
	for _, m := range members {
		params, _ := m.def["params"].(map[string]any)
		typ := firstString(m.def, "type")
		change := StorageChange{Ref: m.ref, Name: m.name, Fields: []FieldChange{}}
		change.Managed, _ = m.def["managed"].(bool)
		var refusal string
		for _, e := range edits {
			f, _ := storageField(e.Key)
			from, ok := params[e.Key].(string)
			if !ok {
				change.Skipped = append(change.Skipped, "pas de champ « "+strings.ToLower(f.Label)+" » dans sa définition")
				continue
			}
			to := e.Value
			if e.Find != "" {
				if !strings.Contains(from, e.Find) {
					change.Skipped = append(change.Skipped, fmt.Sprintf("« %s » absent de %s", e.Find, from))
					continue
				}
				to = strings.ReplaceAll(from, e.Find, e.Value)
			}
			if to == from {
				continue
			}
			if e.Key == "connection" {
				verdict, why := connectionFits(to, typ, connTypes, instance)
				if verdict == connRefused {
					refusal = why
					break
				}
				if verdict == connUnverified {
					unverified[to] = true
				}
			}
			change.Fields = append(change.Fields, FieldChange{Key: e.Key, Label: f.Label, From: from, To: to})
		}
		switch {
		case refusal != "":
			plan.Refused = append(plan.Refused, StorageSkip{Ref: m.ref, Name: m.name, Reason: refusal})
		case len(change.Fields) > 0:
			if change.Managed {
				managed++
			}
			plan.Changing = append(plan.Changing, change)
		case len(change.Skipped) > 0:
			plan.Unchanged = append(plan.Unchanged, StorageSkip{Ref: m.ref, Name: m.name, Reason: strings.Join(change.Skipped, " · ")})
		default:
			plan.Unchanged = append(plan.Unchanged, StorageSkip{Ref: m.ref, Name: m.name, Reason: "déjà ainsi", Already: true})
		}
	}

	for _, conn := range sortedKeys(unverified) {
		plan.Notes = append(plan.Notes, fmt.Sprintf(
			"%s : type non vérifié — aucun dataset de ce projet n'y est, et l'instance ne l'a pas listée. Si ce n'est pas une connexion du même type que les datasets qui y vont, le premier build échouera.", conn))
	}
	if managed > 0 {
		plan.Notes = append(plan.Notes, fmt.Sprintf(
			"%d dataset%s managé%s : les données déjà écrites restent à l'ancienne adresse, le prochain build écrira à la nouvelle.",
			managed, plural(managed), plural(managed)))
	}
	return plan, nil
}

type connVerdict int

const (
	connConfirmed connVerdict = iota
	connUnverified
	connRefused
)

// connectionFits says whether a dataset of type typ can be put on conn.
//
// Changing a dataset's connection to one of another kind is not a change of
// address: a PostgreSQL definition on a Snowflake connection has the wrong
// params, the wrong type and no catalog, and DSS only finds out at build time.
// So the type is checked, from what is known — and what is not known is said.
func connectionFits(conn, typ string, connTypes map[string]map[string]bool, instance map[string][]string) (connVerdict, string) {
	seen := connTypes[conn]
	if seen[typ] {
		return connConfirmed, ""
	}
	listed := instance[typ]
	for _, name := range listed {
		if name == conn {
			return connConfirmed, ""
		}
	}
	if len(seen) > 0 {
		others := make([]string, 0, len(seen))
		for t := range seen {
			others = append(others, t)
		}
		sort.Strings(others)
		return connRefused, fmt.Sprintf("%s est une connexion %s et ce dataset est %s : changer de type se fait dans DSS",
			conn, strings.Join(others, "/"), firstNonEmpty(typ, "d'un type inconnu"))
	}
	// The instance was asked for every type in the set, so a connection it
	// listed under another one is known to be of that one.
	for _, other := range sortedKeysOf(instance) {
		if other == typ {
			continue
		}
		for _, name := range instance[other] {
			if name == conn {
				return connRefused, fmt.Sprintf("%s est une connexion %s et ce dataset est %s : changer de type se fait dans DSS",
					conn, other, firstNonEmpty(typ, "d'un type inconnu"))
			}
		}
	}
	// An instance that listed connections of this type, and not this one,
	// has answered: it is not one of them.
	if len(listed) > 0 {
		return connRefused, fmt.Sprintf("l'instance ne connaît aucune connexion %s nommée %s", typ, conn)
	}
	return connUnverified, ""
}

// connectionChoices is what the connection field suggests: what the project
// uses, then what the instance lists for the types in the set.
func connectionChoices(connTypes map[string]map[string]bool, used map[string]int, types map[string]bool, instance map[string][]string) ([]ConnectionChoice, bool) {
	byName := map[string]*ConnectionChoice{}
	for name, n := range used {
		c := &ConnectionChoice{Name: name, Used: n}
		if len(connTypes[name]) == 1 {
			for t := range connTypes[name] {
				c.Type = t
			}
		}
		byName[name] = c
	}
	answered := false
	for typ := range types {
		names, ok := instance[typ]
		if !ok {
			continue
		}
		answered = true
		for _, name := range names {
			if byName[name] == nil {
				byName[name] = &ConnectionChoice{Name: name, Type: typ}
			}
		}
	}
	out := make([]ConnectionChoice, 0, len(byName))
	for _, c := range byName {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Used != out[j].Used {
			return out[i].Used > out[j].Used
		}
		return out[i].Name < out[j].Name
	})
	return out, answered
}

// ConnectionNames lists the instance's connections of one type.
//
// Client-only endpoint, as the Python client's list_connections_names() reaches
// it. It is the one connection listing that is not an administrator's — but
// some instances refuse it all the same, and the caller treats a failure as
// "the instance did not say", never as "there are none".
//
// An empty answer is also "did not say": the type asked is a dataset's, and a
// few connectors spell their connection type differently (an S3 dataset sits on
// an "EC2" connection). A project with a dataset of that type has at least one
// connection of it, so an empty list can only mean the spelling missed.
func (c *Client) ConnectionNames(ctx context.Context, typ string) ([]string, error) {
	var out []string
	if err := c.get(ctx, "/connections/get-names", url.Values{"type": {typ}}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// InstanceConnections asks the instance for its connections of each type, in
// parallel. A type it would not answer, or answered empty, is left out.
func (c *Client) InstanceConnections(ctx context.Context, types []string) map[string][]string {
	out := map[string][]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, typ := range types {
		wg.Add(1)
		go func(typ string) {
			defer wg.Done()
			names, err := c.ConnectionNames(ctx, typ)
			if err != nil || len(names) == 0 {
				return
			}
			mu.Lock()
			out[typ] = names
			mu.Unlock()
		}(typ)
	}
	wg.Wait()
	return out
}

// DatasetTypes is the set of types among the datasets refs name, which is what
// InstanceConnections is asked about.
func DatasetTypes(g *model.Graph, defs []map[string]any, refs []string) []string {
	byName := map[string]string{}
	for _, def := range defs {
		byName[firstString(def, "name")] = firstString(def, "type")
	}
	set := map[string]bool{}
	for _, ref := range refs {
		node, ok := g.Node(ref)
		if !ok || node.Kind != model.KindDataset || node.ForeignProject != "" {
			continue
		}
		if t := byName[node.Name]; t != "" {
			set[t] = true
		}
	}
	return sortedKeys(set)
}

// ApplyStorage writes what a plan named, each dataset on a fresh read of its
// definition. The writes go together — the client's own ceiling keeps them
// polite — and each says how it went: DSS has nothing transactional to offer,
// and a batch reported as one failure while half of it went through would be
// the wrong answer.
func (c *Client) ApplyStorage(ctx context.Context, projectKey string, writes []StorageWrite) []StorageResult {
	out := make([]StorageResult, len(writes))
	var wg sync.WaitGroup
	for i, w := range writes {
		out[i].Name = w.Name
		wg.Add(1)
		go func(i int, w StorageWrite) {
			defer wg.Done()
			if err := c.writeStorage(ctx, projectKey, w); err != nil {
				out[i].Error = err.Error()
			}
		}(i, w)
	}
	wg.Wait()
	return out
}

func (c *Client) writeStorage(ctx context.Context, projectKey string, w StorageWrite) error {
	def, err := c.Dataset(ctx, projectKey, w.Name)
	if err != nil {
		return err
	}
	if err := applyFields(def, w.Fields); err != nil {
		return err
	}
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(w.Name)
	return c.put(ctx, path, nil, def, nil)
}

// applyFields replaces the named fields in a definition, after checking each
// still holds what the plan saw. Every field is checked before any is written,
// so a refused dataset is left whole rather than half changed.
func applyFields(def map[string]any, fields []FieldChange) error {
	params, _ := def["params"].(map[string]any)
	if params == nil {
		return fmt.Errorf("définition sans paramètres de stockage")
	}
	for _, f := range fields {
		field, ok := storageField(f.Key)
		if !ok {
			return fmt.Errorf("champ inconnu : %q", f.Key)
		}
		cur, ok := params[f.Key].(string)
		if !ok {
			return fmt.Errorf("pas de champ « %s » dans sa définition", strings.ToLower(field.Label))
		}
		if cur != f.From {
			return fmt.Errorf("modifié depuis le plan : %s vaut maintenant %q", strings.ToLower(field.Label), cur)
		}
	}
	for _, f := range fields {
		params[f.Key] = f.To
	}
	return nil
}

func sortedKeysOf(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
