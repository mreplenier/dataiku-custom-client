package dss

// Comparing what two instances *run*, and not only what they declare.
//
// The snapshot next door compares what two listings can see — presence, kind,
// schema, address, what writes what — and it stops there on purpose: a recipe's
// body is one request per recipe per side, and paying four hundred of them to
// answer a question nobody has asked would make the comparison unusable.
//
// But the question does get asked, and it is the one that matters before a
// deployment: *the recipe exists on both sides and declares the same schema —
// does it hold the same SQL?* A flow diff that answers "identique" about a
// recipe whose WHERE clause changed last week is answering the easy half.
//
// So it is a second pass, asked for rather than implied. It reads every recipe
// both instances have, together, and reports only the ones that differ — with,
// for each, how many lines moved. The line-by-line view is the drill-down that
// already existed, one recipe at a time.

import (
	"context"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// CodeDiff is what the recipes of a project say when read on both instances.
type CodeDiff struct {
	Project string `json:"project"`
	Here    string `json:"here"`
	There   string `json:"there"`

	// Read is how many recipes were compared, Identical how many of them
	// matched. Both are shown: "12 différentes" means something else out of 15
	// than out of 400.
	Read      int `json:"read"`
	Identical int `json:"identical"`

	// Recipes is what is worth looking at — those that differ, and those that
	// could not be read. The ones that match are counted, not listed.
	Recipes []CodeState `json:"recipes,omitempty"`
}

// CodeState is one recipe's verdict.
type CodeState struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`

	// Code says the payload is a query or a script rather than a visual
	// recipe's parameters. The difference is worth keeping: "le code diffère"
	// and "les paramètres diffèrent" are two different things to go and look at.
	Code bool `json:"code,omitempty"`

	// Added and Removed are lines this side has that the other does not, and the
	// other way round.
	Added   int  `json:"added,omitempty"`
	Removed int  `json:"removed,omitempty"`
	TooLong bool `json:"tooLong,omitempty"`

	// Reason is why this recipe has no verdict at all: one of the two sides
	// could not be read. A recipe that silently dropped out of the count would
	// be read as a recipe that matched.
	Reason string `json:"reason,omitempty"`
}

// CompareCode reads every recipe both instances hold and says which differ.
//
// The reads run together and are held back only by the client's own concurrency
// ceiling, which is what keeps a four-hundred-recipe project from arriving at
// DSS as four hundred simultaneous requests. A recipe that cannot be read on one
// side costs that recipe and is named; the rest of the answer stands.
func CompareCode(ctx context.Context, here, there *Client, projectKey string) (*CodeDiff, error) {
	a, err := here.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	b, err := there.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	out := &CodeDiff{
		Project: projectKey,
		Here:    here.Instance().Name,
		There:   there.Instance().Name,
	}
	names := sharedRecipes(a, b)
	states := make([]CodeState, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			states[i] = compareOneRecipe(ctx, here, there, projectKey, name)
		}(i, name)
	}
	wg.Wait()

	for _, s := range states {
		if s.Reason != "" {
			out.Recipes = append(out.Recipes, s)
			continue
		}
		out.Read++
		if s.Added == 0 && s.Removed == 0 && !s.TooLong {
			out.Identical++
			continue
		}
		out.Recipes = append(out.Recipes, s)
	}
	return out, nil
}

// sharedRecipes is every recipe both flows hold, sorted so that two runs of the
// same comparison read them in the same order.
func sharedRecipes(a, b *model.Graph) []string {
	inB := map[string]bool{}
	for _, n := range b.Nodes {
		if n.Kind == model.KindRecipe {
			inB[n.ID] = true
		}
	}
	var out []string
	for _, n := range a.Nodes {
		if n.Kind == model.KindRecipe && inB[n.ID] {
			out = append(out, n.ID)
		}
	}
	sort.Strings(out)
	return out
}

func compareOneRecipe(ctx context.Context, here, there *Client, projectKey, name string) CodeState {
	state := CodeState{Name: name}
	a, err := here.Recipe(ctx, projectKey, name)
	if err != nil {
		state.Reason = "illisible sur " + here.Instance().Name + " : " + err.Error()
		return state
	}
	b, err := there.Recipe(ctx, projectKey, name)
	if err != nil {
		state.Reason = "illisible sur " + there.Instance().Name + " : " + err.Error()
		return state
	}
	state.Type = a.Type()
	state.Code = IsCodeRecipe(a.Type())
	if a.Payload == b.Payload {
		return state
	}
	left := strings.Split(a.Payload, "\n")
	right := strings.Split(b.Payload, "\n")
	if len(left) > maxDiffLines || len(right) > maxDiffLines {
		state.TooLong = true
		return state
	}
	// The same comparison the drill-down renders, counted rather than kept: the
	// lines themselves are read one recipe at a time, and carrying them for
	// every recipe of a project would be a response nobody reads the whole of.
	for _, l := range diffLines(left, right) {
		switch l.Kind {
		case "+":
			state.Added++
		case "-":
			state.Removed++
		}
	}
	return state
}
