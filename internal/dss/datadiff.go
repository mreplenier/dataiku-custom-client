package dss

// The same dataset's rows on two instances.
//
// The schema comparison says whether two tables have the same shape; this
// says whether they hold the same rows. It cannot read both tables whole, so
// it reads the same hundred rows on each side — in the same order, by the key,
// when both databases can be asked — and matches them by a key column.
//
// A key read on one side and not on the other is not yet a missing row: the
// other side may simply not have streamed it among its first hundred, or it
// may hold the row with a value that now fails the filter. So every such key
// is asked about on the other side directly, unfiltered, and only a key that
// side then says it does not have is reported as missing. Until it has been
// asked, the row is « non vérifiée », never « absente ».

import (
	"fmt"
	"strings"
)

// RowDiff is one key's row on both sides.
type RowDiff struct {
	Key string `json:"key"`

	// Kind is "changed", "here" (only on this instance), "there" (only on
	// the other) or "unknown" (read on one side, not asked of the other).
	Kind  string   `json:"kind"`
	Here  []string `json:"here,omitempty"`
	There []string `json:"there,omitempty"`

	// Changed are the indices, into DataDiff.Columns, of the cells that differ.
	Changed []int `json:"changed,omitempty"`
}

// DataDiff is the comparison of two reads of a dataset.
type DataDiff struct {
	Key     string   `json:"key"`
	Columns []string `json:"columns"`

	// OnlyHere and OnlyThere are columns one side has and the other does not:
	// not compared, and said.
	OnlyHere  []string `json:"onlyHere,omitempty"`
	OnlyThere []string `json:"onlyThere,omitempty"`

	Rows      []RowDiff `json:"rows"`
	Same      int       `json:"same"`
	Changed   int       `json:"changed"`
	HereOnly  int       `json:"hereOnly"`
	ThereOnly int       `json:"thereOnly"`
	Unknown   int       `json:"unknown"`
}

// KeyCandidates are the columns that identify the rows read: never empty and
// never twice the same value. The first one is the default key.
func KeyCandidates(s *DataSample) []string {
	var out []string
	for j, c := range s.Columns {
		if j < len(s.Profiles) && s.Profiles[j].Empty == 0 && len(s.Rows) > 0 &&
			s.Profiles[j].Distinct == len(s.Rows) {
			out = append(out, c.Name)
		}
	}
	return out
}

// side is one instance's rows, indexed by key.
type side struct {
	header []string
	rows   map[string][]string
	order  []string
}

func indexRows(header []string, rows [][]string, key string) (*side, error) {
	k := -1
	for i, h := range header {
		if h == key {
			k = i
		}
	}
	if k < 0 {
		return nil, fmt.Errorf("la colonne %s n'a pas été lue", key)
	}
	s := &side{header: header, rows: map[string][]string{}}
	for _, row := range rows {
		v := at(row, k)
		if _, dup := s.rows[v]; dup {
			return nil, fmt.Errorf("la clé %s n'identifie pas les lignes : « %s » y est deux fois", key, v)
		}
		s.rows[v] = row
		s.order = append(s.order, v)
	}
	return s, nil
}

// MissingKeys are the keys read on one side and not on the other, to be asked
// of the side that did not stream them.
func MissingKeys(hereHeader []string, here [][]string, thereHeader []string, there [][]string, key string) (askThere, askHere []string, err error) {
	h, err := indexRows(hereHeader, here, key)
	if err != nil {
		return nil, nil, err
	}
	t, err := indexRows(thereHeader, there, key)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range h.order {
		if _, ok := t.rows[k]; !ok {
			askThere = append(askThere, k)
		}
	}
	for _, k := range t.order {
		if _, ok := h.rows[k]; !ok {
			askHere = append(askHere, k)
		}
	}
	return askThere, askHere, nil
}

// CompareRows matches the rows of two reads by key. `asked` says each side's
// direct lookups went through: a key one side did not return then is a row
// that side does not have. Rows are listed in this side's order, then the
// other's.
func CompareRows(hereHeader []string, here [][]string, thereHeader []string, there [][]string,
	key string, schema []Column, askedHere, askedThere bool) (*DataDiff, error) {
	h, err := indexRows(hereHeader, here, key)
	if err != nil {
		return nil, err
	}
	t, err := indexRows(thereHeader, there, key)
	if err != nil {
		return nil, err
	}
	numeric := map[string]bool{}
	for _, c := range schema {
		numeric[c.Name] = numericType(c.Type)
	}
	d := &DataDiff{Key: key, Rows: []RowDiff{}}
	theirs := map[string]int{}
	for i, name := range t.header {
		theirs[name] = i
	}
	mine := map[string]bool{}
	var hi, ti []int
	for i, name := range h.header {
		mine[name] = true
		if j, ok := theirs[name]; ok {
			d.Columns = append(d.Columns, name)
			hi = append(hi, i)
			ti = append(ti, j)
		} else {
			d.OnlyHere = append(d.OnlyHere, name)
		}
	}
	for _, name := range t.header {
		if !mine[name] {
			d.OnlyThere = append(d.OnlyThere, name)
		}
	}
	align := func(row []string, idx []int) []string {
		out := make([]string, len(idx))
		for j, i := range idx {
			out[j] = at(row, i)
		}
		return out
	}
	for _, k := range h.order {
		mineRow := align(h.rows[k], hi)
		theirRow, ok := t.rows[k]
		if !ok {
			kind := "unknown"
			if askedThere {
				kind = "here"
				d.HereOnly++
			} else {
				d.Unknown++
			}
			d.Rows = append(d.Rows, RowDiff{Key: k, Kind: kind, Here: mineRow})
			continue
		}
		other := align(theirRow, ti)
		var changed []int
		for j := range mineRow {
			a, b := mineRow[j], other[j]
			if a == b || (numeric[d.Columns[j]] && sameNumber(a, b)) {
				continue
			}
			changed = append(changed, j)
		}
		if len(changed) == 0 {
			d.Same++
			continue
		}
		d.Changed++
		d.Rows = append(d.Rows, RowDiff{Key: k, Kind: "changed", Here: mineRow, There: other, Changed: changed})
	}
	for _, k := range t.order {
		if _, ok := h.rows[k]; ok {
			continue
		}
		kind := "unknown"
		if askedHere {
			kind = "there"
			d.ThereOnly++
		} else {
			d.Unknown++
		}
		d.Rows = append(d.Rows, RowDiff{Key: k, Kind: kind, There: align(t.rows[k], ti)})
	}
	return d, nil
}

// Summary is the comparison in one line.
func (d *DataDiff) Summary(here, there string) string {
	var parts []string
	add := func(n int, one, many string) {
		if n == 0 {
			return
		}
		w := one
		if n > 1 {
			w = many
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, w))
	}
	add(d.Same, "identique", "identiques")
	add(d.Changed, "modifiée", "modifiées")
	add(d.HereOnly, "seulement sur "+here, "seulement sur "+here)
	add(d.ThereOnly, "seulement sur "+there, "seulement sur "+there)
	add(d.Unknown, "non vérifiée", "non vérifiées")
	if len(parts) == 0 {
		return "Aucune ligne lue d'un côté comme de l'autre"
	}
	return strings.Join(parts, " · ")
}
