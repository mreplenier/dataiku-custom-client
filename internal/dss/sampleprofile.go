package dss

// What the rows read say about each column, and the orders they can be shown in.
//
// Both are about the rows on screen and nothing else. A hundred rows of a
// million-row table have a shape — a column that is always empty, one whose
// values are all different, the range a number moves in — and that shape is
// worth seeing at a glance, as long as it is never read as the table's. The
// page says « sur N lignes lues » next to every figure; this file only counts.
//
// The orders are computed here rather than in the page because sorting is
// where a table quietly lies: "10" before "9", an empty cell first, a number
// that is not one in the middle. Each column gets its two orders, decided once,
// and the page only rearranges rows by index.

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// histogramBins is how many bars a numeric column's distribution is drawn
// with: enough to see a skew, few enough to fit under a column name.
const histogramBins = 12

// topValues is how many of the most frequent values a column reports.
const topValues = 3

// ColumnProfile is one column, as the rows read show it.
type ColumnProfile struct {
	Empty    int `json:"empty"`
	Distinct int `json:"distinct"`

	// Unique is set when every non-empty value is different: an identifier,
	// probably — a statement about these rows only.
	Unique bool `json:"unique,omitempty"`

	// Top are the most frequent values and how many of the rows read hold
	// each, when some value occurs twice. A value
	// too long to be shown whole is left out: clicking it would filter on
	// something other than what is on screen.
	Top []ValueCount `json:"top,omitempty"`

	// Min, Max and Bins describe a numeric column's readable values;
	// Unreadable counts the non-empty cells of a numeric column that are not
	// numbers — a schema that says double over a column of text.
	Min        string `json:"min,omitempty"`
	Max        string `json:"max,omitempty"`
	Bins       []int  `json:"bins,omitempty"`
	Unreadable int    `json:"unreadable,omitempty"`
}

// ColumnOrder is the two ways a column sorts the rows: indices into Rows.
// Empty cells come last both ways — they are not small, and a descending sort
// that opened on a screen of blanks would hide the values asked for.
type ColumnOrder struct {
	Asc  []int `json:"asc"`
	Desc []int `json:"desc"`
}

// profileColumn reads one column of the rows, before any value is cut.
func profileColumn(rows [][]string, j int, numeric bool) (ColumnProfile, ColumnOrder) {
	var p ColumnProfile
	counts := map[string]int{}
	var nums []float64
	var minV, maxV string
	var minN, maxN float64
	parsed := make([]float64, len(rows))
	ok := make([]bool, len(rows))
	present := make([]int, 0, len(rows))
	var empties []int
	for i, row := range rows {
		v := at(row, j)
		if v == "" {
			p.Empty++
			empties = append(empties, i)
			continue
		}
		present = append(present, i)
		counts[v]++
		if !numeric {
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			p.Unreadable++
			continue
		}
		parsed[i], ok[i] = n, true
		// Kept as text as well, so the bounds are shown as the data writes them.
		if len(nums) == 0 || n < minN {
			minN, minV = n, v
		}
		if len(nums) == 0 || n > maxN {
			maxN, maxV = n, v
		}
		nums = append(nums, n)
	}
	p.Distinct = len(counts)
	p.Unique = len(present) > 1 && p.Distinct == len(present)

	top := make([]ValueCount, 0, len(counts))
	for v, n := range counts {
		if n > 1 && len(v) <= cellLimit {
			top = append(top, ValueCount{Value: v, Count: n})
		}
	}
	sort.Slice(top, func(a, b int) bool {
		if top[a].Count != top[b].Count {
			return top[a].Count > top[b].Count
		}
		return top[a].Value < top[b].Value
	})
	if len(top) > topValues {
		top = top[:topValues]
	}
	if len(top) > 0 {
		p.Top = top
	}

	if len(nums) > 0 {
		p.Min, p.Max = minV, maxV
		p.Bins = histogram(nums)
	}

	// Numbers in their order; then what a numeric column holds that is not a
	// number, as text and always after them, like the empty cells after
	// everything — neither is a value at either end of the range.
	less := func(a, b int) bool {
		if numeric && parsed[a] != parsed[b] {
			return parsed[a] < parsed[b]
		}
		va, vb := at(rows[a], j), at(rows[b], j)
		if la, lb := strings.ToLower(va), strings.ToLower(vb); la != lb {
			return la < lb
		}
		return va < vb
	}
	var values, others []int
	for _, i := range present {
		if !numeric || ok[i] {
			values = append(values, i)
		} else {
			others = append(others, i)
		}
	}
	sort.SliceStable(values, func(a, b int) bool { return less(values[a], values[b]) })
	numeric = false // the others compare as text
	sort.SliceStable(others, func(a, b int) bool { return less(others[a], others[b]) })
	desc := make([]int, 0, len(rows))
	for k := len(values) - 1; k >= 0; k-- {
		desc = append(desc, values[k])
	}
	asc := append(append(append([]int(nil), values...), others...), empties...)
	desc = append(append(desc, others...), empties...)
	return p, ColumnOrder{Asc: asc, Desc: desc}
}

func histogram(nums []float64) []int {
	lo, hi := nums[0], nums[0]
	for _, n := range nums {
		lo, hi = math.Min(lo, n), math.Max(hi, n)
	}
	bins := make([]int, histogramBins)
	if hi == lo {
		// One value: one bar, in the middle, rather than a bar at the left
		// edge that would read as "everything is small".
		bins[histogramBins/2] = len(nums)
		return bins
	}
	for _, n := range nums {
		k := int((n - lo) / (hi - lo) * histogramBins)
		if k == histogramBins {
			k--
		}
		bins[k]++
	}
	return bins
}

func at(row []string, j int) string {
	if j < len(row) {
		return row[j]
	}
	return ""
}
