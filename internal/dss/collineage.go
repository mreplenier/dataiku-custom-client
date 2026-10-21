package dss

// Every column of a dataset, followed at once.
//
// The trail answers for one column; this answers for a dataset, which is what
// someone looking at a table asks: where does each of these come from, and
// what is made of them. It is the same walk run from every column of the
// declared schema with one tracer, and the tracer's own memory of where it has
// been is what makes that a union rather than a sum: two columns that both come
// from clients.client_id cross that hop once.
//
// What it does not do is walk sideways. The lineage of a table is what its
// columns are made of and what is made of them — not the other columns of the
// tables upstream, which would make the answer every column of the project.

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"dku/internal/model"
)

// maxLineageSteps is the trail's bound, for a whole table. A dataset of sixty
// columns at four hops each is well under it; a project where it is reached is
// one where the picture would be unreadable anyway, and the answer says it was
// cut rather than drawing the first part as if it were all.
const maxLineageSteps = 3000

// DatasetLineage is where every column of a dataset comes from and goes to.
type DatasetLineage struct {
	Project string `json:"project"`
	Dataset string `json:"dataset"`

	// Tables is every dataset a column of this one passes through, this one
	// included, each with the columns the lineage touches.
	Tables []LineageTable `json:"tables"`

	// Links are the hops, column to column.
	Links []TrailStep `json:"links,omitempty"`

	// Lost are the places a column could not be followed further. Side says
	// whether the column's past or its future stopped there.
	Lost []LineageEnd `json:"lost,omitempty"`

	// Stops are the recipes the lineage reached and could not read at all — a
	// Python recipe, a visual one, one that failed to load. Every column that
	// runs into one is in Lost too, marked Stop; this is the recipe once, for
	// the view that names it once among its impasses.
	Stops []LineageStop `json:"stops,omitempty"`

	// Reason is set when there was nothing to follow from — a dataset whose
	// schema is not declared has no columns to start from, and saying so is
	// the answer.
	Reason string `json:"reason,omitempty"`

	// Partial is set when the walk hit its bound before it was done.
	Partial string `json:"partial,omitempty"`
}

// LineageTable is one dataset of the lineage and the columns of it that take
// part.
type LineageTable struct {
	Name string `json:"name"`

	// Columns are in the order the dataset's schema declares them. For the
	// dataset asked about that is every column; for the others, only those a
	// link reaches.
	Columns []DatasetColumn `json:"columns"`

	// Others is how many declared columns the lineage does not touch, which a
	// table that shows only some of its columns has to say.
	Others int `json:"others,omitempty"`

	// Undeclared says the table has no declared schema to read types and
	// order from: its columns are only the names the links gave them.
	Undeclared bool `json:"undeclared,omitempty"`
}

// LineageEnd is a LostEnd with the direction it was met in.
type LineageEnd struct {
	LostEnd
	// Side is "up" when the recipe that could not be read writes the dataset,
	// "down" when it reads it.
	Side string `json:"side"`
	// Stop says the whole recipe was unreadable, and not just this column of it.
	Stop bool `json:"stop,omitempty"`
}

// LineageStop is a recipe the lineage could not read.
type LineageStop struct {
	Recipe string `json:"recipe"`
	Type   string `json:"type"`
	Side   string `json:"side"`
	Reason string `json:"reason"`
}

// TraceDataset follows every declared column of a dataset up and down the flow.
func (c *Client) TraceDataset(ctx context.Context, projectKey string, graph *model.Graph, dataset string) (*DatasetLineage, error) {
	out := &DatasetLineage{Project: projectKey, Dataset: dataset}
	if graph == nil {
		out.Reason = "le flow du projet n'a pas pu être lu"
		return out, nil
	}
	t := c.newTracer(ctx, projectKey, graph, dataset, maxLineageSteps)
	start := t.tables[dataset]
	if start == nil || len(start.Columns) == 0 {
		out.Tables = []LineageTable{{Name: dataset, Undeclared: true}}
		out.Reason = "le schéma de " + dataset + " n'est pas déclaré : il n'y a pas de colonne d'où partir"
		return out, nil
	}

	trail := &ColumnTrail{Project: projectKey, Dataset: dataset}
	for _, col := range start.Columns {
		t.walkUp(ctx, trail, dataset, col.Name, 0)
		t.walkDown(ctx, trail, dataset, col.Name, 0)
	}
	if t.steps > t.limit {
		out.Partial = "lineage coupé après " + strconv.Itoa(t.limit) + " étapes : le reste n'est pas montré"
	}
	return assembleLineage(out, trail, t, start), nil
}

// assembleLineage turns the walk into tables: which datasets, which of their
// columns, in which order. Apart from TraceDataset so that it can be tested on a
// trail written by hand.
func assembleLineage(out *DatasetLineage, trail *ColumnTrail, t *tracer, start *DatasetSettings) *DatasetLineage {
	used := map[string]map[string]string{} // table -> lower(column) -> as named
	touch := func(table, column string) {
		if used[table] == nil {
			used[table] = map[string]string{}
		}
		if _, ok := used[table][strings.ToLower(column)]; !ok {
			used[table][strings.ToLower(column)] = column
		}
	}

	seen := map[TrailStep]bool{}
	for _, s := range trail.Steps {
		if seen[s] {
			continue
		}
		seen[s] = true
		out.Links = append(out.Links, s)
		touch(s.FromDataset, s.FromColumn)
		touch(s.ToDataset, s.ToColumn)
	}
	stopped := map[string]bool{}
	for _, l := range trail.Lost {
		side := "down"
		if contains(t.up[l.Dataset], l.Recipe) {
			side = "up"
		}
		end := LineageEnd{LostEnd: l, Side: side}
		if q := t.queries[l.Recipe]; q != nil && !q.Parsed {
			end.Stop = true
			if !stopped[l.Recipe] {
				stopped[l.Recipe] = true
				out.Stops = append(out.Stops, LineageStop{
					Recipe: l.Recipe, Type: t.subtypes[l.Recipe], Side: side, Reason: q.Reason,
				})
			}
		}
		out.Lost = append(out.Lost, end)
		touch(l.Dataset, l.Column)
	}

	focus := LineageTable{Name: start.Name, Columns: start.Columns}
	if focus.Name == "" {
		focus.Name = out.Dataset
	}
	out.Tables = append(out.Tables, focus)

	var names []string
	for name := range used {
		if name != out.Dataset {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		cols := used[name]
		table := LineageTable{Name: name}
		if s := t.tables[name]; s != nil && len(s.Columns) > 0 {
			for _, col := range s.Columns {
				if _, ok := cols[strings.ToLower(col.Name)]; ok {
					table.Columns = append(table.Columns, col)
					delete(cols, strings.ToLower(col.Name))
				} else {
					table.Others++
				}
			}
		} else {
			table.Undeclared = true
		}
		// What the links name and the schema does not — a schema behind its
		// recipe, a table that declares nothing — is shown all the same, after
		// the declared ones: the link is what was read.
		var rest []string
		for _, as := range cols {
			rest = append(rest, as)
		}
		sort.Strings(rest)
		for _, as := range rest {
			table.Columns = append(table.Columns, DatasetColumn{Name: as})
		}
		out.Tables = append(out.Tables, table)
	}
	return out
}
