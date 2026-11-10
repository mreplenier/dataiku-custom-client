package dss

// Comparing one dataset's schema across two instances.
//
// The bulk comparison already says *that* two schemas differ, and counts by how
// much — it is one line in a list of forty objects and that is the right size
// for it. This is the other half, the one the recipe editor has for code: the
// columns themselves, side by side, for the one dataset someone is looking at.
//
// Compared by name and not by position, which is the whole difference between
// this and a line-by-line diff of two lists. A column that moved is not a column
// added and a column removed — it is the same column, somewhere else, and that
// matters: a recipe that writes with INSERT … SELECT * feeds a schema by
// position, so a move is a bug waiting rather than a cosmetic change. A column
// whose type changed is one row saying so, not two rows saying nothing.

import (
	"context"
	"fmt"
	"strings"
)

// DatasetDiff is one dataset, on two instances.
type DatasetDiff struct {
	Name string `json:"name"`

	// Identical covers everything compared here: the columns, their types,
	// their order, and where the data lives.
	Identical bool `json:"identical"`

	Columns []ColumnDiff `json:"columns,omitempty"`

	// Type and Address are the other two things two instances disagree about on
	// the same dataset, and they are worth saying in the same place: a schema
	// that matches on a table that is not the same table is not a match.
	HereType     string `json:"hereType,omitempty"`
	ThereType    string `json:"thereType,omitempty"`
	HereAddress  string `json:"hereAddress,omitempty"`
	ThereAddress string `json:"thereAddress,omitempty"`

	// Note is what could not be compared, said rather than left silent: a
	// dataset that declares nothing on one side has not lost its columns, it has
	// never been built, and the two look identical from here.
	Note string `json:"note,omitempty"`
}

// ColumnDiff is one column of either side.
//
// Kind is " " for a column both sides carry the same way, "+" for one only here,
// "-" for one only there, and "~" for one both carry with different types.
type ColumnDiff struct {
	Kind string `json:"kind"`
	Name string `json:"name"`

	HereType  string `json:"hereType,omitempty"`
	ThereType string `json:"thereType,omitempty"`

	// HerePos and TherePos are the column's place in each schema, counted from
	// one, and zero on the side that does not have it.
	HerePos  int `json:"herePos,omitempty"`
	TherePos int `json:"therePos,omitempty"`

	// Moved says the column is on both sides in different places. Its own flag
	// rather than a kind of its own, because it is true of a column whose type
	// also changed, and because it is the difference a reader is least likely to
	// spot for themselves.
	Moved bool `json:"moved,omitempty"`
}

// CompareDataset reads one dataset on both instances and compares what they
// declare.
//
// Read in parallel, like the flow snapshots and for the same reason: two
// instances, two machines, and nothing gained by waiting for the first before
// asking the second.
func CompareDataset(ctx context.Context, here, there *Client, projectKey, name string) (*DatasetDiff, error) {
	type read struct {
		settings *DatasetSettings
		err      error
	}
	left, right := make(chan read, 1), make(chan read, 1)
	go func() {
		s, err := here.DatasetSettings(ctx, projectKey, name)
		left <- read{s, err}
	}()
	go func() {
		s, err := there.DatasetSettings(ctx, projectKey, name)
		right <- read{s, err}
	}()
	a, b := <-left, <-right
	if a.err != nil {
		return nil, a.err
	}
	if b.err != nil {
		return nil, b.err
	}
	return diffSchemas(name, a.settings, b.settings, there.Instance().Name), nil
}

func diffSchemas(name string, a, b *DatasetSettings, there string) *DatasetDiff {
	out := &DatasetDiff{
		Name:         name,
		HereType:     a.Type,
		ThereType:    b.Type,
		HereAddress:  addressOf(a),
		ThereAddress: addressOf(b),
	}

	// A side that declares nothing is not a side that lost its columns: it is a
	// dataset that has never been built, and the two are not the same fact.
	switch {
	case len(a.Columns) == 0 && len(b.Columns) == 0:
		out.Note = "aucun des deux côtés ne déclare de schéma : ces datasets n'ont jamais été construits."
	case len(a.Columns) == 0:
		out.Note = "ce dataset ne déclare aucune colonne ici : il n'a pas encore été construit, ce qui n'est pas la même chose qu'un schéma vide."
	case len(b.Columns) == 0:
		out.Note = "ce dataset ne déclare aucune colonne sur " + there + " : il n'y a pas encore été construit."
	}

	out.Columns = lineUpColumns(plainColumns(a.Columns), plainColumns(b.Columns))

	out.Identical = out.HereType == out.ThereType && out.HereAddress == out.ThereAddress
	for _, col := range out.Columns {
		if col.Kind != " " || col.Moved {
			out.Identical = false
			break
		}
	}
	return out
}

// lineUpColumns lines two schemas up by name: here's columns in here's order,
// then what only there has. Names match whatever their case, as DSS and the
// databases under it disagree about case more often than about columns.
func lineUpColumns(here, there []Column) []ColumnDiff {
	byName := make(map[string]int, len(there))
	for i, col := range there {
		byName[strings.ToLower(col.Name)] = i
	}

	var out []ColumnDiff
	seen := make([]bool, len(there))
	for i, col := range here {
		row := ColumnDiff{Name: col.Name, HereType: col.Type, HerePos: i + 1}
		j, ok := byName[strings.ToLower(col.Name)]
		if !ok {
			row.Kind = "+"
			out = append(out, row)
			continue
		}
		seen[j] = true
		row.ThereType = there[j].Type
		row.TherePos = j + 1
		row.Moved = row.HerePos != row.TherePos
		switch {
		case !strings.EqualFold(row.HereType, row.ThereType):
			row.Kind = "~"
		default:
			row.Kind = " "
		}
		out = append(out, row)
	}
	// What only the other side has, in its own order, after the rest: they have
	// no place in this schema, which is exactly what is being said about them.
	for j, col := range there {
		if seen[j] {
			continue
		}
		out = append(out, ColumnDiff{
			Kind: "-", Name: col.Name, ThereType: col.Type, TherePos: j + 1,
		})
	}
	return out
}

func plainColumns(cols []DatasetColumn) []Column {
	out := make([]Column, len(cols))
	for i, c := range cols {
		out[i] = Column{Name: c.Name, Type: c.Type}
	}
	return out
}

// addressOf is where the data is, in the one string the comparison uses
// everywhere: connection first, then whatever locates the table on it.
func addressOf(s *DatasetSettings) string {
	if s == nil {
		return ""
	}
	addr := address(s)
	if conn := fieldValue(s.Storage, "connection"); conn != "" {
		return conn + ":" + addr
	}
	return addr
}

// Summary is the one-line verdict, written here so the panel and any other
// reader say the same thing about the same numbers.
func (d *DatasetDiff) Summary(here, there string) string {
	var added, removed, retyped, moved int
	for _, col := range d.Columns {
		switch col.Kind {
		case "+":
			added++
		case "-":
			removed++
		case "~":
			retyped++
		}
		if col.Moved {
			moved++
		}
	}
	parts := []string{}
	if added > 0 {
		parts = append(parts, fmt.Sprintf("+%d ici", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("−%d là-bas", removed))
	}
	if retyped > 0 {
		parts = append(parts, fmt.Sprintf("%d de type différent", retyped))
	}
	if moved > 0 {
		parts = append(parts, fmt.Sprintf("%d déplacée%s", moved, plural(moved)))
	}
	if len(parts) == 0 {
		return here + " → " + there + " · mêmes colonnes"
	}
	return here + " → " + there + " · " + strings.Join(parts, ", ")
}

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}
