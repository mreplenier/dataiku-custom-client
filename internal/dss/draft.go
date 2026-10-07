package dss

// The draft.
//
// Creating a recipe in DSS is four dialogs — a type, an input, an output, a
// connection — and at the end of them an empty editor, which is where the work
// actually starts. Every one of those answers is already knowable from the flow:
// what the inputs are, what connection the project computes onto, what the
// output will be called, and what a query over those columns looks like.
//
// So the client answers them itself and hands over the result to be corrected.
// The draft is not a guess at what someone wants to write; it is the boilerplate
// they would have typed before they could start writing, and it is proposed in
// full so that the first interesting keystroke is the first keystroke.
//
// It is computed here rather than in the browser for the same reason the layout
// is: everything it needs — every dataset's columns, every address, the
// project's habits — is one listing away from this process and several round
// trips away from the page.

import (
	"context"
	"fmt"
	"strings"
)

// Draft is a creation proposed, ready to be edited and sent back.
type Draft struct {
	// Kind is "recipe" — inputs, an output and code between them — or "dataset",
	// a table this project does not compute.
	Kind string `json:"kind"`

	Inputs []string `json:"inputs,omitempty"`

	// Name and Storage describe the dataset that will be created, in the same
	// shape the settings panel shows: a name, and an address whose fields are
	// whatever this connector actually uses.
	Name    string         `json:"name"`
	Type    string         `json:"type,omitempty"`
	Storage []DatasetField `json:"storage"`

	RecipeName string `json:"recipeName,omitempty"`
	RecipeType string `json:"recipeType,omitempty"`
	Payload    string `json:"payload,omitempty"`

	// Note is what the draft could not work out, said plainly: a join key it had
	// to invent, a dataset whose columns it has never seen. Empty when there is
	// nothing to warn about.
	Note string `json:"note,omitempty"`

	// Connections are the connections to offer for the address, most used
	// first, when the project has none of its own to offer: its first
	// dataset is proposed from what the instance's other projects use.
	Connections []string `json:"connections,omitempty"`
}

// DraftDerivation proposes the whole of a new step of the flow from its inputs.
func (c *Client) DraftDerivation(ctx context.Context, projectKey string, inputs []string) (*Draft, error) {
	inputs = uniqueNames(inputs)
	if len(inputs) == 0 {
		return nil, fmt.Errorf("aucune entrée : une recipe se crée à partir de ce qu'elle lit")
	}
	known, order, err := c.projectDatasets(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	for _, in := range inputs {
		if known[in] == nil {
			return nil, fmt.Errorf("%s n'est pas un dataset de ce projet", in)
		}
	}

	name := uniqueName(proposedName(inputs), known)
	d := &Draft{
		Kind:       "recipe",
		Inputs:     inputs,
		Name:       name,
		RecipeName: "compute_" + name,
	}

	// Where computed tables go, learnt from where this project's computed tables
	// already are — not from where the inputs are read. A project that reads six
	// source systems and writes one warehouse would otherwise have every new
	// dataset proposed on whichever source happened to be selected first.
	home := outputHome(known, order, inputs)
	if home != nil {
		d.Type = home.Type
		d.Storage = addressFor(home, name)
	}

	if sqlCapable(known, inputs) {
		d.RecipeType = "sql_query"
		d.Payload, d.Note = sqlDraft(d.RecipeName, known, inputs)
	} else {
		d.RecipeType = "python"
		d.Payload, d.Note = pythonDraft(known, inputs, name)
	}
	return d, nil
}

// DraftDataset proposes a table this project does not compute: the connection it
// is most likely to be on, and the shape of an address there.
//
// With a connection named, the address is modelled on a dataset of that
// connection — the fields a table on a database has are not those of a file
// on a bucket, and the form has to follow the connection picked.
func (c *Client) DraftDataset(ctx context.Context, projectKey, connection string) (*Draft, error) {
	known, order, err := c.projectDatasets(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	d := &Draft{Kind: "dataset"}
	if connection != "" {
		on := func(s *DatasetSettings) bool { return fieldValue(s.Storage, "connection") == connection }
		home := busiest(known, order, on)
		from := projectKey
		if home == nil {
			home, from, _ = homeElsewhere(filterConnection(c.datasetsElsewhere(ctx, projectKey), connection))
		}
		if home == nil {
			d.Note = "Aucun dataset sur " + connection + " à copier, ni ici ni dans les autres projets lisibles : il se crée une première fois dans DSS."
			return d, nil
		}
		d.Type = home.Type
		d.Storage = addressFor(home, "")
		if from != projectKey {
			d.Note = "Adresse calquée sur " + from + "." + home.Name + ", un dataset de " + connection + " dans un autre projet."
		}
		return d, nil
	}
	home := sourceHome(known, order)
	if home == nil {
		// The first dataset of the project: modelled on the instance's other
		// projects, and created as a copy of one of their datasets on the
		// connection chosen (see templateElsewhere).
		elsewhere, from, conns := homeElsewhere(c.datasetsElsewhere(ctx, projectKey))
		d.Connections = conns
		if elsewhere == nil {
			d.Note = "Ni ce projet ni les autres projets lisibles de l'instance n'ont de dataset à copier : le premier se crée dans DSS."
			return d, nil
		}
		d.Type = elsewhere.Type
		d.Storage = addressFor(elsewhere, "")
		d.Note = "Premier dataset du projet : l'adresse est calquée sur " + from + "." + elsewhere.Name + ", et la définition sera copiée d'un dataset de la connexion choisie dans un autre projet."
		return d, nil
	}
	d.Type = home.Type
	d.Storage = addressFor(home, "")
	return d, nil
}

// projectDatasets reads the project once and keeps both the settings by name and
// the order DSS listed them in, which is the order they were created.
func (c *Client) projectDatasets(ctx context.Context, projectKey string) (map[string]*DatasetSettings, []string, error) {
	defs, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return nil, nil, err
	}
	known := make(map[string]*DatasetSettings, len(defs))
	order := make([]string, 0, len(defs))
	for _, def := range defs {
		name := firstString(def, "name")
		if name == "" {
			continue
		}
		known[name] = readDatasetSettings(name, def)
		order = append(order, name)
	}
	return known, order, nil
}

// outputHome picks the dataset whose address a new output should be modelled on.
//
// The most-used connection among the datasets this project *computes*, because
// that is the one it computes onto. Falling back, in order, to the most-used
// connection of all, and then to the first input — a project of six datasets has
// no habits to read, and the input is at least somewhere that exists.
func outputHome(known map[string]*DatasetSettings, order, inputs []string) *DatasetSettings {
	if home := busiest(known, order, func(s *DatasetSettings) bool { return s.Managed }); home != nil {
		return home
	}
	if home := busiest(known, order, func(s *DatasetSettings) bool { return true }); home != nil {
		return home
	}
	return known[inputs[0]]
}

// sourceHome is the same question for a dataset nobody computes: the most-used
// connection among the ones nobody computes.
func sourceHome(known map[string]*DatasetSettings, order []string) *DatasetSettings {
	if home := busiest(known, order, func(s *DatasetSettings) bool { return !s.Managed }); home != nil {
		return home
	}
	return busiest(known, order, func(s *DatasetSettings) bool { return true })
}

// busiest returns a dataset sitting on the connection most of the matching ones
// sit on. Ties go to the connection whose datasets were created first, which is
// stable across calls where a map iteration would not be.
func busiest(known map[string]*DatasetSettings, order []string, keep func(*DatasetSettings) bool) *DatasetSettings {
	count := map[string]int{}
	first := map[string]*DatasetSettings{}
	rank := map[string]int{}
	for i, name := range order {
		s := known[name]
		if s == nil || !keep(s) {
			continue
		}
		conn := fieldValue(s.Storage, "connection")
		if conn == "" {
			continue
		}
		count[conn]++
		if _, seen := first[conn]; !seen {
			first[conn] = s
			rank[conn] = i
		}
	}
	best := ""
	for conn := range count {
		switch {
		case best == "":
		case count[conn] > count[best]:
		case count[conn] == count[best] && rank[conn] < rank[best]:
		default:
			continue
		}
		best = conn
	}
	if best == "" {
		return nil
	}
	return first[best]
}

// addressFor copies a neighbour's address and puts the new object at it: the
// same connection, the same catalog and schema, its own table.
//
// The table name follows the neighbour's spelling rather than the dataset's. A
// Snowflake warehouse written in upper case and a Postgres one in lower case are
// both conventions someone chose, and a client that ignored them would be the
// reason a schema has one table shouting among two hundred.
func addressFor(home *DatasetSettings, name string) []DatasetField {
	out := make([]DatasetField, 0, len(home.Storage))
	for _, f := range home.Storage {
		switch f.Key {
		case "table", "collection", "index", "topic":
			f.Value = matchCase(f.Value, name)
		case "path", "prefix":
			f.Value = replaceLast(f.Value, name)
		}
		out = append(out, f)
	}
	return out
}

// matchCase spells name the way model is spelt.
func matchCase(model, name string) string {
	if name == "" {
		return ""
	}
	letters, upper := 0, 0
	for _, r := range model {
		if r >= 'a' && r <= 'z' {
			letters++
		}
		if r >= 'A' && r <= 'Z' {
			letters++
			upper++
		}
	}
	if letters > 0 && upper == letters {
		return strings.ToUpper(name)
	}
	return strings.ToLower(name)
}

// replaceLast puts name where the neighbour's own last path segment was, so a
// new file lands beside the others rather than at the root of the bucket.
func replaceLast(path, name string) string {
	if name == "" {
		return path
	}
	i := strings.LastIndex(strings.TrimSuffix(path, "/"), "/")
	if i < 0 {
		return name
	}
	return path[:i+1] + name
}

// sqlCapable reports whether every input is a table a query can name. A flow
// that reads a CSV and a Parquet file is a flow whose first recipe is code.
func sqlCapable(known map[string]*DatasetSettings, inputs []string) bool {
	for _, in := range inputs {
		s := known[in]
		if s == nil || fieldValue(s.Storage, "table") == "" {
			return false
		}
	}
	return true
}

// proposedName names the output after what it is made of, in DSS's own habit:
// the first input, and what happened to it.
func proposedName(inputs []string) string {
	base := inputs[0]
	if i := strings.LastIndex(base, "."); i >= 0 {
		base = base[i+1:] // a foreign input arrives as PROJECTKEY.name
	}
	if len(inputs) > 1 {
		return base + "_joined"
	}
	return base + "_prepared"
}

func uniqueName(name string, known map[string]*DatasetSettings) string {
	if _, taken := known[name]; !taken {
		return name
	}
	for i := 2; i < 100; i++ {
		candidate := fmt.Sprintf("%s_%d", name, i)
		if _, taken := known[candidate]; !taken {
			return candidate
		}
	}
	return name
}

func uniqueNames(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, name := range in {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// ---- the queries ----

// maxDraftColumns caps what a draft spells out. A SELECT of four hundred columns
// is not a starting point, it is a wall — and the dataset they came from is
// almost always about to be cut down to a dozen anyway.
const maxDraftColumns = 40

// sqlDraft writes the query. It returns the code and whatever it had to guess.
func sqlDraft(recipe string, known map[string]*DatasetSettings, inputs []string) (string, string) {
	var b strings.Builder
	var notes []string

	single := len(inputs) == 1
	alias := aliases(inputs, single)

	fmt.Fprintf(&b, "-- %s\n--\n", recipe)
	b.WriteString("-- Brouillon : les colonnes déclarées des entrées, telles qu'elles sont\n")
	b.WriteString("-- aujourd'hui. Tout est à couper, rien n'est à garder par défaut.\n")

	// The SELECT list. The first input brings its columns; the others bring the
	// ones that are not already there, because a join's shared key is the same
	// column twice and no SQL engine will accept it under one name.
	seen := map[string]bool{}
	items := make([]string, 0, maxDraftColumns)
	truncated := false
	for _, in := range inputs {
		s := known[in]
		if len(s.Columns) == 0 {
			notes = append(notes, fmt.Sprintf("%s ne déclare aucune colonne (jamais construit ?) : la requête la lit en entier", in))
			items = append(items, qualify(alias[in], "*", single))
			continue
		}
		for _, col := range s.Columns {
			if seen[col.Name] {
				continue
			}
			seen[col.Name] = true
			if len(items) >= maxDraftColumns {
				truncated = true
				break
			}
			items = append(items, qualify(alias[in], col.Name, single))
		}
	}
	if truncated {
		notes = append(notes, fmt.Sprintf("les colonnes sont coupées à %d : ajoutez les manquantes", maxDraftColumns))
	}

	b.WriteString("SELECT\n")
	for i, item := range items {
		b.WriteString("        " + item)
		if i < len(items)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}

	// The FROM, and then one LEFT JOIN per further input, each against the first:
	// a chain is the shape a fan of lookups has, and the alternative — guessing
	// which input joins to which other — would be guessing twice.
	first := known[inputs[0]]
	if single {
		fmt.Fprintf(&b, "FROM    %s\n", tableRef(first, inputs[0]))
	} else {
		fmt.Fprintf(&b, "FROM        %s AS %s\n", tableRef(first, inputs[0]), alias[inputs[0]])
	}
	for _, in := range inputs[1:] {
		s := known[in]
		key := joinKey(first, s)
		fmt.Fprintf(&b, "LEFT JOIN   %s AS %s\n", tableRef(s, in), alias[in])
		if key == "" {
			notes = append(notes, fmt.Sprintf("aucune colonne commune entre %s et %s : la jointure est à écrire", inputs[0], in))
			fmt.Fprintf(&b, "       ON   1 = 1   -- à remplacer : rien ne relie ces deux tables\n")
			continue
		}
		fmt.Fprintf(&b, "       ON   %s.%s = %s.%s\n",
			alias[in], quoteIdent(key), alias[inputs[0]], quoteIdent(key))
	}
	return b.String(), strings.Join(notes, " · ")
}

// pythonDraft is the same proposal for inputs no query can name.
func pythonDraft(known map[string]*DatasetSettings, inputs []string, out string) (string, string) {
	var b strings.Builder
	var notes []string

	b.WriteString("# -*- coding: utf-8 -*-\n")
	b.WriteString("# Brouillon : les entrées sont lues, la sortie est écrite, le milieu est à écrire.\n")
	b.WriteString("import dataiku\n")
	if len(inputs) > 1 {
		b.WriteString("import pandas as pd\n")
	}
	b.WriteString("\n")

	vars := make([]string, 0, len(inputs))
	for _, in := range inputs {
		v := pyIdent(in)
		vars = append(vars, v)
		fmt.Fprintf(&b, "%s = dataiku.Dataset(%q).get_dataframe()\n", v, in)
	}
	b.WriteString("\n")

	switch len(inputs) {
	case 1:
		fmt.Fprintf(&b, "df = %s\n", vars[0])
	default:
		key := joinKey(known[inputs[0]], known[inputs[1]])
		if key == "" {
			notes = append(notes, fmt.Sprintf("aucune colonne commune entre %s et %s : la fusion est à écrire", inputs[0], inputs[1]))
			fmt.Fprintf(&b, "df = %s  # à compléter : rien ne relie ces entrées\n", vars[0])
		} else {
			fmt.Fprintf(&b, "df = %s.merge(%s, on=%q, how=\"left\")\n", vars[0], vars[1], key)
			for _, v := range vars[2:] {
				fmt.Fprintf(&b, "df = df.merge(%s, on=%q, how=\"left\")\n", v, key)
			}
		}
	}
	fmt.Fprintf(&b, "\ndataiku.Dataset(%q).write_with_schema(df)\n", out)
	return b.String(), strings.Join(notes, " · ")
}

// aliases gives each input a short name in the query, taken from its own: c for
// clients, and c2 for the contrats that would have collided with it.
func aliases(inputs []string, single bool) map[string]string {
	out := map[string]string{}
	if single {
		out[inputs[0]] = ""
		return out
	}
	used := map[string]bool{}
	for _, in := range inputs {
		base := strings.ToLower(strings.TrimLeft(in, "._"))
		letter := "t"
		if base != "" {
			letter = string([]rune(base)[0])
		}
		alias := letter
		for i := 2; used[alias]; i++ {
			alias = fmt.Sprintf("%s%d", letter, i)
		}
		used[alias] = true
		out[in] = alias
	}
	return out
}

func qualify(alias, column string, single bool) string {
	if column == "*" {
		if single || alias == "" {
			return "*"
		}
		return alias + ".*"
	}
	if single || alias == "" {
		return quoteIdent(column)
	}
	return alias + "." + quoteIdent(column)
}

// joinKey is the column two datasets share. An identifier wins over anything
// else — two tables sharing date_maj share a coincidence, two tables sharing
// contrat_id share a contract — and among identifiers the first declared wins,
// which is very nearly always the primary key.
func joinKey(a, b *DatasetSettings) string {
	if a == nil || b == nil {
		return ""
	}
	right := map[string]bool{}
	for _, col := range b.Columns {
		right[col.Name] = true
	}
	fallback := ""
	for _, col := range a.Columns {
		if !right[col.Name] {
			continue
		}
		lower := strings.ToLower(col.Name)
		if strings.HasSuffix(lower, "_id") || lower == "id" || strings.HasSuffix(lower, "_key") {
			return col.Name
		}
		if fallback == "" {
			fallback = col.Name
		}
	}
	return fallback
}

// tableRef spells where a dataset's rows actually are, qualified as far as its
// address goes — a Snowflake table needs its catalog and schema, a Postgres one
// needs its schema, and a dataset whose address this client cannot read is named
// after itself and left to be corrected.
func tableRef(s *DatasetSettings, name string) string {
	table := fieldValue(s.Storage, "table")
	if table == "" {
		return quoteIdent(name)
	}
	parts := make([]string, 0, 3)
	for _, key := range []string{"catalog", "database", "project", "schema"} {
		if v := fieldValue(s.Storage, key); v != "" {
			parts = append(parts, v)
		}
	}
	parts = append(parts, table)
	quoted := make([]string, 0, len(parts))
	for _, p := range parts {
		quoted = append(quoted, quoteIdent(p))
	}
	return strings.Join(quoted, ".")
}

// quoteIdent double-quotes an identifier, which is the SQL standard and what
// every warehouse this client is pointed at accepts. A name carrying a quote is
// not an identifier anyone typed on purpose; it is escaped rather than trusted.
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// pyIdent turns a dataset name into something Python will accept as a variable.
func pyIdent(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		default:
			b.WriteRune('_')
		}
	}
	out := b.String()
	if out == "" || (out[0] >= '0' && out[0] <= '9') {
		out = "df_" + out
	}
	return out
}
