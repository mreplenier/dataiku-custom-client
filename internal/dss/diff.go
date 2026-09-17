package dss

// Comparing the same project on two instances.
//
// This is the question that gets asked before every deployment and that nothing
// in DSS answers in one place: *is what is running in prod the project I have in
// front of me?* Today it is answered by opening two tabs and reading two flows
// side by side, which finds the missing dataset and misses the one whose schema
// quietly gained a column.
//
// The comparison is split in two on purpose. A snapshot is everything about one
// project on one instance that a difference could be visible in, gathered in two
// requests. The comparison itself is a pure function over two snapshots — no
// clients, no context, no network — so the rules about what counts as a
// difference can be tested exhaustively, which is the only part of this worth
// being sure about.
//
// What is compared is what two requests can see: presence, kind, the recipe's
// type, the declared schema, the address, and which recipe writes what. A
// recipe's *code* is deliberately not in here: it is one request per recipe, and
// on a project of four hundred that is four hundred round trips to answer a
// question that has not been asked yet. It is asked per recipe, on demand.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"dku/internal/model"
)

// Snapshot is one project on one instance, reduced to what a comparison needs.
type Snapshot struct {
	Instance string                 `json:"instance"`
	Project  string                 `json:"project"`
	Objects  map[string]ObjectState `json:"objects"`
}

// ObjectState is one object of a flow, as far as a comparison can see it.
type ObjectState struct {
	Ref     string `json:"ref"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	SubType string `json:"subType,omitempty"`

	// Columns is the declared schema, sorted, as "name:type" — a list rather
	// than a hash so that a difference can say which columns moved rather than
	// only that something did.
	Columns []string `json:"columns,omitempty"`

	// Address is where the data is, and Producer is the recipe that writes this
	// object. Both are compared: a dataset pointing at another connection and a
	// dataset written by another recipe are two ways the same name means
	// something else on the other instance.
	Address  string `json:"address,omitempty"`
	Producer string `json:"producer,omitempty"`
}

// FlowDiff is the answer: every object of either side, and what differs.
type FlowDiff struct {
	Project string `json:"project"`
	Here    string `json:"here"`  // the instance being looked at
	There   string `json:"there"` // the one it is compared against

	Objects []DiffObject `json:"objects"`
	Counts  DiffCounts   `json:"counts"`
}

// DiffCounts is the headline, so the pill can say how much differs without the
// page counting a list it has not rendered yet.
type DiffCounts struct {
	Same      int `json:"same"`
	OnlyHere  int `json:"onlyHere"`
	OnlyThere int `json:"onlyThere"`
	Changed   int `json:"changed"`
}

// DiffObject is one object and its verdict.
type DiffObject struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
	Kind string `json:"kind"`

	// Status is one of: same, only_here, only_there, changed.
	Status string `json:"status"`

	// Reasons says what differs, in the words someone would use about it. Empty
	// for anything but a change.
	Reasons []string `json:"reasons,omitempty"`
}

// Status values. They are named from where the reader is standing: "here" is the
// instance whose flow is on screen.
const (
	DiffSame      = "same"
	DiffOnlyHere  = "only_here"
	DiffOnlyThere = "only_there"
	DiffChanged   = "changed"
)

// SnapshotFlow gathers one project on this client's instance.
//
// Two requests: the flow graph, which gives every object, its kind, the recipe
// type and what writes what; and the dataset listing, which carries the schema
// and the address of all of them at once. A dataset listing that cannot be read
// costs the schema and address comparison, not the whole answer — a diff that
// still reports what exists on each side is far better than no diff at all.
func (c *Client) SnapshotFlow(ctx context.Context, projectKey string) (*Snapshot, error) {
	graph, err := c.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{
		Instance: c.Instance().Name,
		Project:  projectKey,
		Objects:  make(map[string]ObjectState, len(graph.Nodes)),
	}

	producer := map[string]string{}
	kindOfRef := map[string]model.NodeKind{}
	for _, n := range graph.Nodes {
		kindOfRef[n.ID] = n.Kind
	}
	for _, e := range graph.Edges {
		if kindOfRef[e.From] == model.KindRecipe {
			producer[e.To] = e.From
		}
	}

	for _, n := range graph.Nodes {
		// A foreign object belongs to another project and is compared there.
		if n.ForeignProject != "" {
			continue
		}
		snap.Objects[n.ID] = ObjectState{
			Ref:      n.ID,
			Name:     n.Name,
			Kind:     n.Kind.String(),
			SubType:  n.SubType,
			Producer: producer[n.ID],
		}
	}

	defs, err := c.ListDatasets(ctx, projectKey)
	if err != nil {
		return snap, nil
	}
	for _, def := range defs {
		name := firstString(def, "name")
		state, ok := snap.Objects[name]
		if name == "" || !ok {
			continue
		}
		settings := readDatasetSettings(name, def)
		state.Columns = columnList(settings)
		state.Address = address(settings)
		if conn := fieldValue(settings.Storage, "connection"); conn != "" {
			state.Address = conn + ":" + state.Address
		}
		snap.Objects[name] = state
	}
	return snap, nil
}

func columnList(s *DatasetSettings) []string {
	out := make([]string, 0, len(s.Columns))
	for _, col := range s.Columns {
		out = append(out, col.Name+":"+col.Type)
	}
	sort.Strings(out)
	return out
}

// DiffSnapshots compares two snapshots of the same project.
//
// Pure: everything it needs is in its arguments, which is what makes the rules
// below worth trusting. The result is ordered — changed first, then what only
// one side has, then the rest, each alphabetically — because a diff is read as a
// list of things to do and the things to do come first.
func DiffSnapshots(here, there *Snapshot) *FlowDiff {
	out := &FlowDiff{Project: here.Project}
	if here != nil {
		out.Here = here.Instance
	}
	if there != nil {
		out.There = there.Instance
	}

	seen := map[string]bool{}
	for ref, a := range here.Objects {
		seen[ref] = true
		b, ok := there.Objects[ref]
		if !ok {
			out.Objects = append(out.Objects, DiffObject{
				Ref: ref, Name: a.Name, Kind: a.Kind, Status: DiffOnlyHere,
			})
			out.Counts.OnlyHere++
			continue
		}
		reasons := compare(a, b, there.Instance)
		if len(reasons) == 0 {
			out.Counts.Same++
			out.Objects = append(out.Objects, DiffObject{
				Ref: ref, Name: a.Name, Kind: a.Kind, Status: DiffSame,
			})
			continue
		}
		out.Counts.Changed++
		out.Objects = append(out.Objects, DiffObject{
			Ref: ref, Name: a.Name, Kind: a.Kind, Status: DiffChanged, Reasons: reasons,
		})
	}
	for ref, b := range there.Objects {
		if seen[ref] {
			continue
		}
		out.Counts.OnlyThere++
		out.Objects = append(out.Objects, DiffObject{
			Ref: ref, Name: b.Name, Kind: b.Kind, Status: DiffOnlyThere,
		})
	}

	rank := map[string]int{DiffChanged: 0, DiffOnlyHere: 1, DiffOnlyThere: 2, DiffSame: 3}
	sort.SliceStable(out.Objects, func(i, j int) bool {
		if rank[out.Objects[i].Status] != rank[out.Objects[j].Status] {
			return rank[out.Objects[i].Status] < rank[out.Objects[j].Status]
		}
		return out.Objects[i].Ref < out.Objects[j].Ref
	})
	return out
}

// compare is the whole definition of "different", and it is deliberately short.
// Everything it reports is something a deployment would have to account for;
// anything it cannot see from two listings is not guessed at.
func compare(a, b ObjectState, there string) []string {
	var reasons []string

	if a.Kind != b.Kind {
		reasons = append(reasons, fmt.Sprintf("%s ici, %s là-bas", a.Kind, b.Kind))
		// Two different kinds of object sharing a name have nothing else worth
		// comparing: the rest of the fields are not about the same thing.
		return reasons
	}
	if a.SubType != b.SubType && (a.SubType != "" && b.SubType != "") {
		reasons = append(reasons, fmt.Sprintf("type %s ici, %s sur %s", a.SubType, b.SubType, there))
	}
	if a.Address != "" && b.Address != "" && a.Address != b.Address {
		reasons = append(reasons, fmt.Sprintf("adresse %s ici, %s sur %s", a.Address, b.Address, there))
	}
	if a.Producer != b.Producer {
		switch {
		case a.Producer == "":
			reasons = append(reasons, fmt.Sprintf("écrit par %s sur %s, par rien ici", b.Producer, there))
		case b.Producer == "":
			reasons = append(reasons, fmt.Sprintf("écrit par %s ici, par rien sur %s", a.Producer, there))
		default:
			reasons = append(reasons, fmt.Sprintf("écrit par %s ici, par %s sur %s", a.Producer, b.Producer, there))
		}
	}
	// The schema is only compared where both sides declare one: a dataset never
	// built on one instance declares nothing, and reporting that as "toutes les
	// colonnes ont disparu" would bury the differences that are real.
	if len(a.Columns) > 0 && len(b.Columns) > 0 {
		if added, removed := columnDelta(a.Columns, b.Columns); added+removed > 0 {
			reasons = append(reasons, schemaSentence(added, removed, there))
		}
	}
	return reasons
}

// columnDelta counts what this side has that the other does not, and the other
// way round. Type changes show as one of each, which is what they are.
func columnDelta(here, there []string) (added, removed int) {
	set := make(map[string]bool, len(there))
	for _, c := range there {
		set[c] = true
	}
	for _, c := range here {
		if !set[c] {
			added++
		}
	}
	set = make(map[string]bool, len(here))
	for _, c := range here {
		set[c] = true
	}
	for _, c := range there {
		if !set[c] {
			removed++
		}
	}
	return added, removed
}

func schemaSentence(added, removed int, there string) string {
	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("%d de plus ici", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("%d de plus sur %s", removed, there))
	}
	return "schéma différent : " + strings.Join(parts, ", ")
}

// RecipeDiff is the drill-down: the same recipe's code on both sides.
type RecipeDiff struct {
	Name  string `json:"name"`
	Here  string `json:"here"`
	There string `json:"there"`

	// Identical short-circuits the panel: two long payloads that match are worth
	// saying so about rather than rendering twice.
	Identical bool `json:"identical"`

	// Lines is the comparison itself, computed here rather than in the browser
	// for the same reason the layout is: it is a calculation, and this process is
	// where calculations happen. Empty when the two are identical, or when they
	// are too long to compare line by line.
	Lines []DiffLine `json:"lines,omitempty"`

	// TooLong says the payloads were compared as wholes rather than line by
	// line. Two recipes of ten thousand lines each would be a quarter of a
	// billion cells of comparison to answer a question about a screenful.
	TooLong bool `json:"tooLong,omitempty"`
}

// DiffLine is one line of the comparison. Kind is " " for a line both sides
// have, "+" for one only here, "-" for one only there, and "@" for a run of
// identical lines that was folded away, whose Text says how many.
type DiffLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`

	// Here and There are what line this is in each of the two files, counted
	// from one, and zero on the side that does not have it. Both are zero on a
	// folded run, which is not a line of either file.
	//
	// Two numbers and not one, because a diff is about two texts: a line is the
	// fortieth here and the thirty-eighth over there, and a single column would
	// have to pick which of those it means. It is computed here for the same
	// reason the rest is — the page paints, it does not count — and it is the
	// only way the answer "your file has drifted by two lines" is readable at
	// all.
	Here  int `json:"here,omitempty"`
	There int `json:"there,omitempty"`
}

// maxDiffLines is where a line-by-line comparison stops being worth its cost.
// A recipe nobody would open in an editor is a recipe nobody reads a diff of.
const maxDiffLines = 3000

// diffLines compares two files line by line.
//
// A plain longest-common-subsequence, which is the textbook answer and the right
// one here: the inputs are one recipe each, the cost is quadratic in something
// that is a few hundred at most, and the alternative — a heuristic that is fast
// on files this client will never see — would only add ways to be wrong.
func diffLines(a, b []string) []DiffLine {
	// lcs[i][j] is the length of the longest common run of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}

	var out []DiffLine
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, DiffLine{Kind: " ", Text: a[i], Here: i + 1, There: j + 1})
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, DiffLine{Kind: "+", Text: a[i], Here: i + 1})
			i++
		default:
			out = append(out, DiffLine{Kind: "-", Text: b[j], There: j + 1})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, DiffLine{Kind: "+", Text: a[i], Here: i + 1})
	}
	for ; j < len(b); j++ {
		out = append(out, DiffLine{Kind: "-", Text: b[j], There: j + 1})
	}
	return fold(out)
}

// foldContext is how many identical lines are kept either side of a change. Two
// is enough to place a hunk and little enough that the changes stay on one
// screen, which is the whole reason to fold at all.
const foldContext = 2

// fold replaces long runs of identical lines with one line saying how many. A
// diff of a hundred-and-fifty-line recipe where six lines moved is otherwise a
// hundred and fifty lines to scroll past to find them.
func fold(lines []DiffLine) []DiffLine {
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == " " {
			continue
		}
		for k := i - foldContext; k <= i+foldContext; k++ {
			if k >= 0 && k < len(lines) {
				keep[k] = true
			}
		}
	}
	var out []DiffLine
	run := 0
	flush := func() {
		if run == 0 {
			return
		}
		word := "lignes identiques"
		if run == 1 {
			word = "ligne identique"
		}
		out = append(out, DiffLine{Kind: "@", Text: fmt.Sprintf("… %d %s", run, word)})
		run = 0
	}
	for i, l := range lines {
		if keep[i] {
			flush()
			out = append(out, l)
			continue
		}
		run++
	}
	flush()
	return out
}

// CompareRecipe reads one recipe's payload from two instances.
//
// Separate from the snapshot, and only ever called for a recipe someone asked
// about: it is one request per recipe per side, which is fine for one and absurd
// for four hundred.
func CompareRecipe(ctx context.Context, here, there *Client, projectKey, name string) (*RecipeDiff, error) {
	a, err := here.Recipe(ctx, projectKey, name)
	if err != nil {
		return nil, err
	}
	b, err := there.Recipe(ctx, projectKey, name)
	if err != nil {
		return nil, err
	}
	out := &RecipeDiff{
		Name:      name,
		Here:      a.Payload,
		There:     b.Payload,
		Identical: a.Payload == b.Payload,
	}
	if out.Identical {
		return out, nil
	}
	left := strings.Split(a.Payload, "\n")
	right := strings.Split(b.Payload, "\n")
	if len(left) > maxDiffLines || len(right) > maxDiffLines {
		out.TooLong = true
		return out, nil
	}
	out.Lines = diffLines(left, right)
	return out, nil
}
