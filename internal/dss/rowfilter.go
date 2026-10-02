package dss

// Filtering rows on the DSS side.
//
// The preview reads the first hundred rows, which on a real table says nothing
// about the row one is looking for. A filter changes the question: DSS evaluates
// it on the whole dataset while it streams, and the hundred rows read are the
// first ones that pass. That is a statement about the dataset, not about what
// happened to be on screen — which is why it is sent to DSS rather than applied
// to the rows already read.
//
// The page never writes a formula. It sends terms — a column, an operator, a
// value — and this file turns them into DSS's formula language, decides which
// operators a column offers, and checks the rows that come back against the
// same terms: a DSS that ignored the parameter would otherwise hand back
// unfiltered rows under a filtered heading.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// FilterTerm is one condition on one column.
type FilterTerm struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`

	// Values are the set an "in" term looks for: the keys a comparison of two
	// instances asks the other side about.
	Values []string `json:"values,omitempty"`
}

// FilterOp is an operator as the page offers it.
type FilterOp struct {
	Op    string `json:"op"`
	Label string `json:"label"`

	// NoValue is set for the operators that take none: « est vide ».
	NoValue bool `json:"noValue,omitempty"`
}

var (
	textOps = []FilterOp{
		{Op: "eq", Label: "="},
		{Op: "ne", Label: "≠"},
		{Op: "contains", Label: "contient"},
		{Op: "starts", Label: "commence par"},
		{Op: "empty", Label: "est vide", NoValue: true},
		{Op: "nonempty", Label: "n'est pas vide", NoValue: true},
	}
	numOps = []FilterOp{
		{Op: "eq", Label: "="},
		{Op: "ne", Label: "≠"},
		{Op: "gt", Label: ">"},
		{Op: "ge", Label: "≥"},
		{Op: "lt", Label: "<"},
		{Op: "le", Label: "≤"},
		{Op: "empty", Label: "est vide", NoValue: true},
		{Op: "nonempty", Label: "n'est pas vide", NoValue: true},
	}
)

// FilterOperators is what each kind of column can be filtered with. A number
// is compared as a number — "9" < "10" — and a text column offers no ordering,
// since DSS's formulas do not order strings.
func FilterOperators() map[string][]FilterOp {
	return map[string][]FilterOp{"text": textOps, "num": numOps}
}

func opOf(op string, numeric bool) (FilterOp, bool) {
	ops := textOps
	if numeric {
		ops = numOps
	}
	for _, o := range ops {
		if o.Op == op {
			return o, true
		}
	}
	return FilterOp{}, false
}

// FilterFormula turns terms into one DSS formula, every term required. It
// refuses rather than sends something other than what was asked: an unknown
// column, an operator the column's type does not offer, a number that is not
// one.
func FilterFormula(terms []FilterTerm, schema []Column) (string, error) {
	numeric := map[string]bool{}
	known := map[string]bool{}
	for _, c := range schema {
		known[c.Name] = true
		numeric[c.Name] = numericType(c.Type)
	}
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		if t.Op == "search" {
			// Every text column, any of them: the search box of a table.
			// Numbers are left out — the database side cannot lower-case
			// them the same way everywhere, and both sides must find the
			// same rows.
			var ors []string
			needle := quoteFormula(strings.ToLower(t.Value))
			for _, c := range schema {
				if strings.EqualFold(c.Type, "string") {
					ors = append(ors, fmt.Sprintf("contains(toLowercase(strval(%s)), %s)", quoteFormula(c.Name), needle))
				}
			}
			if len(ors) == 0 {
				return "", fmt.Errorf("aucune colonne texte où chercher")
			}
			if strings.TrimSpace(t.Value) == "" {
				return "", fmt.Errorf("rien à chercher")
			}
			parts = append(parts, "("+strings.Join(ors, " || ")+")")
			continue
		}
		if !known[t.Column] {
			return "", fmt.Errorf("la colonne %s n'est pas dans le schéma du dataset", t.Column)
		}
		if t.Op == "in" {
			if len(t.Values) == 0 {
				return "", fmt.Errorf("aucune valeur à chercher dans %s", t.Column)
			}
			ors := make([]string, len(t.Values))
			for i, v := range t.Values {
				if numeric[t.Column] {
					n, err := parseNumber(v)
					if err != nil {
						return "", fmt.Errorf("%s est numérique : « %s » n'est pas un nombre", t.Column, v)
					}
					ors[i] = fmt.Sprintf("numval(%s) == %s", quoteFormula(t.Column), strconv.FormatFloat(n, 'f', -1, 64))
				} else {
					ors[i] = fmt.Sprintf("strval(%s) == %s", quoteFormula(t.Column), quoteFormula(v))
				}
			}
			parts = append(parts, "("+strings.Join(ors, " || ")+")")
			continue
		}
		op, ok := opOf(t.Op, numeric[t.Column])
		if !ok {
			return "", fmt.Errorf("l'opérateur %q ne s'applique pas à la colonne %s", t.Op, t.Column)
		}
		col := quoteFormula(t.Column)
		if op.NoValue {
			fn := "isBlank"
			if t.Op == "nonempty" {
				fn = "isNonBlank"
			}
			parts = append(parts, fmt.Sprintf("%s(strval(%s))", fn, col))
			continue
		}
		if numeric[t.Column] {
			n, err := parseNumber(t.Value)
			if err != nil {
				return "", fmt.Errorf("%s est numérique : « %s » n'est pas un nombre", t.Column, t.Value)
			}
			parts = append(parts, fmt.Sprintf("numval(%s) %s %s", col, numSymbol[t.Op], strconv.FormatFloat(n, 'f', -1, 64)))
			continue
		}
		v := quoteFormula(t.Value)
		switch t.Op {
		case "eq":
			parts = append(parts, fmt.Sprintf("strval(%s) == %s", col, v))
		case "ne":
			parts = append(parts, fmt.Sprintf("strval(%s) != %s", col, v))
		case "contains":
			// Case-insensitive, as a search box is: someone typing « paris »
			// is looking for PARIS OPERA too.
			parts = append(parts, fmt.Sprintf("contains(toLowercase(strval(%s)), %s)", col, quoteFormula(strings.ToLower(t.Value))))
		case "starts":
			parts = append(parts, fmt.Sprintf("startsWith(strval(%s), %s)", col, v))
		}
	}
	return strings.Join(parts, " && "), nil
}

var numSymbol = map[string]string{"eq": "==", "ne": "!=", "gt": ">", "ge": ">=", "lt": "<", "le": "<="}

// quoteFormula writes a string literal of DSS's formula language, which escapes
// with a backslash.
func quoteFormula(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// parseNumber reads a number as someone types it: a comma is a decimal point
// in French, and spaces group thousands.
func parseNumber(s string) (float64, error) {
	s = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "").Replace(strings.TrimSpace(s))
	if strings.Count(s, ",") == 1 && !strings.Contains(s, ".") {
		s = strings.Replace(s, ",", ".", 1)
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("not a number: %q", s)
	}
	return n, nil
}

// Matches says whether a value, as the export writes it, passes the term. It
// is the check run on what DSS sent back, so where the formula language's
// behaviour is not certain — what numval makes of an empty cell, whether a
// cell of spaces is blank — it leans towards accepting: a false alarm that
// DSS ignored the filter would be believed.
func (t FilterTerm) Matches(v string, numeric bool) bool {
	blank := strings.TrimSpace(v) == ""
	switch t.Op {
	case "in":
		for _, want := range t.Values {
			if v == want || (numeric && sameNumber(v, want)) {
				return true
			}
		}
		return false
	case "empty":
		return blank
	case "nonempty":
		return v != ""
	}
	if numeric {
		want, err := parseNumber(t.Value)
		if err != nil {
			return true
		}
		got, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			// An empty or unreadable cell: != may well pass it, the
			// comparisons may not, and neither is worth an alarm.
			return t.Op == "ne" || blank
		}
		switch t.Op {
		case "eq":
			return got == want
		case "ne":
			return got != want
		case "gt":
			return got > want
		case "ge":
			return got >= want
		case "lt":
			return got < want
		case "le":
			return got <= want
		}
		return true
	}
	switch t.Op {
	case "eq":
		return v == t.Value
	case "ne":
		return v != t.Value
	case "contains":
		return strings.Contains(strings.ToLower(v), strings.ToLower(t.Value))
	case "starts":
		return strings.HasPrefix(v, t.Value)
	}
	return true
}

// sameNumber says two cells hold the same number however they are written:
// 1721.7 and 1721.70.
func sameNumber(a, b string) bool {
	x, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	return err1 == nil && err2 == nil && x == y
}

// unfiltered counts the rows that do not pass every term. Anything above zero
// means DSS did not apply the filter it was sent.
func unfiltered(header []string, schema []Column, rows [][]string, terms []FilterTerm) int {
	pos := map[string]int{}
	for i, h := range header {
		pos[h] = i
	}
	numeric := map[string]bool{}
	for _, c := range schema {
		numeric[c.Name] = numericType(c.Type)
	}
	bad := 0
	for _, row := range rows {
		for _, t := range terms {
			if t.Op == "search" {
				found := false
				for _, c := range schema {
					if i, ok := pos[c.Name]; ok && strings.EqualFold(c.Type, "string") &&
						strings.Contains(strings.ToLower(at(row, i)), strings.ToLower(t.Value)) {
						found = true
						break
					}
				}
				if !found {
					bad++
					break
				}
				continue
			}
			i, ok := pos[t.Column]
			if !ok {
				continue
			}
			v := ""
			if i < len(row) {
				v = row[i]
			}
			if !t.Matches(v, numeric[t.Column]) {
				bad++
				break
			}
		}
	}
	return bad
}
