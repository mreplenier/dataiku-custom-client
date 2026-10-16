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
// What two requests can see is compared first: presence, kind, the recipe's
// type, the declared schema, the address, and which recipe writes what. A
// recipe's *code* is not in a snapshot, because it is one request per recipe per
// side and a snapshot is meant to be two requests — it is a second pass,
// CompareCode, run over the recipes the first pass found on both sides.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// Snapshot is one project on one instance, reduced to what a comparison needs.
type Snapshot struct {
	Instance string                 `json:"instance"`
	Project  string                 `json:"project"`
	Objects  map[string]ObjectState `json:"objects"`

	// TypesUnread says the recipe listing could not be read, and why. The flow
	// graph does not type its recipes, so without the listing no recipe is
	// known to hold code and none has its code compared — which must be said,
	// or it reads as "no code difference".
	TypesUnread string `json:"typesUnread,omitempty"`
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

	// Active is whether this object runs on its own, for the one kind that can
	// be switched off: a scenario. A pointer because false and "this kind of
	// object has no such state" are different things, and the comparison must
	// not read the second as the first.
	Active *bool `json:"active,omitempty"`

	// Schedule and Steps are a scenario in words — when it runs, and what it
	// does, one line per step. Compared as text because that is what a person
	// reading the difference has to act on, and because a step whose effect
	// could not be read still has a line, so a change to it is still seen.
	Schedule []string `json:"schedule,omitempty"`
	Steps    []string `json:"steps,omitempty"`

	// scenario is the definition a scenario's words were read from, kept for
	// what words cannot carry: two SQL steps both read "Exécute du SQL" and
	// differ in the query, which is the difference that matters.
	scenario *ScenarioDefinition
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
	// The graph of a real instance carries no recipe type: it comes from the
	// listing, as it does for the flow view. Without it the code pass found no
	// code recipe on either side and compared nothing, SQL and Python alike —
	// silently, since "no code compared" and "no code differs" said the same.
	if types, err := c.RecipeTypes(ctx, projectKey); err != nil {
		snap.TypesUnread = err.Error()
	} else {
		(&ObjectTypes{Recipes: types}).AttachTypes(graph)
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

	// The scenarios, which the flow graph knows nothing about. They are compared
	// because the difference that matters most before a deployment is not in the
	// flow at all: a scenario active here and switched off over there leaves two
	// flows that read identically and one instance that has quietly stopped
	// building itself.
	//
	// A failure here costs the scenarios, not the diff — the same rule the
	// dataset listing follows below.
	if scenarios, err := c.ListScenarios(ctx, projectKey); err == nil {
		for _, sc := range scenarios {
			def, err := c.ScenarioDef(ctx, projectKey, sc.ID)
			if err != nil {
				continue
			}
			state := scenarioState(sc.ID, ReadScenario(def.Settings))
			state.scenario = def
			snap.Objects[ScenarioRef(sc.ID)] = state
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
		if state.SubType == "" {
			state.SubType = firstString(def, "type")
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
func DiffSnapshots(here, there *Snapshot, opts DiffOptions) *FlowDiff {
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
		reasons := compare(a, b, there.Instance, opts)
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

	sortObjects(out.Objects)
	return out
}

// sortObjects is the order a comparison is read in: what differs first, then
// what only one side has, then the rest, each alphabetically. In a function of
// its own because the code pass can turn a match into a difference after the
// fact, and the two orderings must be the same one.
func sortObjects(objects []DiffObject) {
	rank := map[string]int{DiffChanged: 0, DiffOnlyHere: 1, DiffOnlyThere: 2, DiffSame: 3}
	sort.SliceStable(objects, func(i, j int) bool {
		if rank[objects[i].Status] != rank[objects[j].Status] {
			return rank[objects[i].Status] < rank[objects[j].Status]
		}
		return objects[i].Ref < objects[j].Ref
	})
}

// ScenarioRef is how a scenario is keyed in a snapshot.
//
// Prefixed, because a scenario and a dataset may share a name and are not the
// same object — and because nothing on the canvas carries this ref, which is
// exactly right: a scenario is not on the flow, and the difference is read in
// the list.
func ScenarioRef(id string) string { return "scenario:" + id }

func scenarioState(id string, v *ScenarioView) ObjectState {
	active := v.Active
	st := ObjectState{
		Ref:     ScenarioRef(id),
		Name:    v.Name,
		Kind:    "scenario",
		SubType: v.Type,
		Active:  &active,
	}
	if st.Name == "" {
		st.Name = id
	}
	for _, t := range v.Triggers {
		words := t.Summary
		if t.Reason != "" {
			words += " (" + t.Reason + ")"
		}
		st.Schedule = append(st.Schedule, words)
	}
	for _, step := range v.Steps {
		words := step.Summary
		if !step.Enabled {
			words += " [désactivée]"
		}
		st.Steps = append(st.Steps, words)
	}
	return st
}

// compareScenario is what differs between two scenarios of the same name.
func compareScenario(a, b ObjectState, there string, opts DiffOptions) []string {
	var reasons []string
	if a.Active != nil && b.Active != nil && *a.Active != *b.Active {
		// First, and in these words: it is the difference a deployment does not
		// carry and that neither flow shows.
		if *a.Active {
			reasons = append(reasons, fmt.Sprintf("actif ici, désactivé sur %s", there))
		} else {
			reasons = append(reasons, fmt.Sprintf("désactivé ici, actif sur %s", there))
		}
	}
	if strings.Join(a.Schedule, " | ") != strings.Join(b.Schedule, " | ") {
		reasons = append(reasons, fmt.Sprintf("déclencheur « %s » ici, « %s » sur %s",
			joinOrNone(a.Schedule), joinOrNone(b.Schedule), there))
	}
	switch {
	case len(a.Steps) != len(b.Steps):
		reasons = append(reasons, fmt.Sprintf("%d étapes ici, %d sur %s", len(a.Steps), len(b.Steps), there))
	default:
		for i := range a.Steps {
			if a.Steps[i] != b.Steps[i] {
				reasons = append(reasons, fmt.Sprintf("étape %d : « %s » ici, « %s » sur %s",
					i+1, a.Steps[i], b.Steps[i], there))
			}
		}
	}
	if a.scenario != nil && b.scenario != nil {
		reasons = append(reasons, unwordedReasons(DiffScenarios("", a.scenario, b.scenario, there, opts))...)
	}
	return reasons
}

// unwordedReasons are the differences the words above cannot see: a step or a
// trigger that reads the same on both sides and is not the same, a setting no
// sentence mentions, a script. Each is named with the fields that moved; the
// values themselves are for the scenario's own comparison, one click away.
func unwordedReasons(d *ScenarioDiff) []string {
	var out []string
	for _, p := range d.Triggers {
		if p.Kind == "~" && p.Here.Summary == p.There.Summary && p.Here.Reason == p.There.Reason {
			out = append(out, fmt.Sprintf("déclencheur « %s » : %s", p.Here.Summary, fieldPaths(p.Fields)))
		}
	}
	for _, p := range d.Steps {
		if p.Kind == "~" && p.Here.Summary == p.There.Summary && p.Here.Enabled == p.There.Enabled {
			out = append(out, fmt.Sprintf("étape %d « %s » : %s", p.Here.Index, p.Here.Name, fieldPaths(p.Fields)))
		}
	}
	if len(d.Settings) > 0 {
		out = append(out, "réglages : "+fieldPaths(d.Settings))
	}
	if s := d.Script; s != nil && !s.Identical {
		switch {
		case s.Note != "":
			out = append(out, s.Note)
		case s.TooLong:
			out = append(out, "script différent (trop long pour être compté ligne à ligne)")
		default:
			var added, removed int
			for _, l := range s.Lines {
				switch l.Kind {
				case "+":
					added++
				case "-":
					removed++
				}
			}
			out = append(out, fmt.Sprintf("script différent : +%d ici, −%d là-bas", added, removed))
		}
	}
	return out
}

// fieldPaths names the fields that differ, three at most: past that the list
// is no longer read, and the count says the rest.
func fieldPaths(fields []FieldDiff) string {
	names := make([]string, 0, 3)
	for i, f := range fields {
		if i == 3 {
			names = append(names, fmt.Sprintf("et %d autre%s", len(fields)-3, plural(len(fields)-3)))
			break
		}
		names = append(names, f.Path)
	}
	verb := " diffère"
	if len(fields) > 1 {
		verb = " diffèrent"
	}
	return strings.Join(names, ", ") + verb
}

func joinOrNone(words []string) string {
	if len(words) == 0 {
		return "aucun"
	}
	return strings.Join(words, ", ")
}

// compare is the whole definition of "different", and it is deliberately short.
// Everything it reports is something a deployment would have to account for;
// anything it cannot see from two listings is not guessed at.
func compare(a, b ObjectState, there string, opts DiffOptions) []string {
	var reasons []string

	if a.Kind != b.Kind {
		reasons = append(reasons, fmt.Sprintf("%s ici, %s là-bas", a.Kind, b.Kind))
		// Two different kinds of object sharing a name have nothing else worth
		// comparing: the rest of the fields are not about the same thing.
		return reasons
	}
	if a.Kind == "scenario" {
		return compareScenario(a, b, there, opts)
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

	// HereType and ThereType are what kind of recipe each side is. Both, and not
	// one, because they can differ — a query here and a Python script over
	// there is a real thing that happens between two instances — and the page
	// colours each line with the language of the side it came from. Coloured
	// with one of the two, half the diff is painted in a syntax it is not
	// written in.
	HereType  string `json:"hereType,omitempty"`
	ThereType string `json:"thereType,omitempty"`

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

	// NoEOL is git's "\ No newline at end of file" after this line: the file it
	// belongs to ends here without one. It is not painted, but putting an old
	// version back needs it.
	NoEOL bool `json:"-"`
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

// CodeVerdict is what the bulk pass found about one recipe's code: whether it
// differs, and by how much. Not *how* it differs — the lines themselves are a
// second question, asked one recipe at a time in the editor, and carrying four
// hundred diffs through a listing to show a number would be paying for a diff
// nobody has opened.
type CodeVerdict struct {
	Differs bool   `json:"differs,omitempty"`
	Added   int    `json:"added,omitempty"`   // lines only here
	Removed int    `json:"removed,omitempty"` // lines only there
	Note    string `json:"note,omitempty"`    // what stopped it, when something did
}

// MaxCodeRecipes bounds the bulk pass. Two requests per recipe is fine for the
// thirty a real project has and is a burst nobody asked for at a thousand.
//
// What is left out is *counted by the caller* — len(names) against the verdicts
// returned — and said in the panel. A comparison that quietly stopped looking at
// the four hundred and first recipe would be reporting "no code difference"
// about code it never read.
const MaxCodeRecipes = 400

// CompareCode reads the code of every recipe named, on both instances, and says
// which ones differ.
//
// This is the expensive half of a comparison and it is why it is a pass of its
// own: two requests per recipe, run together under the client's own concurrency
// limit rather than one after the other, because they are independent reads of
// two different machines.
//
// A recipe whose code cannot be read on one side is reported as unread, by name,
// and never as identical. That is the whole point of the note: "we could not
// look" and "we looked and it matches" are the same silence otherwise, and only
// one of them is safe to deploy on.
func CompareCode(ctx context.Context, here, there *Client, projectKey string, names []string) map[string]CodeVerdict {
	if len(names) > MaxCodeRecipes {
		names = names[:MaxCodeRecipes]
	}
	out := make(map[string]CodeVerdict, len(names))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			v := codeVerdict(ctx, here, there, projectKey, name)
			mu.Lock()
			out[name] = v
			mu.Unlock()
		}(name)
	}
	wg.Wait()
	return out
}

func codeVerdict(ctx context.Context, here, there *Client, projectKey, name string) CodeVerdict {
	type read struct {
		payload string
		err     error
	}
	left, right := make(chan read, 1), make(chan read, 1)
	go func() {
		r, err := here.Recipe(ctx, projectKey, name)
		left <- read{payloadOf(r), err}
	}()
	go func() {
		r, err := there.Recipe(ctx, projectKey, name)
		right <- read{payloadOf(r), err}
	}()
	a, b := <-left, <-right

	switch {
	case a.err != nil:
		return CodeVerdict{Note: "code non lu ici : " + a.err.Error()}
	case b.err != nil:
		return CodeVerdict{Note: "code non lu sur " + there.Instance().Name + " : " + b.err.Error()}
	case a.payload == b.payload:
		return CodeVerdict{}
	}

	v := CodeVerdict{Differs: true}
	left2, right2 := strings.Split(a.payload, "\n"), strings.Split(b.payload, "\n")
	if len(left2) > maxDiffLines || len(right2) > maxDiffLines {
		v.Note = "trop long pour être compté ligne à ligne"
		return v
	}
	for _, l := range diffLines(left2, right2) {
		switch l.Kind {
		case "+":
			v.Added++
		case "-":
			v.Removed++
		}
	}
	return v
}

func payloadOf(r *RecipeAndPayload) string {
	if r == nil {
		return ""
	}
	return r.Payload
}

// AddCodeDiff folds the bulk pass into a comparison already made.
//
// A recipe that matched on everything two listings can see and whose code does
// not match becomes a difference here — which is the case the whole pass exists
// for: a query edited and never deployed reads as identical from a listing. The
// order is rebuilt afterwards, because an object that has just become a
// difference belongs at the top with the others.
func AddCodeDiff(d *FlowDiff, verdicts map[string]CodeVerdict) {
	if d == nil || len(verdicts) == 0 {
		return
	}
	for i := range d.Objects {
		v, ok := verdicts[d.Objects[i].Ref]
		if !ok {
			continue
		}
		switch {
		case v.Note != "" && !v.Differs:
			// Nothing is claimed about a code that could not be read: the note
			// is added to whatever verdict the listings gave.
			d.Objects[i].Reasons = append(d.Objects[i].Reasons, v.Note)
		case v.Differs:
			reason := "code différent"
			if v.Added > 0 || v.Removed > 0 {
				reason = fmt.Sprintf("code différent : +%d ici, −%d là-bas", v.Added, v.Removed)
			} else if v.Note != "" {
				reason = "code différent (" + v.Note + ")"
			}
			d.Objects[i].Reasons = append(d.Objects[i].Reasons, reason)
			if d.Objects[i].Status == DiffSame {
				d.Objects[i].Status = DiffChanged
				d.Counts.Same--
				d.Counts.Changed++
			}
		}
	}
	sortObjects(d.Objects)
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
		HereType:  a.Type(),
		ThereType: b.Type(),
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
