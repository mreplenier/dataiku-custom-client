package dss

// Following one column across a whole flow.
//
// The parser next door answers the question for one query. This answers it for a
// project: given a dataset and a column, where did that column come from, and
// what does it end up in — reading each recipe on the way to learn what it
// renamed.
//
// The hard part is not the walk, it is the join between two vocabularies. A
// query names *tables* (`"ANALYTICS"."DKU"."CLIENTS"`); a flow names *datasets*
// (`clients`). Nothing in either says they are the same thing except the
// dataset's own address, which is why this needs the dataset listing as well as
// the recipes. Where the join cannot be made the trail stops and says so, which
// is the same rule the parser follows: a link that was guessed would be believed.

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"dku/internal/model"
)

// ColumnTrail is where a column comes from and what it feeds.
type ColumnTrail struct {
	Project string `json:"project"`
	Dataset string `json:"dataset"`
	Column  string `json:"column"`

	// Steps is every hop the trail made, upstream and down. Each says which
	// recipe it went through and whether the column was renamed or computed.
	Steps []TrailStep `json:"steps,omitempty"`

	// Objects is what to light on the flow: every dataset the column passes
	// through and every recipe that carries it.
	Objects []string `json:"objects,omitempty"`

	// Lost is where it stopped, and why. The most important field here: a trail
	// that ends without saying where would be read as a trail that ended because
	// there was nothing more.
	Lost []LostEnd `json:"lost,omitempty"`
}

// TrailStep is one hop: a column of one dataset becoming a column of another.
type TrailStep struct {
	Recipe string `json:"recipe"`

	FromDataset string `json:"fromDataset"`
	FromColumn  string `json:"fromColumn"`
	ToDataset   string `json:"toDataset"`
	ToColumn    string `json:"toColumn"`

	// Derived says the column was computed rather than copied — summed, cased,
	// concatenated. The trail follows it either way and the distinction is kept,
	// because "ca vient de montant, agrégé" is a different fact from "id vient
	// de client_id".
	Derived bool `json:"derived,omitempty"`

	// Expr is what the recipe wrote, when that is worth showing: the expression
	// a derived column came out of.
	Expr string `json:"expr,omitempty"`

	// Kind is the sort of computation, for a derived column: "agg", "window",
	// "case", "cast", "func" or "expr". "calculé" says a column was computed;
	// "agrégé" says it was computed and no longer has the grain of its source.
	Kind string `json:"kind,omitempty"`

	// Inner is the expression that computed the column further down, when the
	// recipe's own expression only wraps or recopies it.
	Inner string `json:"inner,omitempty"`

	// Site is where the recipe's code writes the column this hop produced, so
	// that the page can show the expression as written and open the code on it.
	Site *ColumnSite `json:"site,omitempty"`

	// Note is what is worth knowing about *how* this hop was read, when the
	// query did not name the column: a `SELECT *` carries it without spelling
	// it, and where it came from was then settled by the schemas rather than by
	// the query. The hop is real either way; the note is how it was established,
	// and it is shown rather than folded away.
	Note string `json:"note,omitempty"`

	// ByName says the hop was not read at all: the recipe in between could not
	// be, and the two ends are joined because they carry a column of the same
	// name. It is a lead, not a lineage, and is drawn as one; Note says why the
	// reading failed and which recipes the hop jumps over.
	ByName bool `json:"byName,omitempty"`
}

// LostEnd is a place the trail could not go further.
type LostEnd struct {
	Dataset string `json:"dataset"`
	Column  string `json:"column"`
	Recipe  string `json:"recipe,omitempty"`
	Reason  string `json:"reason"`

	// Origin says the column is *born* here — a literal, a COUNT(*), a date
	// taken from the clock — and not that a reading failed. It stops the trail
	// all the same, so it is listed with the ends, but nothing was missed and
	// it is not an impasse to the person reading.
	Origin bool `json:"origin,omitempty"`
}

// lose records a dead end once: the same recipe failing to read the same column
// for the same reason is one remark, however many outputs asked.
func (c *ColumnTrail) lose(end LostEnd) {
	for _, got := range c.Lost {
		if got == end {
			return
		}
	}
	c.Lost = append(c.Lost, end)
}

// maxTrailSteps stops a flow with a cycle, or one big enough that the answer
// would be the whole project, from becoming an unbounded walk.
const maxTrailSteps = 400

// TraceColumn follows a column up and down a project's flow.
//
// The recipes are read lazily and only along the path: a trail through six steps
// reads six recipes, not the four hundred a project holds.
func (c *Client) TraceColumn(ctx context.Context, projectKey string, graph *model.Graph, dataset, column string) (*ColumnTrail, error) {
	trail := &ColumnTrail{Project: projectKey, Dataset: dataset, Column: column}
	if graph == nil {
		return trail, nil
	}

	r := c.newTracer(ctx, projectKey, graph, dataset, maxTrailSteps)
	r.walkUp(ctx, trail, dataset, column, 0)
	r.walkDown(ctx, trail, dataset, column, 0)

	for _, n := range graph.Nodes {
		if r.objects[n.ID] {
			trail.Objects = append(trail.Objects, n.ID)
		}
	}
	r.locate(trail)
	return trail, nil
}

// newTracer readies a walk from one dataset: the graph indexed, the recipes
// around it read in one wave, and the listing that joins tables to datasets.
func (c *Client) newTracer(ctx context.Context, projectKey string, graph *model.Graph, dataset string, limit int) *tracer {
	kinds := map[string]model.NodeKind{}
	subtypes := map[string]string{}
	for _, n := range graph.Nodes {
		kinds[n.ID] = n.Kind
		subtypes[n.ID] = n.SubType
	}
	up, down := adjacency(graph)

	r := &tracer{
		client:   c,
		project:  projectKey,
		kinds:    kinds,
		subtypes: subtypes,
		up:       up,
		down:     down,
		limit:    limit,
		seen:     map[string]bool{},
		objects:  map[string]bool{},
		queries:  map[string]*QueryColumns{},
		code:     map[string]string{},
	}
	// The listing is only read once the walk starts, so it is fetched during
	// the prefetch rather than before it: one after the other, a trail cost a
	// listing of every dataset and then the recipes around it.
	tables := make(chan map[string]*DatasetSettings, 1)
	go func() { tables <- c.datasetsByName(ctx, projectKey) }()

	r.objects[dataset] = true
	r.prefetch(ctx, dataset)
	r.tables = <-tables
	return r
}

type tracer struct {
	client   *Client
	project  string
	kinds    map[string]model.NodeKind
	subtypes map[string]string
	up, down map[string][]string
	tables   map[string]*DatasetSettings
	// limit is how many hops the walk makes before it gives up on the rest.
	limit int

	seen    map[string]bool
	objects map[string]bool
	steps   int

	mu      sync.Mutex
	queries map[string]*QueryColumns
	// code is the text of each SQL recipe read, which is what the sites are
	// located in.
	code map[string]string
}

// locate says, for every hop, where its recipe's code writes the column.
func (t *tracer) locate(trail *ColumnTrail) {
	type key struct{ recipe, column string }
	sites := map[key]*ColumnSite{}
	for i := range trail.Steps {
		step := &trail.Steps[i]
		k := key{step.Recipe, strings.ToLower(step.ToColumn)}
		site, done := sites[k]
		if !done {
			if code := t.code[step.Recipe]; code != "" {
				site = LocateColumn(code, step.ToColumn)
			}
			sites[k] = site
		}
		step.Site = site
	}
}

// query reads and parses one recipe, once — and once for the next trail too,
// when it was read lately and nothing has written to the project since.
func (t *tracer) query(ctx context.Context, recipe string) *QueryColumns {
	t.mu.Lock()
	if q, ok := t.queries[recipe]; ok {
		t.mu.Unlock()
		return q
	}
	t.mu.Unlock()

	if kept, ok := t.client.recipes.get(t.project, recipe); ok {
		t.mu.Lock()
		t.queries[recipe], t.code[recipe] = kept.q, kept.code
		t.mu.Unlock()
		return kept.q
	}

	var q *QueryColumns
	var code string
	rp, err := t.client.Recipe(ctx, t.project, recipe)
	switch {
	case err != nil:
		q = &QueryColumns{Reason: "recipe illisible : " + err.Error()}
	case !IsCodeRecipe(rp.Type()):
		q = &QueryColumns{Reason: "recipe " + rp.Type() + " : son paramétrage n'est pas une requête"}
	case !strings.Contains(strings.ToLower(rp.Type()), "sql"):
		q = &QueryColumns{Reason: "recipe " + rp.Type() + " : ce n'est pas du SQL"}
	default:
		q = ReadQueryColumns(rp.Payload)
		code = rp.Payload
	}
	t.mu.Lock()
	t.queries[recipe], t.code[recipe] = q, code
	t.mu.Unlock()
	// A recipe that could not be read is read again next time: the failure may
	// have been a moment's.
	if err == nil {
		t.client.recipes.put(t.project, recipe, memoRecipe{q: q, code: code})
	}
	return q
}

// maxPrefetch is how many recipes are read up front. Sixty-four covers the whole
// neighbourhood of a column on any project anyone has opened this on, and it is
// a burst the client's own concurrency limit already holds down to a trickle.
const maxPrefetch = 64

// prefetch reads the recipes around the starting dataset in one wave.
//
// The walk is a chain of round trips otherwise: read a recipe, learn which
// dataset to go to, read the next. Every one of those waits for the one before
// it, and on an instance across a VPN a trail of ten hops is ten times the
// latency for reads that could all have been asked for at once — the graph
// already says which recipes are in the neighbourhood, before a single one of
// them is read.
//
// Nothing is guessed here and nothing is wasted that the walk would not have
// asked for anyway in the usual case: it reads the recipes *around* the column,
// nearest first, and stops at sixty-four. Past that the walk falls back to
// reading them one at a time, exactly as it did.
func (t *tracer) prefetch(ctx context.Context, dataset string) {
	names := t.nearby(dataset, maxPrefetch)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			t.query(ctx, name)
		}(name)
	}
	wg.Wait()
}

// nearby is the recipes around a dataset, nearest first, in both directions.
func (t *tracer) nearby(dataset string, limit int) []string {
	seen := map[string]bool{dataset: true}
	out := make([]string, 0, limit)
	frontier := []string{dataset}
	for len(frontier) > 0 && len(out) < limit {
		var next []string
		for _, ref := range frontier {
			for _, neighbour := range append(append([]string{}, t.up[ref]...), t.down[ref]...) {
				if seen[neighbour] {
					continue
				}
				seen[neighbour] = true
				next = append(next, neighbour)
				if t.kinds[neighbour] == model.KindRecipe {
					if out = append(out, neighbour); len(out) == limit {
						return out
					}
				}
			}
		}
		frontier = next
	}
	return out
}

// walkUp answers "where does this column come from".
func (t *tracer) walkUp(ctx context.Context, trail *ColumnTrail, dataset, column string, depth int) {
	key := "up|" + dataset + "|" + strings.ToLower(column)
	if t.seen[key] || t.steps > t.limit {
		return
	}
	t.seen[key] = true

	for _, recipe := range t.up[dataset] {
		if t.kinds[recipe] != model.KindRecipe {
			continue
		}
		q := t.query(ctx, recipe)
		if !q.Parsed {
			t.crossUp(ctx, trail, recipe, dataset, column, column, t.datasetInputs(recipe), q.Reason, depth)
			continue
		}
		inputs := t.datasetInputs(recipe)
		origin := findOrigin(q, column)
		if origin == nil {
			if !q.StarCarries(column) {
				trail.lose(LostEnd{
					Dataset: dataset, Column: column, Recipe: recipe,
					Reason: "cette requête ne produit pas de colonne de ce nom",
				})
				continue
			}
			// A `*` carries the column without naming it, and a query that does
			// not name its columns is not a query that lost them: the column is
			// in the star. This hops straight over the recipe rather than
			// stopping — the reason the walk goes through the star on its own
			// path is that an unnamed column has no qualifier to resolve, so
			// which input it came from is settled by the inputs themselves.
			t.objects[recipe] = true
			t.walkUpStar(ctx, trail, q, inputs, recipe, dataset, column, depth)
			continue
		}
		t.objects[recipe] = true

		if origin.Unread != "" {
			trail.lose(LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: origin.Unread})
		}
		if len(origin.Sources) == 0 {
			if origin.Unread == "" {
				trail.lose(LostEnd{
					Dataset: dataset, Column: column, Recipe: recipe, Origin: true,
					Reason: "née ici, calculée sans lire de colonne : " + shorten(origin.Expr),
				})
			}
			continue
		}
		for _, src := range origin.Sources {
			froms, note, why := t.resolve(q, inputs, src)
			if len(froms) == 0 {
				t.crossUp(ctx, trail, recipe, dataset, column, src.Column, inputs, why, depth)
				continue
			}
			for _, from := range froms {
				if t.lacks(from, src.Column) {
					t.crossUp(ctx, trail, recipe, dataset, column, src.Column, []string{from},
						"la requête lit « "+src.Column+" » dans "+from+", dont le schéma déclaré n'a pas cette colonne", depth)
					continue
				}
				t.steps++
				t.objects[from] = true
				trail.Steps = append(trail.Steps, TrailStep{
					Recipe:      recipe,
					FromDataset: from, FromColumn: src.Column,
					ToDataset: dataset, ToColumn: column,
					Derived: origin.Derived,
					Expr:    derivedExpr(origin),
					Kind:    origin.Kind,
					Inner:   shorten(origin.Inner),
					Note:    note,
				})
				t.walkUp(ctx, trail, from, src.Column, depth+1)
			}
		}
	}
}

// walkUpStar follows a column back through a `SELECT *`.
//
// The star says the column passed through; it does not say from which of the
// tables read. What answers that is the declared schema of each of them — a star
// emits the columns of what it reads, so an input whose schema has no column of
// this name did not produce it. That is a reading, not a guess, and where it
// leaves more than one input standing the trail goes through all of them and
// says so on the hop rather than picking one. Where it leaves none, the trail
// stops: drawing a link to every input would be drawing a guess.
func (t *tracer) walkUpStar(ctx context.Context, trail *ColumnTrail, q *QueryColumns, inputs []string, recipe, dataset, column string, depth int) {
	covered, why := t.starCovers(q, inputs)
	if len(covered) == 0 {
		t.crossUp(ctx, trail, recipe, dataset, column, column, inputs, why, depth)
		return
	}
	from, note := t.narrowToSchema(covered, column)
	if len(from) == 0 {
		t.crossUp(ctx, trail, recipe, dataset, column, column, covered, note, depth)
		return
	}
	for _, src := range from {
		t.steps++
		t.objects[src] = true
		trail.Steps = append(trail.Steps, TrailStep{
			Recipe:      recipe,
			FromDataset: src, FromColumn: column,
			ToDataset: dataset, ToColumn: column,
			Note: note,
		})
		t.walkUp(ctx, trail, src, column, depth+1)
	}
}

// starCovers is the datasets a query's stars pass through, which is every input
// under a bare `*` and only the named ones under `a.*`.
func (t *tracer) starCovers(q *QueryColumns, inputs []string) ([]string, string) {
	if len(inputs) == 0 {
		return nil, "cette recipe ne lit aucun dataset de ce projet"
	}
	if q.StarBare || len(q.StarQualifiers) == 0 {
		return inputs, ""
	}
	var out []string
	var missed []string
	for _, qualifier := range q.StarQualifiers {
		name, table := t.datasetFor(q, inputs, qualifier)
		if name == "" {
			missed = append(missed, table)
			continue
		}
		if !contains(out, name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, "« " + strings.Join(missed, ", ") + ".* » ne correspond à aucun des datasets que cette recipe lit"
	}
	return out, ""
}

// narrowToSchema keeps, of the datasets a star covers, those whose declared
// schema carries the column — and says what it could not settle. Nothing kept
// means nothing could be read, and the string is then why.
func (t *tracer) narrowToSchema(covered []string, column string) ([]string, string) {
	if len(covered) == 1 {
		if t.lacks(covered[0], column) {
			return nil, "colonne portée par « * » : le schéma déclaré de " + covered[0] + " n'a pas cette colonne"
		}
		return covered, ""
	}
	var declared []string
	for _, name := range covered {
		s := t.tables[name]
		if s == nil {
			continue
		}
		for _, col := range s.Columns {
			if strings.EqualFold(col.Name, column) {
				declared = append(declared, name)
				break
			}
		}
	}
	all := strings.Join(covered, ", ")
	switch {
	case len(declared) == 1:
		return declared, "colonne portée par « * » : de " + all + ", seul " + declared[0] + " la déclare"
	case len(declared) > 1:
		return declared, "colonne portée par « * » : " + strings.Join(declared, " et ") + " la déclarent, les deux chemins sont montrés"
	default:
		// No schema says anything. The star does carry the column, but which
		// input it came out of is not readable, and a link to each of them
		// would put the column in tables that do not have it.
		return nil, "colonne portée par « * » : aucun schéma déclaré ne dit laquelle de " + all + " la porte"
	}
}

// walkDown answers "what does this column end up in".
func (t *tracer) walkDown(ctx context.Context, trail *ColumnTrail, dataset, column string, depth int) {
	key := "down|" + dataset + "|" + strings.ToLower(column)
	if t.seen[key] || t.steps > t.limit {
		return
	}
	t.seen[key] = true

	for _, recipe := range t.down[dataset] {
		if t.kinds[recipe] != model.KindRecipe {
			continue
		}
		q := t.query(ctx, recipe)
		if !q.Parsed {
			t.crossDown(ctx, trail, recipe, dataset, column, q.Reason, depth)
			continue
		}
		inputs := t.datasetInputs(recipe)

		// Which of this recipe's outputs carry the column, and under what name.
		type carry struct {
			col  ColumnOrigin
			note string
			// star: carried by a `*` rather than named by the query.
			star bool
		}
		var carried []carry
		for _, col := range q.Columns {
			for _, src := range col.Sources {
				if !strings.EqualFold(src.Column, column) {
					continue
				}
				froms, note, why := t.resolve(q, inputs, src)
				if len(froms) == 0 {
					// A column of this name is read here and which table it
					// belongs to cannot be said: it may well be this one, so
					// the trail stops and says so rather than dropping the
					// recipe as if it had not read the column.
					if contains(inputs, dataset) {
						trail.lose(LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: why})
					}
					continue
				}
				if contains(froms, dataset) {
					carried = append(carried, carry{col: col, note: note})
					break
				}
			}
		}
		// The star, if this dataset is under it. Downstream there is nothing to
		// settle: a `*` over what it reads emits this column, under this name.
		// `a.*` is the one case that needs asking, because it carries a and not
		// what is joined to it.
		if q.StarCarries(column) {
			if covered, _ := t.starCovers(q, inputs); contains(covered, dataset) {
				carried = append(carried, carry{col: ColumnOrigin{Name: column, Sources: []ColumnRef{{Column: column}}}, star: true})
			}
		}
		if len(carried) == 0 {
			continue
		}
		t.objects[recipe] = true

		for _, out := range t.down[recipe] {
			if t.kinds[out] != model.KindDataset {
				continue
			}
			t.objects[out] = true
			for _, c := range carried {
				col := c.col
				name := col.Name
				if name == "" {
					continue
				}
				// What lands in a table is what its schema declares. A `*`
				// emits every column of what it reads, and the ones the output
				// does not declare did not land there — this is the usual case,
				// not a failure. A column the query names and the schema does
				// not is a disagreement between the two, and is said.
				if t.lacks(out, name) {
					if !c.star {
						trail.lose(LostEnd{
							Dataset: dataset, Column: column, Recipe: recipe,
							Reason: "la requête produit « " + name + " », que le schéma déclaré de " + out + " n'a pas",
						})
					}
					continue
				}
				t.steps++
				trail.Steps = append(trail.Steps, TrailStep{
					Recipe:      recipe,
					FromDataset: dataset, FromColumn: column,
					ToDataset: out, ToColumn: name,
					Derived: col.Derived,
					Expr:    derivedExpr(&col),
					Kind:    col.Kind,
					Inner:   shorten(col.Inner),
					Note:    c.note,
				})
				t.walkDown(ctx, trail, out, name, depth+1)
			}
		}
	}
}

// maxByNameHops is how many recipes a hop by name may jump over. Past a few,
// a column of the same name is a coincidence more often than it is the same
// column — `dt_partition` is in every table of a project.
const maxByNameHops = 4

// nameMatch is a dataset found to declare a column of the name looked for,
// and the recipes crossed to get there after the one the walk could not read.
type nameMatch struct {
	dataset, column string
	through         []string
}

// sameName looks, from the datasets given, for the nearest that declare a
// column of this name in their schema — upstream or down.
//
// Nearest: the search stops at the first ring where anything answers. A
// dataset that declares the column is not looked past either, since what is
// beyond it is that dataset's own lineage, which the walk then reads. Only
// declared schemas answer: a table nobody has described is looked past, not
// taken for one that has the column.
func (t *tracer) sameName(start []string, column string, up bool) []nameMatch {
	type at struct {
		dataset string
		through []string
	}
	seen := map[string]bool{}
	var front []at
	for _, name := range start {
		if !seen[name] {
			seen[name] = true
			front = append(front, at{dataset: name})
		}
	}
	for ring := 0; len(front) > 0 && ring < maxByNameHops; ring++ {
		var found []nameMatch
		var next []at
		for _, a := range front {
			if name, ok := t.declares(a.dataset, column); ok {
				found = append(found, nameMatch{dataset: a.dataset, column: name, through: a.through})
				continue
			}
			step := t.down
			if up {
				step = t.up
			}
			for _, recipe := range step[a.dataset] {
				if t.kinds[recipe] != model.KindRecipe {
					continue
				}
				for _, far := range step[recipe] {
					if t.kinds[far] != model.KindDataset || seen[far] {
						continue
					}
					seen[far] = true
					through := append(append([]string{}, a.through...), recipe)
					next = append(next, at{dataset: far, through: through})
				}
			}
		}
		if len(found) > 0 {
			return found
		}
		front = next
	}
	return nil
}

// declares is the column of a dataset's declared schema that has this name,
// as the schema spells it.
func (t *tracer) declares(dataset, column string) (string, bool) {
	s := t.tables[dataset]
	if s == nil {
		return "", false
	}
	for _, c := range s.Columns {
		if strings.EqualFold(c.Name, column) {
			return c.Name, true
		}
	}
	return "", false
}

// byNameNote is what a hop by name says about itself: that it was not read,
// why, and what it jumps over.
func byNameNote(why string, m nameMatch, matches int) string {
	note := "≈ relié par le nom, sans lecture : " + why
	if len(m.through) > 0 {
		note += " ; la colonne ne réapparaît qu'après " + strings.Join(m.through, ", ")
	}
	if matches > 1 {
		note += " ; " + strconv.Itoa(matches) + " datasets ont une colonne de ce nom, tous montrés"
	}
	return note
}

// noNameNote is what an impasse adds when nothing near it has the name.
const noNameNote = " — et aucun dataset à moins de quatre recipes n'a de colonne de ce nom"

// crossUp is where the upstream walk goes when a recipe does not say where a
// column comes from: to the nearest datasets above it that declare a column
// named what was being looked for, as a hop marked as such. With nothing
// there, the impasse is recorded as it was.
//
// lookFor is the name to look for, which is the column the query read when it
// named one and the column itself when it did not. from is where to start.
func (t *tracer) crossUp(ctx context.Context, trail *ColumnTrail, recipe, dataset, column, lookFor string, from []string, why string, depth int) {
	matches := t.sameName(from, lookFor, true)
	if len(matches) == 0 {
		trail.lose(LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: why + noNameNote})
		return
	}
	t.objects[recipe] = true
	for _, m := range matches {
		t.steps++
		t.objects[m.dataset] = true
		for _, r := range m.through {
			t.objects[r] = true
		}
		trail.Steps = append(trail.Steps, TrailStep{
			Recipe:      recipe,
			FromDataset: m.dataset, FromColumn: m.column,
			ToDataset: dataset, ToColumn: column,
			Note:   byNameNote(why, m, len(matches)),
			ByName: true,
		})
		t.walkUp(ctx, trail, m.dataset, m.column, depth+1)
	}
}

// crossDown is crossUp's other half: a recipe that could not be read, and the
// nearest datasets below it that declare a column of this name.
func (t *tracer) crossDown(ctx context.Context, trail *ColumnTrail, recipe, dataset, column, why string, depth int) {
	var outs []string
	for _, out := range t.down[recipe] {
		if t.kinds[out] == model.KindDataset {
			outs = append(outs, out)
		}
	}
	matches := t.sameName(outs, column, false)
	if len(matches) == 0 {
		trail.lose(LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: why + noNameNote})
		return
	}
	t.objects[recipe] = true
	for _, m := range matches {
		t.steps++
		t.objects[m.dataset] = true
		for _, r := range m.through {
			t.objects[r] = true
		}
		trail.Steps = append(trail.Steps, TrailStep{
			Recipe:      recipe,
			FromDataset: dataset, FromColumn: column,
			ToDataset: m.dataset, ToColumn: m.column,
			Note:   byNameNote(why, m, len(matches)),
			ByName: true,
		})
		t.walkDown(ctx, trail, m.dataset, m.column, depth+1)
	}
}

// datasetInputs is the datasets a recipe reads, by name.
func (t *tracer) datasetInputs(recipe string) []string {
	var out []string
	for _, ref := range t.up[recipe] {
		if t.kinds[ref] == model.KindDataset {
			out = append(out, ref)
		}
	}
	return out
}

// resolve is the join between the two vocabularies: a column reference in a
// query, and the dataset it belongs to.
//
// Four ways, in order of certainty. The qualifier names an alias in the FROM,
// and that alias's table is a dataset's table — certain. The reference is
// unqualified and the recipe reads exactly one dataset — certain, because there
// is nowhere else it could be. The reference is unqualified in a join and the
// declared schemas settle it — a database refuses a bare name two of its tables
// have, so a schema that names it once is a reading, not a pick. Anything else
// is refused: an unqualified column whose owner no schema can name is a guess.
//
// note says how the hop was established when it was not by the query itself.
func (t *tracer) resolve(q *QueryColumns, inputs []string, ref ColumnRef) (names []string, note, why string) {
	if len(inputs) == 1 && ref.Qualifier == "" {
		return inputs[:1], "", ""
	}
	if ref.Qualifier == "" {
		if len(inputs) == 0 {
			return nil, "", "cette recipe ne lit aucun dataset de ce projet"
		}
		return t.resolveBySchema(q, inputs, ref.Column)
	}

	name, table := t.datasetFor(q, inputs, ref.Qualifier)
	if name == "" {
		return nil, "", "« " + table + " » ne correspond à aucun des datasets que cette recipe lit"
	}
	return []string{name}, "", ""
}

// resolveBySchema settles a bare column of a join by asking the tables the
// query reads which of them declares it.
//
// Only the tables the final FROM names are asked: a dataset read somewhere
// else in the recipe cannot be what a bare name in this SELECT refers to. And
// only when every one of them has a schema to ask — an empty schema is not a
// table without that column, it is a table nobody has said anything about, and
// reading "not declared" out of it would be the guess this exists to avoid.
func (t *tracer) resolveBySchema(q *QueryColumns, inputs []string, column string) ([]string, string, string) {
	read, elsewhere := t.readDatasets(q, inputs)
	all := strings.Join(read, ", ")
	fail := "colonne « " + column + " » sans préfixe dans une requête qui lit " + all

	var declared, unknown []string
	for _, name := range read {
		s := t.tables[name]
		if s == nil || len(s.Columns) == 0 {
			unknown = append(unknown, name)
			continue
		}
		for _, col := range s.Columns {
			if strings.EqualFold(col.Name, column) {
				declared = append(declared, name)
				break
			}
		}
	}
	switch {
	case len(unknown) > 0:
		return nil, "", fail + " : le schéma de " + strings.Join(unknown, ", ") +
			" n'est pas déclaré, impossible de dire laquelle la porte"
	case len(declared) == 1:
		return declared, "colonne sans préfixe : de " + all + ", seul " + declared[0] + " la déclare", ""
	case len(declared) > 1:
		return declared, "colonne sans préfixe : " + strings.Join(declared, " et ") +
			" la déclarent (jointure USING ?), les deux chemins sont montrés", ""
	}
	if len(elsewhere) > 0 {
		return nil, "", fail + " : aucun de leurs schémas ne la déclare, elle peut venir de « " +
			strings.Join(elsewhere, " », « ") + " », qui n'est pas un dataset de cette recipe"
	}
	return nil, "", fail + " : aucun de leurs schémas ne la déclare"
}

// readDatasets is the inputs the final FROM names, or all of them when the FROM
// cannot be matched to any — the case where narrowing would leave nothing to
// ask. elsewhere is the tables the FROM names that are none of the recipe's
// inputs: a bare column that no input declares may be one of theirs.
func (t *tracer) readDatasets(q *QueryColumns, inputs []string) (read, elsewhere []string) {
	for _, f := range q.From {
		name, table := t.datasetFor(q, inputs, f.Table)
		switch {
		case name == "":
			if !contains(elsewhere, table) {
				elsewhere = append(elsewhere, table)
			}
		case !contains(read, name):
			read = append(read, name)
		}
	}
	if len(read) == 0 {
		return inputs, nil
	}
	return read, elsewhere
}

// datasetFor is the qualifier half of that join, on its own because a star has a
// qualifier and no column: the alias, then the table it stands for, then the
// dataset whose address is that table. The table is returned either way, so a
// failure can say what it was looking for.
func (t *tracer) datasetFor(q *QueryColumns, inputs []string, qualifier string) (name, table string) {
	table = qualifier
	for _, f := range q.From {
		if f.Alias != "" && strings.EqualFold(f.Alias, qualifier) {
			table = f.Table
			break
		}
		if strings.EqualFold(f.Table, qualifier) {
			table = f.Table
			break
		}
	}
	written := t.withProjectKey(table)
	for _, name := range inputs {
		if strings.EqualFold(name, table) {
			return name, table
		}
		if s := t.tables[name]; s != nil {
			if got := fieldValue(s.Storage, "table"); got != "" && strings.EqualFold(t.withProjectKey(got), written) {
				return name, table
			}
		}
	}
	return "", table
}

// withProjectKey writes out `${projectKey}` in a table name. DSS stores a
// table as `${projectKey}_CLIENTS`, and a query may spell it either way —
// `${projectKey}_clients` or `PROJET_clients`, typed out. The project key is
// known, so the two are the same name; any other variable is left as it is.
func (t *tracer) withProjectKey(table string) string {
	return strings.ReplaceAll(table, "${projectKey}", t.project)
}

// lacks says a dataset declares a schema and the column is not in it. A table
// with no declared schema lacks nothing: nothing is known about it, and that is
// not the same as knowing the column is not there.
func (t *tracer) lacks(dataset, column string) bool {
	s := t.tables[dataset]
	if s == nil || len(s.Columns) == 0 {
		return false
	}
	for _, c := range s.Columns {
		if strings.EqualFold(c.Name, column) {
			return false
		}
	}
	return true
}

func contains(list []string, want string) bool {
	for _, got := range list {
		if got == want {
			return true
		}
	}
	return false
}

// findOrigin is the query's account of one of its output columns.
func findOrigin(q *QueryColumns, column string) *ColumnOrigin {
	for i := range q.Columns {
		if q.Columns[i].Name != "" && strings.EqualFold(q.Columns[i].Name, column) {
			return &q.Columns[i]
		}
	}
	return nil
}

// derivedExpr is the expression worth showing beside a step, and nothing for a
// plain rename — where the expression is the column name again.
func derivedExpr(c *ColumnOrigin) string {
	if c == nil || !c.Derived {
		return ""
	}
	return shorten(c.Expr)
}

func shorten(expr string) string {
	expr = strings.Join(strings.Fields(expr), " ")
	if len(expr) <= 90 {
		return expr
	}
	return expr[:87] + "…"
}
