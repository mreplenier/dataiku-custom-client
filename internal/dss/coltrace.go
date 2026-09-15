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
}

// LostEnd is a place the trail could not go further.
type LostEnd struct {
	Dataset string `json:"dataset"`
	Column  string `json:"column"`
	Recipe  string `json:"recipe,omitempty"`
	Reason  string `json:"reason"`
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

	kinds := map[string]model.NodeKind{}
	for _, n := range graph.Nodes {
		kinds[n.ID] = n.Kind
	}
	up, down := adjacency(graph)

	r := &tracer{
		client:  c,
		project: projectKey,
		kinds:   kinds,
		up:      up,
		down:    down,
		seen:    map[string]bool{},
		objects: map[string]bool{},
		queries: map[string]*QueryColumns{},
	}
	r.tables = c.datasetsByName(ctx, projectKey)

	r.objects[dataset] = true
	r.walkUp(ctx, trail, dataset, column, 0)
	r.walkDown(ctx, trail, dataset, column, 0)

	for _, n := range graph.Nodes {
		if r.objects[n.ID] {
			trail.Objects = append(trail.Objects, n.ID)
		}
	}
	return trail, nil
}

type tracer struct {
	client   *Client
	project  string
	kinds    map[string]model.NodeKind
	up, down map[string][]string
	tables   map[string]*DatasetSettings

	seen    map[string]bool
	objects map[string]bool
	steps   int

	mu      sync.Mutex
	queries map[string]*QueryColumns
}

// query reads and parses one recipe, once.
func (t *tracer) query(ctx context.Context, recipe string) *QueryColumns {
	t.mu.Lock()
	if q, ok := t.queries[recipe]; ok {
		t.mu.Unlock()
		return q
	}
	t.mu.Unlock()

	var q *QueryColumns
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
	}
	t.mu.Lock()
	t.queries[recipe] = q
	t.mu.Unlock()
	return q
}

// walkUp answers "where does this column come from".
func (t *tracer) walkUp(ctx context.Context, trail *ColumnTrail, dataset, column string, depth int) {
	key := "up|" + dataset + "|" + strings.ToLower(column)
	if t.seen[key] || t.steps > maxTrailSteps {
		return
	}
	t.seen[key] = true

	for _, recipe := range t.up[dataset] {
		if t.kinds[recipe] != model.KindRecipe {
			continue
		}
		q := t.query(ctx, recipe)
		if !q.Parsed {
			trail.Lost = append(trail.Lost, LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: q.Reason})
			continue
		}
		origin := findOrigin(q, column)
		if origin == nil {
			if !q.Star {
				trail.Lost = append(trail.Lost, LostEnd{
					Dataset: dataset, Column: column, Recipe: recipe,
					Reason: "cette requête ne produit pas de colonne de ce nom",
				})
				continue
			}
			// A SELECT * passes names through unchanged.
			origin = &ColumnOrigin{Name: column, Sources: []ColumnRef{{Column: column}}}
		}
		t.objects[recipe] = true

		inputs := t.datasetInputs(recipe)
		if len(origin.Sources) == 0 {
			trail.Lost = append(trail.Lost, LostEnd{
				Dataset: dataset, Column: column, Recipe: recipe,
				Reason: "calculée sans lire de colonne : " + shorten(origin.Expr),
			})
			continue
		}
		for _, src := range origin.Sources {
			from, why := t.resolve(q, inputs, src)
			if from == "" {
				trail.Lost = append(trail.Lost, LostEnd{
					Dataset: dataset, Column: column, Recipe: recipe, Reason: why,
				})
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
			})
			t.walkUp(ctx, trail, from, src.Column, depth+1)
		}
	}
}

// walkDown answers "what does this column end up in".
func (t *tracer) walkDown(ctx context.Context, trail *ColumnTrail, dataset, column string, depth int) {
	key := "down|" + dataset + "|" + strings.ToLower(column)
	if t.seen[key] || t.steps > maxTrailSteps {
		return
	}
	t.seen[key] = true

	for _, recipe := range t.down[dataset] {
		if t.kinds[recipe] != model.KindRecipe {
			continue
		}
		q := t.query(ctx, recipe)
		if !q.Parsed {
			trail.Lost = append(trail.Lost, LostEnd{Dataset: dataset, Column: column, Recipe: recipe, Reason: q.Reason})
			continue
		}
		inputs := t.datasetInputs(recipe)

		// Which of this recipe's outputs carry the column, and under what name.
		var carried []ColumnOrigin
		for _, col := range q.Columns {
			for _, src := range col.Sources {
				from, _ := t.resolve(q, inputs, src)
				if from == dataset && strings.EqualFold(src.Column, column) {
					carried = append(carried, col)
					break
				}
			}
		}
		if q.Star {
			carried = append(carried, ColumnOrigin{Name: column, Sources: []ColumnRef{{Column: column}}})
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
			for _, col := range carried {
				name := col.Name
				if name == "" {
					continue
				}
				t.steps++
				trail.Steps = append(trail.Steps, TrailStep{
					Recipe:      recipe,
					FromDataset: dataset, FromColumn: column,
					ToDataset: out, ToColumn: name,
					Derived: col.Derived,
					Expr:    derivedExpr(&col),
				})
				t.walkDown(ctx, trail, out, name, depth+1)
			}
		}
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
// Three ways, in order of certainty. The qualifier names an alias in the FROM,
// and that alias's table is a dataset's table — certain. The reference is
// unqualified and the recipe reads exactly one dataset — certain, because there
// is nowhere else it could be. Anything else is refused: an unqualified column
// in a join of four tables belongs to one of them, and picking is guessing.
func (t *tracer) resolve(q *QueryColumns, inputs []string, ref ColumnRef) (string, string) {
	if len(inputs) == 1 && ref.Qualifier == "" {
		return inputs[0], ""
	}
	if ref.Qualifier == "" {
		if len(inputs) == 0 {
			return "", "cette recipe ne lit aucun dataset de ce projet"
		}
		return "", "colonne « " + ref.Column + " » sans préfixe dans une requête qui lit " +
			strings.Join(inputs, ", ") + " : impossible de dire laquelle sans exécuter la requête"
	}

	// The alias, then the table it stands for.
	table := ref.Qualifier
	for _, f := range q.From {
		if f.Alias != "" && strings.EqualFold(f.Alias, ref.Qualifier) {
			table = f.Table
			break
		}
		if strings.EqualFold(f.Table, ref.Qualifier) {
			table = f.Table
			break
		}
	}
	for _, name := range inputs {
		if strings.EqualFold(name, table) {
			return name, ""
		}
		if s := t.tables[name]; s != nil {
			if got := fieldValue(s.Storage, "table"); got != "" && strings.EqualFold(got, table) {
				return name, ""
			}
		}
	}
	return "", "« " + table + " » ne correspond à aucun des datasets que cette recipe lit"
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
