package main

import (
	"hash/fnv"
	"strconv"
	"strings"
)

// Every step of the demo flow that can be written as a query is served as a SQL
// recipe, and what changes from one to the next is how long that query is.
//
// The editor is what a recipe is opened for, and a flow whose recipes were
// mostly visual gave it two or three queries to be judged against — always the
// same ones, always the same size. Here it gets a hundred, from a four-line copy
// to a hundred and fifty lines of scoring, which is the range the editor has to
// hold: the short one has to look right in a panel far taller than it, and the
// long one has to scroll, colour and save without the panel fighting it.
//
// The queries are generated from the flow itself rather than written out: a
// step's inputs are the tables its FROM clause names, and the columns it selects
// are the ones this demo's own schemas give those tables. That is what keeps the
// editor, the column search and the flow telling the same story about a project.
// The generation is deterministic — seeded by the recipe's name — because a
// payload that changed between two reads would be a payload the editor could not
// save against.

// sqlKinds are the steps whose payload is a query. They are all served as
// sql_query; the kind only says which shape of query to write.
//
// What is not in this list keeps its own DSS recipe type: a SQL recipe cannot
// train a model, score against one or write a folder, and giving the demo a flow
// where one does would be showing the client a project no instance can hold.
var sqlKinds = map[string]bool{
	"copy":      true,
	"clean":     true,
	"join":      true,
	"aggregate": true,
	"window":    true,
	"split":     true,
	"pivot":     true,
	"report":    true,
	"score":     true,
}

// recipeTypeOf is the DSS recipe type a step is served as.
func recipeTypeOf(kind string) string {
	if sqlKinds[kind] {
		return "sql_query"
	}
	return kind
}

// payload is what the editor opens on a recipe nobody has saved yet.
func (p *project) payload(recipe string) string {
	if code, ok := p.edited[recipe]; ok {
		return code
	}
	kind := p.recipeKinds[recipe]
	if !sqlKinds[kind] {
		return nonSQLPayload(recipe, kind)
	}
	s := &step{
		p:      p,
		recipe: recipe,
		out:    strings.TrimPrefix(recipe, "compute_"),
		inputs: p.nodes[recipe].Predecessors,
		r:      newRNG(recipe),
		w:      &sqlWriter{},
	}
	if len(s.inputs) == 0 {
		s.inputs = []string{s.out}
	}
	switch kind {
	case "copy":
		s.copyQuery()
	case "clean":
		s.cleanQuery()
	case "join":
		s.joinQuery()
	case "aggregate":
		s.aggregateQuery()
	case "window":
		s.windowQuery()
	case "split":
		s.splitQuery()
	case "pivot":
		s.pivotQuery()
	case "report":
		s.reportQuery()
	case "score":
		s.scoreQuery()
	}
	return s.w.String()
}

// nonSQLPayload is what the tail of the pricing project holds: the training,
// scoring and evaluation steps, which are not queries.
func nonSQLPayload(recipe, kind string) string {
	if kind == "python" {
		return "# " + recipe + "\nimport dataiku\nimport pandas as pd\n\n" +
			"src = dataiku.Dataset(\"features\")\ndf = src.get_dataframe()\n\n" +
			"# Les primes nulles viennent des contrats en cours de saisie.\n" +
			"df = df[df[\"montant_prime\"] > 0]\n" +
			"df[\"segment\"] = df[\"segment\"].fillna(\"inconnu\")\n" +
			"df[\"prime_annuelle\"] = df[\"montant_prime\"] * 12\n\n" +
			"out = dataiku.Dataset(\"" + recipe + "_out\")\nout.write_with_schema(df)\n"
	}
	return `{"joins":[{"type":"LEFT","on":[{"column":"client_id"}]}],"virtualInputs":[{"index":0},{"index":1}]}`
}

// ---------------------------------------------------------------------------
// Writing a query
// ---------------------------------------------------------------------------

// sqlWriter is a query under construction, kept as lines because every choice
// this file makes is a choice about a line: whether to write it at all, and what
// to align inside it.
type sqlWriter struct{ lines []string }

func (w *sqlWriter) w(lines ...string) { w.lines = append(w.lines, lines...) }

func (w *sqlWriter) String() string { return strings.Join(w.lines, "\n") + "\n" }

// item is one entry of a SELECT list: an expression and the name it is given.
type item struct{ expr, as string }

// selectList writes the entries aligned on their AS, which is how the query
// reads as a column of names rather than as a wall of expressions. A long
// expression is left to overflow rather than pushing every other line right.
func (w *sqlWriter) selectList(indent string, items []item) {
	width := 0
	for _, it := range items {
		if n := len(it.expr); n > width && n <= 44 {
			width = n
		}
	}
	for i, it := range items {
		text := it.expr
		if it.as != "" {
			text = pad(text, width+1) + " AS " + it.as
		}
		if i < len(items)-1 {
			text += ","
		}
		w.w(strings.TrimRight(indent+text, " "))
	}
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

// id quotes an identifier. Not needed on any name this demo generates, which is
// exactly why it is here: the editor's highlighting has a rule for quoted
// identifiers, and nothing was exercising it.
func id(name string) string { return `"` + name + `"` }

// table is the table a dataset is read from. A dataset another project owns is
// spelled PROJECTKEY.name in the flow, and lands in a schema of its own here.
func table(ref string) string { return strings.ReplaceAll(ref, ".", "_") }

// cte is the name a step's input is read under. It never collides with the
// table it selects from, so the query cannot be misread as recursive.
func cteName(ref string) string {
	base := ref
	if i := strings.LastIndex(base, "."); i >= 0 {
		base = base[i+1:]
	}
	for _, prefix := range []string{"src_", "raw_", "ref_"} {
		base = strings.TrimPrefix(base, prefix)
	}
	return base + "_src"
}

// rng is the one number a recipe's query is varied from. Two aggregates over
// the same dataset should not come out as the same text — a demo where every
// query of a shape is identical says nothing about how the editor holds them.
type rng struct{ s uint32 }

func newRNG(seed string) *rng {
	h := fnv.New32a()
	h.Write([]byte(seed))
	return &rng{s: h.Sum32() | 1}
}

func (r *rng) next(n int) int {
	r.s = r.s*1664525 + 1013904223
	if n <= 1 {
		return 0
	}
	return int((r.s >> 8) % uint32(n))
}

// ---------------------------------------------------------------------------
// The step being written
// ---------------------------------------------------------------------------

type step struct {
	p      *project
	recipe string
	out    string
	inputs []string
	r      *rng
	w      *sqlWriter
}

func (s *step) first() string { return s.inputs[0] }

// fallbackColumns is the schema of an input this project does not own. A foreign
// dataset is another project's table, and the demo only knows its own.
var fallbackColumns = []column{
	{"client_id", "bigint"},
	{"contrat_id", "bigint"},
	{"date_effet", "date"},
	{"montant_prime", "double"},
	{"code_agence", "string"},
	{"statut", "string"},
}

func (s *step) cols(ds string) []column {
	if c := s.p.columnsOf(ds); len(c) > 0 {
		return c
	}
	return fallbackColumns
}

func has(cols []column, name string) bool {
	for _, c := range cols {
		if c.Name == name {
			return true
		}
	}
	return false
}

func shared(a, b []column) []column {
	var out []column
	for _, c := range a {
		if has(b, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// keys, dims and measures are the three things a query does with a column: join
// on it, group by it, or sum it.
func keys(cols []column) []column {
	return filter(cols, func(c column) bool { return strings.HasSuffix(c.Name, "_id") })
}

func dims(cols []column) []column {
	return filter(cols, func(c column) bool { return c.Type == "string" })
}

func measures(cols []column) []column {
	return filter(cols, func(c column) bool {
		if strings.HasSuffix(c.Name, "_id") {
			return false
		}
		return c.Type == "double" || c.Type == "int"
	})
}

// suffixed names a derived column without stuttering. Two aggregates in a chain
// used to produce date_maj_max_max: the second one dutifully added a suffix the
// first had already put there.
func suffixed(name, suffix string) string {
	if strings.HasSuffix(name, suffix) {
		return name
	}
	return name + suffix
}

// atMost keeps a query the size a person would have written.
//
// Without it the demo grows its own columns: an aggregate writes a SUM and an
// AVG per measure, the next step reads all of them and does it again, and six
// steps down the chain a KPI table has sixty columns nobody would ever have
// asked for. A real flow narrows as it goes; this is what makes the demo do the
// same.
func atMost(cols []column, n int) []column {
	if len(cols) > n {
		return cols[:n]
	}
	return cols
}

func dates(cols []column) []column {
	return filter(cols, func(c column) bool { return c.Type == "date" })
}

func filter(cols []column, keep func(column) bool) []column {
	var out []column
	for _, c := range cols {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// firstOr picks the first column of a set, falling back to a name every table in
// this flow is likely to carry when the set is empty.
func firstOr(cols []column, fallback string) string {
	if len(cols) > 0 {
		return cols[0].Name
	}
	return fallback
}

// pick is the column a query should key on, chosen **from the columns in hand**.
//
// The fallbacks used to be literals — "client_id", "code_agence" — which made
// the generator structurally able to name a column its input does not have: a
// tariff grid has neither, so a query over it grouped by a client id that was
// nowhere in it. The last resort is now the first column there is, and a dataset
// with no columns at all gets no query rather than an invented one.
func pick(cols []column, kinds ...func([]column) []column) string {
	for _, kind := range kinds {
		if got := kind(cols); len(got) > 0 {
			return got[0].Name
		}
	}
	if len(cols) > 0 {
		return cols[0].Name
	}
	return ""
}

// castOf is how a raw column is read: the cleaning step's whole job, one column
// at a time.
func castOf(alias string, c column) string {
	ref := alias + "." + id(c.Name)
	switch c.Type {
	case "bigint":
		return "CAST(" + ref + " AS BIGINT)"
	case "int":
		return "CAST(COALESCE(" + ref + ", 0) AS INT)"
	case "double":
		return "ROUND(COALESCE(" + ref + ", 0), 2)"
	case "date":
		return "CAST(" + ref + " AS DATE)"
	default:
		return "NULLIF(UPPER(TRIM(" + ref + ")), '')"
	}
}

func (s *step) header(lines ...string) {
	s.w.w("-- " + s.recipe)
	for _, l := range lines {
		s.w.w(strings.TrimRight("-- "+l, " "))
	}
}

// ---------------------------------------------------------------------------
// The shapes
// ---------------------------------------------------------------------------

// copyQuery is the shortest recipe in the demo: four lines, and the case where
// the editor has to look right holding almost nothing.
func (s *step) copyQuery() {
	in := s.first()
	s.header(
		"Recopie de "+in+" dans l'entrepôt, sans transformation.",
		"Le nettoyage est fait par l'étape suivante, pour que cette table-ci",
		"reste comparable au fichier reçu.",
	)
	s.w.w(
		"SELECT *",
		"FROM   "+id(table(in)),
	)
}

// cleanQuery is the first real step of every chain: types, labels and the rows
// that should not have been sent.
func (s *step) cleanQuery() {
	in := s.first()
	cols := s.cols(in)
	key := pick(cols, keys, dims)
	s.header(
		"Mise au propre de "+in+" : types, libellés et valeurs manquantes.",
		"",
		"Une ligne par "+key+". Les lignes sans date de mise à jour viennent de la",
		"reprise de 2019 : elles n'ont jamais été rapprochées et fausseraient les",
		"compteurs de l'exercice, donc elles sont écartées ici plutôt qu'en aval.",
	)
	s.w.w("SELECT")
	items := make([]item, 0, len(cols)+1)
	for _, c := range cols {
		items = append(items, item{castOf("src", c), c.Name})
	}
	items = append(items, item{"CURRENT_DATE", "date_chargement"})
	s.w.selectList("        ", items)
	s.w.w("FROM    " + id(table(in)) + " AS src")

	where := []string{}
	if has(cols, "date_maj") {
		// The closing date is a project variable, the way a real project keeps
		// one: design and automation run the same query up to different dates.
		where = append(where, `src."date_maj" BETWEEN DATE '2020-01-01' AND DATE '${date_arrete}'`)
	} else if d := dates(cols); len(d) > 0 {
		where = append(where, "src."+id(d[0].Name)+" IS NOT NULL")
	} else {
		where = append(where, "src."+id(key)+" IS NOT NULL")
	}
	if has(cols, "statut") {
		where = append(where, `COALESCE(src."statut", 'INCONNU') <> 'ANNULE'`)
	}
	if has(cols, "montant_prime") && s.r.next(2) == 0 {
		where = append(where, `src."montant_prime" >= 0`)
	}
	if has(cols, "libelle_garantie") {
		where = append(where, `src."libelle_garantie" NOT LIKE '%temporaire%'`)
	}
	if has(cols, "code_agence") && s.r.next(2) == 0 {
		where = append(where, `TRIM(src."code_agence") <> ''`)
	}
	s.writeWhere("", where)
}

// writeWhere writes a WHERE whose predicates line up under one another, which is
// how the condition reads as a list rather than as a paragraph.
func (s *step) writeWhere(indent string, where []string) {
	for i, w := range where {
		if i == 0 {
			s.w.w(indent + "WHERE   " + w)
			continue
		}
		s.w.w(indent + "  AND   " + w)
	}
}

// joinQuery is the step that makes a flow a graph rather than a chain, and the
// one whose length is set by the flow rather than by this file: one CTE per
// input, so the seven-way fan-in of the pricing project writes seven of them.
func (s *step) joinQuery() {
	names := make([]string, len(s.inputs))
	for i, in := range s.inputs {
		names[i] = cteName(in)
	}
	left := s.cols(s.first())
	// From the left-hand table's own columns: each join below only uses it on a
	// side that has it, and a key taken from anywhere else would name a column
	// that is nowhere in the query.
	joinKey := pick(left, keys, dims)
	s.header(
		"Rapprochement de " + strings.Join(short(s.inputs), ", ") + ".",
	)
	s.w.w(
		"/* Les jointures sont en LEFT : une ligne de "+short1(s.first())+" qui n'a pas",
		"   de correspondance doit rester dans le résultat — c'est le compte de ces",
		"   lignes-là qui dit si un référentiel est en retard, et un INNER JOIN les",
		"   ferait disparaître sans rien signaler. */",
	)
	for i, in := range s.inputs {
		cols := atMost(s.cols(in), 12)
		open := "WITH " + names[i] + " AS ("
		if i > 0 {
			open = names[i] + " AS ("
		}
		s.w.w(open)
		s.w.w("    SELECT")
		items := make([]item, 0, len(cols))
		for _, c := range cols {
			items = append(items, item{"t." + id(c.Name), ""})
		}
		s.w.selectList("            ", items)
		s.w.w("    FROM    " + id(table(in)) + " AS t")
		if d := dates(cols); len(d) > 0 {
			s.w.w("    WHERE   t." + id(d[0].Name) + " IS NOT NULL")
		}
		if i < len(s.inputs)-1 {
			s.w.w("),")
			continue
		}
		s.w.w(")")
	}

	// The SELECT. Most of these name their columns; one join in three writes a
	// star instead, which is what people do when the join is only a
	// rapprochement — and it is the shape the column trail has to cross without
	// calling it a dead end, so the demo has to be able to hold one.
	left = atMost(left, 12)
	if star := s.r.next(3) == 0; star {
		s.w.w(
			"/* Toutes les colonnes des deux côtés : ce qui est gardé est décidé",
			"   plus loin, et lister ici ne ferait que le lister deux fois. */",
			"SELECT  *",
		)
	} else {
		// Everything the first input carries, then whatever each of the others
		// adds that is not already there.
		seen := map[string]bool{}
		items := []item{}
		for _, c := range left {
			seen[c.Name] = true
			items = append(items, item{names[0] + "." + id(c.Name), ""})
		}
		for i := 1; i < len(s.inputs); i++ {
			for _, c := range atMost(s.cols(s.inputs[i]), 12) {
				if seen[c.Name] {
					continue
				}
				seen[c.Name] = true
				items = append(items, item{names[i] + "." + id(c.Name), ""})
			}
		}
		s.w.w("SELECT")
		s.w.selectList("        ", items)
	}
	s.w.w("FROM    " + names[0])
	for i := 1; i < len(s.inputs); i++ {
		cols := s.cols(s.inputs[i])
		on := ""
		if common := shared(left, cols); len(common) > 0 {
			k := firstOr(keys(common), common[0].Name)
			on = names[i] + "." + id(k) + " = " + names[0] + "." + id(k)
		} else if has(cols, joinKey) {
			on = names[i] + "." + id(joinKey) + " = " + names[0] + "." + id(joinKey)
		} else {
			// No column in common. It happens in a real flow — the table is a
			// referential everything reads — and the query says so rather than
			// inventing a key.
			on = "1 = 1  -- référentiel sans clé commune"
		}
		s.w.w("LEFT JOIN " + pad(names[i], 24) + " ON " + on)
	}
	if has(left, "statut") {
		s.writeWhere("", []string{`COALESCE(` + names[0] + `."statut", 'INCONNU') <> 'RESILIE'`})
	}
}

func short(refs []string) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = short1(r)
	}
	return out
}

func short1(ref string) string {
	if i := strings.LastIndex(ref, "."); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// groupColumn is what an aggregate groups by. A dataset called kpi_agence or
// contrats_par_client says so in its own name, and a query that grouped by
// something else would leave the flow and the SQL disagreeing about what the
// table holds.
func groupColumn(out string, cols []column) string {
	for _, token := range strings.Split(out, "_") {
		if len(token) < 4 {
			continue
		}
		token = strings.TrimSuffix(token, "s")
		for _, c := range cols {
			if strings.Contains(c.Name, token) {
				return c.Name
			}
		}
	}
	return pick(cols, dims, keys)
}

// aggregateQuery is the shape a reporting zone is mostly made of.
func (s *step) aggregateQuery() {
	in := s.first()
	cols := s.cols(in)
	by := groupColumn(s.out, cols)
	s.header(
		"Agrégat de "+short1(in)+" par "+by+".",
		"",
		"Le HAVING écarte les groupes trop petits : en dessous de quelques lignes la",
		"moyenne ne veut rien dire, et ce sont justement celles-là qui remontent en",
		"tête d'un tri par montant moyen.",
	)
	// The exercise the aggregate is cut on, and the floor under a group. Both
	// are the kind of number someone sets once per table, which is why they are
	// drawn per recipe rather than fixed: two aggregates of the same dataset
	// should not come out as the same query.
	years := []string{"2024-01-01", "2025-01-01", "2026-01-01"}
	from := years[s.r.next(len(years))]
	floor := []int{3, 5, 10, 20}[s.r.next(4)]

	s.w.w(
		"WITH base AS (",
		"    SELECT  *",
		"    FROM    "+id(table(in)),
	)
	where := []string{}
	if d := dates(cols); len(d) > 0 {
		where = append(where, id(d[0].Name)+" >= DATE '"+from+"'")
	}
	if has(cols, "statut") {
		where = append(where, `COALESCE(`+id("statut")+`, 'INCONNU') <> 'ANNULE'`)
	}
	if has(cols, by) {
		where = append(where, id(by)+" IS NOT NULL")
	}
	s.writeWhere("    ", where)
	s.w.w(")")

	items := []item{{id(by), ""}, {"COUNT(*)", "nb_lignes"}}
	for _, k := range atMost(keys(cols), 2) {
		items = append(items, item{"COUNT(DISTINCT " + id(k.Name) + ")", "nb_" + strings.TrimSuffix(k.Name, "_id") + "s"})
	}
	for _, m := range atMost(measures(cols), 3) {
		items = append(items,
			item{"SUM(" + id(m.Name) + ")", suffixed(m.Name, "_total")},
			item{"ROUND(AVG(" + id(m.Name) + "), 2)", suffixed(m.Name, "_moyen")},
		)
	}
	if d := dates(cols); len(d) > 0 {
		items = append(items, item{"MAX(" + id(d[0].Name) + ")", suffixed(d[0].Name, "_max")})
	}
	order := "nb_lignes"
	if m := measures(cols); len(m) > 0 {
		order = suffixed(m[0].Name, "_total")
	}
	s.w.w("SELECT")
	s.w.selectList("        ", items)
	s.w.w(
		"FROM        base",
		"GROUP BY    "+id(by),
		"HAVING      COUNT(*) >= "+strconv.Itoa(floor),
		"ORDER BY    "+order+" DESC",
	)
}

// windowQuery is the one that carries a WINDOW clause, which nothing else in the
// demo does and which the highlighting has a rule for.
func (s *step) windowQuery() {
	in := s.first()
	cols := s.cols(in)
	part := pick(cols, keys, dims)
	ord := firstOr(dates(cols), "date_effet")
	meas := firstOr(measures(cols), "montant_prime")
	s.header(
		"Historique glissant par " + part + " : rang, cumul et écart au précédent.",
	)
	s.w.w(
		"/* Toutes les fenêtres partagent la même partition et le même tri, d'où la",
		"   clause WINDOW : une seule passe de tri pour l'ensemble, et des colonnes",
		"   qui restent comparables entre elles parce qu'elles voient le même ordre. */",
		"WITH base AS (",
		"    SELECT  *",
		"    FROM    "+id(table(in)),
		"    WHERE   "+id(ord)+" IS NOT NULL",
		")",
		"SELECT",
	)
	items := []item{
		{id(part), ""},
		{id(ord), ""},
		{id(meas), ""},
		{"ROW_NUMBER()   OVER w", "rang_anteriorite"},
		{"LAG(" + id(meas) + ")  OVER w", meas + "_precedent"},
		{"ROUND(" + id(meas) + " - LAG(" + id(meas) + ") OVER w, 2)", "ecart_precedent"},
		{"SUM(" + id(meas) + ")   OVER (w ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)", meas + "_cumule"},
		{"ROUND(AVG(" + id(meas) + ") OVER (w ROWS BETWEEN 5 PRECEDING AND CURRENT ROW), 2)", meas + "_moyen_6"},
		{"COUNT(*)       OVER (PARTITION BY " + id(part) + ")", "nb_lignes_" + strings.TrimSuffix(part, "_id")},
		{"FIRST_VALUE(" + id(ord) + ") OVER w", "premiere_" + ord},
	}
	s.w.selectList("        ", items)
	s.w.w(
		"FROM        base",
		"WINDOW      w AS (PARTITION BY "+id(part)+" ORDER BY "+id(ord)+")",
		"ORDER BY    "+id(part)+", "+id(ord)+" DESC",
	)
}

// splitQuery is short on purpose, and the comment is the point of it.
func (s *step) splitQuery() {
	in := s.first()
	cols := s.cols(in)
	key := pick(cols, keys, dims)
	side, part := "80 %", "<"
	if strings.Contains(s.out, "test") {
		side, part = "20 %", ">="
	}
	s.header(
		"Échantillon de "+side+" des lignes de "+short1(in)+".",
		"",
		"Le tirage est fait sur le hash de la clé et non sur RANDOM() : la même",
		"ligne doit tomber du même côté à chaque build, sinon le modèle finit",
		"entraîné sur une partie de ce qui sert à l'évaluer.",
	)
	s.w.w(
		"SELECT  *",
		"FROM    "+id(table(in)),
		"WHERE   MOD(ABS(HASHTEXT(CAST("+id(key)+" AS VARCHAR))), 100) "+part+" 80",
	)
}

// pivotQuery flattens a table into one column per band, which is the query a
// referential is usually built by.
func (s *step) pivotQuery() {
	in := s.first()
	cols := s.cols(in)
	by := firstOr(dims(cols), "segment")
	meas := firstOr(measures(cols), "montant_prime")
	bands := []struct{ label, test string }{
		{"t1", id(meas) + " < 250"},
		{"t2", id(meas) + " >= 250 AND " + id(meas) + " < 750"},
		{"t3", id(meas) + " >= 750 AND " + id(meas) + " < 2000"},
		{"t4", id(meas) + " >= 2000"},
	}
	s.header(
		"Grille remise à plat : une ligne par "+by+", une colonne par tranche.",
		"",
		"Les bornes sont celles de la tarification et sont écrites ici plutôt que",
		"lues dans une table : elles changent une fois par an, et une jointure de",
		"plus pour quatre valeurs coûterait plus qu'elle ne rapporte.",
	)
	s.w.w(
		"WITH base AS (",
		"    SELECT  "+id(by)+",",
		"            "+id(meas)+",",
		"            CASE",
	)
	width := 0
	for _, b := range bands {
		if len(b.test) > width {
			width = len(b.test)
		}
	}
	for _, b := range bands {
		s.w.w("                WHEN " + pad(b.test, width+1) + " THEN '" + strings.ToUpper(b.label) + "'")
	}
	s.w.w(
		"                ELSE 'INCONNUE'",
		"            END AS tranche",
		"    FROM    "+id(table(in)),
		"    WHERE   "+id(meas)+" IS NOT NULL",
		")",
		"SELECT",
	)
	items := []item{{id(by), ""}}
	for _, b := range bands {
		items = append(items, item{
			"SUM(CASE WHEN tranche = '" + strings.ToUpper(b.label) + "' THEN " + id(meas) + " ELSE 0 END)",
			meas + "_" + b.label,
		})
	}
	items = append(items,
		item{"SUM(" + id(meas) + ")", meas + "_total"},
		item{"COUNT(*)", "nb_lignes"},
	)
	s.w.selectList("        ", items)
	s.w.w(
		"FROM        base",
		"GROUP BY    "+id(by),
		"",
		"UNION ALL",
		"",
		"-- La ligne de total, pour que le tableau se lise sans avoir à sommer",
		"-- les colonnes de tête.",
		"SELECT",
	)
	totals := []item{{"'TOUS'", ""}}
	for _, b := range bands {
		totals = append(totals, item{
			"SUM(CASE WHEN tranche = '" + strings.ToUpper(b.label) + "' THEN " + id(meas) + " ELSE 0 END)",
			"",
		})
	}
	totals = append(totals, item{"SUM(" + id(meas) + ")", ""}, item{"COUNT(*)", ""})
	s.w.selectList("        ", totals)
	s.w.w("FROM        base")
}

// reportQuery is the one someone opens to read: joins, a window, a group and the
// comments that explain the exclusions. Its length varies with the recipe, from
// forty lines to ninety, because an export is exactly the kind of query that
// grows a CTE every quarter.
func (s *step) reportQuery() {
	in := s.first()
	cols := s.cols(in)
	dim := firstOr(dims(cols), "code_agence")
	key := pick(cols, keys, dims)
	meas := firstOr(measures(cols), "montant_prime")
	ord := firstOr(dates(cols), "date_effet")

	s.header(
		"Ce que "+s.out+" publie : "+meas+" par "+dim+" et par "+key+",",
		"avec le rang de chaque "+key+" dans son "+dim+".",
	)
	s.w.w(
		"/* Les lignes résiliées sont exclues : leur montant reste en base jusqu'à",
		"   la clôture de l'exercice, et les compter ferait un cumul que personne",
		"   ne retrouve dans les états de gestion. */",
		"WITH retenues AS (",
		"    SELECT  *",
		"    FROM    "+id(table(in)),
		"    WHERE   COALESCE("+id("statut")+", 'INCONNU') <> 'RESILIE'",
		"      AND   "+id(ord)+" >= DATE '2026-01-01'",
		"      AND   COALESCE("+id(dim)+", '') NOT LIKE '%l''ancien périmètre%'",
	)
	last := "retenues"
	// A handful of extra passes, one per quarter someone added a rule. Which
	// ones a recipe gets is fixed by its name, so the query is the same query
	// every time it is opened.
	extra := s.r.next(3)
	s.w.w("),")
	if extra >= 1 {
		s.w.w(
			"-- Ajouté au T2 : les avenants comptent pour une ligne et une seule.",
			"dedoublonnees AS (",
			"    SELECT  *",
			"    FROM    (",
			"        SELECT  r.*,",
			"                ROW_NUMBER() OVER (PARTITION BY "+id(key)+" , "+id(ord),
			"                                   ORDER BY "+id(meas)+" DESC) AS n",
			"        FROM    retenues AS r",
			"    ) AS x",
			"    WHERE   x.n = 1",
			"),",
		)
		last = "dedoublonnees"
	}
	if extra >= 2 {
		s.w.w(
			"-- Ajouté au T3 : le périmètre interne ne sort pas de la maison.",
			"perimetre AS (",
			"    SELECT  *",
			"    FROM    "+last,
			"    WHERE   COALESCE("+id("segment")+", 'inconnu') <> 'interne'",
			"),",
		)
		last = "perimetre"
	}
	s.w.w(
		"cumuls AS (",
		"    SELECT  "+id(dim)+",",
		"            "+id(key)+",",
		"            COUNT(*)                        AS nb_lignes,",
		"            SUM("+id(meas)+")         AS "+meas+"_total,",
		"            ROUND(AVG("+id(meas)+"), 2) AS "+meas+"_moyen,",
		"            MAX("+id(ord)+")          AS "+ord+"_max",
		"    FROM    "+last,
		"    GROUP BY "+id(dim)+", "+id(key),
		"    HAVING  SUM("+id(meas)+") > 1000",
		")",
		"SELECT",
	)
	s.w.selectList("        ", []item{
		{"c." + id(dim), ""},
		{"c." + id(key), ""},
		{"c.nb_lignes", ""},
		{"c." + meas + "_total", ""},
		{"c." + meas + "_moyen", ""},
		{"c." + ord + "_max", ""},
		{"ROW_NUMBER() OVER (PARTITION BY c." + id(dim) + "\n                           ORDER BY c." + meas + "_total DESC)", "rang"},
		{"ROUND(100.0 * c." + meas + "_total\n              / SUM(c." + meas + "_total) OVER (PARTITION BY c." + id(dim) + "), 1)", "part_pct"},
	})
	s.w.w(
		"FROM        cumuls AS c",
		"ORDER BY    c."+id(dim)+", "+meas+"_total DESC",
		"LIMIT       500",
	)
}

// scoreQuery is the long one: the step a chain exists for, and the recipe that
// tells you whether the editor can hold a query nobody would read in one screen.
func (s *step) scoreQuery() {
	in := s.first()
	cols := s.cols(in)
	key := pick(cols, keys, dims)
	dim := firstOr(dims(cols), "code_agence")
	meas := firstOr(measures(cols), "montant_prime")
	ord := firstOr(dates(cols), "date_effet")
	hist := in
	if len(s.inputs) > 1 {
		hist = s.inputs[1]
	}

	s.header(
		"Score calculé sur "+short1(in)+", en SQL plutôt qu'en Python.",
		"",
		"La règle a été écrite avec les actuaires et elle vit ici : chaque bloc",
		"ci-dessous est une de leurs questions, et le score final n'est que la",
		"somme pondérée des réponses. Tenir ça dans une seule requête est ce qui",
		"permet de rejouer un score d'il y a six mois en relisant la recipe.",
		"",
		"Les poids sont en dur. Ils ont été arbitrés une fois, ils sont relus à",
		"chaque comité, et une table de paramètres de plus n'aurait fait que",
		"déplacer la question sans jamais être mise à jour.",
	)
	s.w.w(
		"WITH base AS (",
		"    -- Le périmètre : ce qui est encore en portefeuille à la date d'arrêté.",
		"    SELECT",
	)
	items := make([]item, 0, len(cols))
	for _, c := range atMost(cols, 12) {
		items = append(items, item{"b." + id(c.Name), ""})
	}
	s.w.selectList("            ", items)
	s.w.w(
		"    FROM    "+id(table(in))+" AS b",
		"    WHERE   b."+id(ord)+" IS NOT NULL",
		"      AND   COALESCE(b."+id("statut")+", 'INCONNU') NOT IN ('ANNULE', 'RESILIE')",
		"),",
		"",
		"historique AS (",
		"    -- L'antériorité, lue sur "+short1(hist)+". Trois ans glissants : au-delà",
		"    -- le comportement n'a plus rien à voir avec le contrat d'aujourd'hui.",
		"    SELECT      h."+id(key)+",",
		"                COUNT(*)                              AS nb_evenements,",
		"                SUM(COALESCE(h."+id(meas)+", 0))  AS "+meas+"_historique,",
		"                ROUND(AVG(COALESCE(h."+id(meas)+", 0)), 2) AS "+meas+"_moyen,",
		"                MIN(h."+id(ord)+")                AS premier_"+ord+",",
		"                MAX(h."+id(ord)+")                AS "+ord+"_max",
		"    FROM        "+id(table(hist))+" AS h",
		"    WHERE       h."+id(ord)+" >= DATE '2023-01-01'",
		"    GROUP BY    h."+id(key),
		"),",
		"",
		"-- Repris tel quel du notebook où la règle a été mise au point ; réécrit en",
		"-- majuscules le jour où quelqu'un aura le temps.",
		"anciennete as (",
		"    select      "+id(key)+",",
		"                min("+id(ord)+")                       as entree,",
		"                datediff('month', min("+id(ord)+"), current_date) as mois_presence",
		"    from        base",
		"    group by    "+id(key),
		"),",
		"",
		"agrege AS (",
		"    -- Une ligne par "+key+" : le contrat, son historique et son ancienneté.",
		"    SELECT      b.*,",
		"                COALESCE(h.nb_evenements, 0)          AS nb_evenements,",
		"                COALESCE(h."+meas+"_historique, 0) AS "+meas+"_historique,",
		"                COALESCE(h."+meas+"_moyen, 0)      AS "+meas+"_moyen,",
		"                COALESCE(a.mois_presence, 0)          AS mois_presence,",
		"                h."+ord+"_max                        AS dernier_evenement",
		"    FROM        base       AS b",
		"    LEFT JOIN   historique AS h ON h."+id(key)+" = b."+id(key),
		"    LEFT JOIN   anciennete AS a ON a."+id(key)+" = b."+id(key),
		"),",
		"",
		"regles AS (",
		"    /* Les cinq questions du comité, une colonne chacune. Elles sont",
		"       écrites séparément — et non repliées en une seule expression —",
		"       parce que c'est colonne par colonne qu'elles sont relues, et que",
		"       le jour où l'une d'elles bouge, on veut voir laquelle. */",
		"    SELECT      g.*,",
		"                CASE",
		"                    WHEN g.nb_evenements = 0            THEN 0",
		"                    WHEN g.nb_evenements <= 2            THEN 10",
		"                    WHEN g.nb_evenements <= 5            THEN 25",
		"                    ELSE                                      40",
		"                END AS pts_frequence,",
		"                CASE",
		"                    WHEN g."+meas+"_historique < 500   THEN 0",
		"                    WHEN g."+meas+"_historique < 2500  THEN 10",
		"                    WHEN g."+meas+"_historique < 10000 THEN 20",
		"                    ELSE                                      35",
		"                END AS pts_montant,",
		"                CASE",
		"                    WHEN g.mois_presence >= 60           THEN -10",
		"                    WHEN g.mois_presence >= 24           THEN  -5",
		"                    WHEN g.mois_presence >= 6            THEN   0",
		"                    ELSE                                       10",
		"                END AS pts_anciennete,",
		"                CASE",
		"                    WHEN g.dernier_evenement IS NULL     THEN 0",
		"                    WHEN g.dernier_evenement >= CURRENT_DATE - INTERVAL '90 days' THEN 15",
		"                    WHEN g.dernier_evenement >= CURRENT_DATE - INTERVAL '365 days' THEN 5",
		"                    ELSE                                      0",
		"                END AS pts_recence,",
		"                CASE",
		"                    WHEN COALESCE(g."+id(dim)+", '') = '' THEN 5",
		"                    ELSE                                      0",
		"                END AS pts_qualite",
		"    FROM        agrege AS g",
		"),",
		"",
		"score_brut AS (",
		"    SELECT      r.*,",
		"                r.pts_frequence",
		"              + r.pts_montant",
		"              + r.pts_anciennete",
		"              + r.pts_recence",
		"              + r.pts_qualite AS score_brut",
		"    FROM        regles AS r",
		"),",
		"",
		"bornes AS (",
		"    -- Normalisation sur le portefeuille du jour, pas sur une échelle fixe :",
		"    -- c'est le rang relatif qui est utilisé en aval, et une échelle figée",
		"    -- le ferait dériver à chaque campagne.",
		"    SELECT      MIN(score_brut) AS score_min,",
		"                MAX(score_brut) AS score_max",
		"    FROM        score_brut",
		")",
		"SELECT",
	)
	s.w.selectList("        ", []item{
		{"s." + id(key), ""},
		{"s." + id(dim), ""},
		{"s." + id(meas), ""},
		{"s.nb_evenements", ""},
		{"s.mois_presence", ""},
		{"s.pts_frequence", ""},
		{"s.pts_montant", ""},
		{"s.pts_anciennete", ""},
		{"s.pts_recence", ""},
		{"s.pts_qualite", ""},
		{"s.score_brut", ""},
		{"ROUND(100.0 * (s.score_brut - b.score_min)\n              / NULLIF(b.score_max - b.score_min, 0), 1)", "score"},
		{"NTILE(10) OVER (ORDER BY s.score_brut DESC)", "decile"},
		{"CASE\n                    WHEN s.score_brut >= 70 THEN 'ELEVE'\n                    WHEN s.score_brut >= 35 THEN 'MOYEN'\n                    ELSE                         'FAIBLE'\n                END", "classe"},
		{"CURRENT_DATE", "date_calcul"},
	})
	s.w.w(
		"FROM        score_brut AS s",
		"CROSS JOIN  bornes     AS b",
		"ORDER BY    s.score_brut DESC, s."+id(key),
	)
}
