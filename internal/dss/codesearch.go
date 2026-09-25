package dss

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"dku/internal/model"
)

// Searching the code, not the names.
//
// The palette answers "what is this object called". The question asked far more
// often on a real instance is the other one: where does this appear — the old
// table nobody has finished migrating off, the filter on a status code, the
// join everyone copy-pasted. DSS has a catalog search; it does not read inside
// a recipe, so that question is answered today by opening recipes one at a
// time, or not at all.
//
// It is answered here because the code is already within reach: the instance
// graph names every recipe and says which ones are code, and the client that
// reads one for the editor reads a thousand the same way. What costs is the
// thousand round trips, which is why the index is built once, in the
// background, and says how far it has got rather than blocking until it is
// whole — a search over nine hundred recipes out of a thousand is an answer,
// as long as it says it is nine hundred.

// CodeRef names one recipe to read.
type CodeRef struct {
	Ref     string // the instance graph's spelling, PROJECTKEY.name
	Project string
	Name    string
	Type    string
}

// CodeRefsOf picks the recipes worth reading out of a graph: the ones whose
// payload is source someone wrote. A visual recipe's payload is a settings blob,
// and matching a query against its JSON would answer with column names dressed
// up as code.
func CodeRefsOf(g *model.Graph) []CodeRef {
	if g == nil {
		return nil
	}
	out := make([]CodeRef, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.Kind != model.KindRecipe || !IsCodeRecipe(n.SubType) {
			continue
		}
		owner := n.Owner(g.ProjectKey)
		name := n.Name
		if name == "" {
			_, name = splitRef(n.ID)
		}
		out = append(out, CodeRef{Ref: n.ID, Project: owner, Name: name, Type: n.SubType})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out
}

// CodeIndex is the source of every code recipe that could be read.
type CodeIndex struct {
	mu      sync.RWMutex
	sources map[string]string // ref -> code
	order   []string

	total int64
	read  int64

	lost []LostRecipe
	done bool
}

// LostRecipe is a recipe whose code the index does not hold, and why. Without
// it a search is quietly narrower than it claims: a query that matches nothing
// and a query that matches nothing *in what was read* are the same empty list.
type LostRecipe struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}

// Progress is how far the index has got.
type Progress struct {
	Read  int  `json:"read"`
	Total int  `json:"total"`
	Done  bool `json:"done"`
}

// NewCodeIndex starts an index over the given recipes and returns immediately.
// The caller searches it while it fills; what has not arrived yet is counted,
// not waited for.
func NewCodeIndex() *CodeIndex {
	return &CodeIndex{sources: map[string]string{}}
}

// Progress reports how much of the instance the index holds.
func (ix *CodeIndex) Progress() Progress {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return Progress{Read: int(atomic.LoadInt64(&ix.read)), Total: int(atomic.LoadInt64(&ix.total)), Done: ix.done}
}

// Lost is every recipe the index could not read.
func (ix *CodeIndex) Lost() []LostRecipe {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return append([]LostRecipe(nil), ix.lost...)
}

// Fill reads each recipe's payload into the index. It is meant to run in a
// goroutine: the index is searchable throughout, and a recipe that cannot be
// read costs that recipe rather than the search.
func (ix *CodeIndex) Fill(ctx context.Context, c *Client, refs []CodeRef) {
	atomic.StoreInt64(&ix.total, int64(len(refs)))

	// The client's own concurrency limit is what paces this; a wait group over
	// every recipe would queue a thousand goroutines on that limit at once, so
	// the fan-out is bounded here too.
	const fan = 8
	var wg sync.WaitGroup
	work := make(chan CodeRef)
	for i := 0; i < fan; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ref := range work {
				rp, err := c.Recipe(ctx, ref.Project, ref.Name)
				ix.mu.Lock()
				if err != nil {
					ix.lost = append(ix.lost, LostRecipe{Ref: ref.Ref, Reason: readFailure(err)})
				} else {
					ix.sources[ref.Ref] = rp.Payload
					ix.order = append(ix.order, ref.Ref)
				}
				ix.mu.Unlock()
				atomic.AddInt64(&ix.read, 1)
			}
		}()
	}
	for _, ref := range refs {
		select {
		case <-ctx.Done():
			close(work)
			wg.Wait()
			ix.finish()
			return
		case work <- ref:
		}
	}
	close(work)
	wg.Wait()
	ix.finish()
}

func (ix *CodeIndex) finish() {
	ix.mu.Lock()
	ix.done = true
	sort.Strings(ix.order)
	sort.Slice(ix.lost, func(i, j int) bool { return ix.lost[i].Ref < ix.lost[j].Ref })
	ix.mu.Unlock()
}

// Replace overwrites one recipe's source, so that a recipe saved from the
// editor is searchable as it now reads rather than as it did when the index
// was built.
func (ix *CodeIndex) Replace(ref, code string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if _, known := ix.sources[ref]; !known {
		ix.order = append(ix.order, ref)
		sort.Strings(ix.order)
	}
	ix.sources[ref] = code
}

// CodeHit is one recipe whose source matches, with the lines that did.
type CodeHit struct {
	Ref     string `json:"ref"`
	Project string `json:"project"`
	Name    string `json:"name"`

	// Count is how many times the query appears in this recipe, which is not
	// len(Lines): the lines shown are capped and the count is not.
	Count int        `json:"count"`
	Lines []CodeLine `json:"lines"`
}

// CodeLine is one matching line, already cut into what comes before the match,
// the match itself and what follows.
//
// Not a position: an offset here is counted in bytes and would be read in the
// browser as a count of UTF-16 units, so the two agree exactly as long as the
// code is ASCII and disagree the first time a comment carries an accent —
// silently, by underlining the wrong half of a word. Sending the three pieces
// is the same split done once, on the side that has the string.
type CodeLine struct {
	N      int    `json:"n"`
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
}

// SearchOptions caps what comes back. Both caps are reported when they bite.
type SearchOptions struct {
	MaxHits  int // recipes, default 60
	MaxLines int // lines per recipe, default 3
}

// CodeResult is a search over the index as it stands.
type CodeResult struct {
	Query string    `json:"query"`
	Hits  []CodeHit `json:"hits"`

	// Matched is how many recipes matched before MaxHits cut the list, and
	// Progress how much of the instance was searched at all.
	Matched  int      `json:"matched"`
	Progress Progress `json:"progress"`

	// Lost is the recipes whose code the index does not hold. Carried on every
	// search rather than only on the first: a narrower search is still narrower
	// an hour later.
	Lost []LostRecipe `json:"lost,omitempty"`
}

// maxLineText is how much of a long line is worth carrying back. A generated
// query can be one line of forty thousand characters, and the palette shows one
// row per hit.
const maxLineText = 300

// Search finds the query in what the index holds, case-insensitively.
//
// Plain substring, not a pattern: the queries this answers are table names,
// column names and literals, and a substring match is the one behaviour a
// reader can predict without being told which flavour of regular expression
// this is.
func (ix *CodeIndex) Search(query string, opts SearchOptions) *CodeResult {
	if opts.MaxHits <= 0 {
		opts.MaxHits = 60
	}
	if opts.MaxLines <= 0 {
		opts.MaxLines = 3
	}
	res := &CodeResult{Query: query, Progress: ix.Progress(), Lost: ix.Lost()}
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return res
	}

	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, ref := range ix.order {
		code := ix.sources[ref]
		if !strings.Contains(strings.ToLower(code), needle) {
			continue
		}
		res.Matched++
		if len(res.Hits) >= opts.MaxHits {
			continue
		}
		project, name := splitRef(ref)
		hit := CodeHit{Ref: ref, Project: project, Name: name}
		for i, line := range strings.Split(code, "\n") {
			at := strings.Index(strings.ToLower(line), needle)
			if at < 0 {
				continue
			}
			hit.Count += strings.Count(strings.ToLower(line), needle)
			if len(hit.Lines) >= opts.MaxLines {
				continue
			}
			before, match, after := cutAround(line, at, len(needle))
			hit.Lines = append(hit.Lines, CodeLine{N: i + 1, Before: before, Match: match, After: after})
		}
		res.Hits = append(res.Hits, hit)
	}
	return res
}

// cutAround cuts a line down to something a one-line row can show, and splits
// it at the match. An ellipsis marks each end that had to be dropped.
func cutAround(line string, at, width int) (before, match, after string) {
	line = strings.ReplaceAll(strings.TrimRight(line, " \t\r"), "\t", "    ")
	trimmed := strings.TrimLeft(line, " ")
	at -= len(line) - len(trimmed)
	if at < 0 {
		at = 0
	}
	line = trimmed
	if at+width > len(line) {
		width = len(line) - at
	}

	start, end := 0, len(line)
	if len(line) > maxLineText {
		start = at - maxLineText/3
		if start < 0 {
			start = 0
		}
		end = start + maxLineText
		if end > len(line) {
			end, start = len(line), len(line)-maxLineText
		}
		// The match itself is never cut: a row showing half a table name is
		// worse than a row showing less of the line around it.
		if start > at {
			start = at
		}
		if end < at+width {
			end = at + width
		}
	}

	before, match, after = line[start:at], line[at:at+width], line[at+width:end]
	if start > 0 {
		before = "…" + before
	}
	if end < len(line) {
		after += "…"
	}
	return before, match, after
}
