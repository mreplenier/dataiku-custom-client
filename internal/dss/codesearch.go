package dss

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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

// DefaultMaxProjects caps how many projects one instance-wide read covers.
//
// Each project is one round trip, and an instance with three hundred of them
// would spend a minute before the first answer. The cap is not silent: whatever
// it leaves out is named among the unread.
const DefaultMaxProjects = 80

// readFailure turns a fetch error into something worth showing, keeping the two
// cases a reader acts on differently apart.
func readFailure(err error) string {
	switch {
	case IsForbidden(err):
		return "cette clé d'API n'a pas le droit de lire ce projet"
	case IsNotFound(err):
		return "projet listé mais sans flow lisible"
	}
	return "flow illisible : " + err.Error()
}

// CodeRef names one recipe to read.
type CodeRef struct {
	Ref     string // the instance graph's spelling, PROJECTKEY.name
	Project string
	Name    string
	Type    string
}

// CodeIndex is the source of every code recipe that could be read.
type CodeIndex struct {
	mu      sync.RWMutex
	sources map[string]string // ref -> code
	order   []string

	total int64
	read  int64

	lost []Unread
	done bool
}

// Unread is something the index does not hold, and why — a recipe whose code
// could not be read, or a whole project that could not be. Without it a search
// is quietly narrower than it claims: a query that matches nothing and a query
// that matches nothing *in what was read* are the same empty list.
type Unread struct {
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

// MarkUnread records something that will never be indexed — a project the key
// cannot read, most often. Called before the fill starts, so the very first
// search already says what it does not cover.
func (ix *CodeIndex) MarkUnread(ref, reason string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.lost = append(ix.lost, Unread{Ref: ref, Reason: reason})
}

// Progress reports how much of the instance the index holds.
func (ix *CodeIndex) Progress() Progress {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return Progress{Read: int(atomic.LoadInt64(&ix.read)), Total: int(atomic.LoadInt64(&ix.total)), Done: ix.done}
}

// Lost is everything the index could not read.
func (ix *CodeIndex) Lost() []Unread {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return append([]Unread(nil), ix.lost...)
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
					ix.lost = append(ix.lost, Unread{Ref: ref.Ref, Reason: readFailure(err)})
				} else {
					ix.put(ref.Ref, rp.Payload)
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
	sort.Slice(ix.lost, func(i, j int) bool { return ix.lost[i].Ref < ix.lost[j].Ref })
	ix.mu.Unlock()
}

// put records one recipe's source, keeping order sorted.
//
// Sorted as it fills rather than once at the end: the recipes arrive in
// whatever order eight goroutines finish in, and a search run while the index
// is still filling would otherwise return a different sixty each time it is
// asked — so the palette's list reshuffles under the cursor every time the
// query is re-asked. Callers hold the write lock.
func (ix *CodeIndex) put(ref, code string) {
	if _, known := ix.sources[ref]; !known {
		at := sort.SearchStrings(ix.order, ref)
		ix.order = append(ix.order, "")
		copy(ix.order[at+1:], ix.order[at:])
		ix.order[at] = ref
	}
	ix.sources[ref] = code
}

// Replace overwrites one recipe's source, so that a recipe saved from the
// editor is searchable as it now reads rather than as it did when the index
// was built.
func (ix *CodeIndex) Replace(ref, code string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.put(ref, code)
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

	// Lost is what the index does not hold — recipes it could not read, and
	// projects it was never allowed to. Carried on every search rather than
	// only on the first: a narrower search is still narrower an hour later.
	Lost []Unread `json:"lost,omitempty"`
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
	// Hits is a list, empty rather than absent: a caller that has to guard
	// against null before counting will forget, and the count is the whole
	// answer when nothing matched.
	res := &CodeResult{Query: query, Hits: []CodeHit{}, Progress: ix.Progress(), Lost: ix.Lost()}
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
			lower := strings.ToLower(line)
			if !strings.Contains(lower, needle) {
				continue
			}
			hit.Count += strings.Count(lower, needle)
			if len(hit.Lines) >= opts.MaxLines {
				continue
			}
			before, match, after := cutAround(line, needle)
			hit.Lines = append(hit.Lines, CodeLine{N: i + 1, Before: before, Match: match, After: after})
		}
		res.Hits = append(res.Hits, hit)
	}
	return res
}

// cutAround cuts a line down to something a one-line row can show, and splits
// it at the match. An ellipsis marks each end that had to be dropped.
//
// The line is normalised first — tabs expanded, indentation dropped — and the
// match is located afterwards, on the string the offsets will actually index.
// Locating it before cost an offset wrong by three per leading tab, which is
// every indented line of SQL there is, and wrong again by however many bytes
// lowercasing happens to add on a line that is not ASCII.
func cutAround(line, needle string) (before, match, after string) {
	line = strings.ReplaceAll(strings.TrimRight(line, " \t\r"), "\t", "    ")
	line = strings.TrimLeft(line, " ")

	at, end := indexFold(line, needle)
	if at < 0 {
		// The needle was found in the line as searched and not in this one,
		// which means it straddled the indentation that was just dropped.
		// Showing the line whole beats dropping it; the empty match is the
		// caller's signal that there is nothing to underline.
		return line, "", ""
	}

	start, stop := 0, len(line)
	if len(line) > maxLineText {
		start = at - maxLineText/3
		if start < 0 {
			start = 0
		}
		stop = start + maxLineText
		if stop > len(line) {
			stop, start = len(line), len(line)-maxLineText
		}
		// The match itself is never cut: a row showing half a table name is
		// worse than a row showing less of the line around it.
		if start > at {
			start = at
		}
		if stop < end {
			stop = end
		}
	}

	before, match, after = line[start:at], line[at:end], line[end:stop]
	if start > 0 {
		before = "…" + before
	}
	if stop < len(line) {
		after += "…"
	}
	return before, match, after
}

// indexFold is strings.Index, case-insensitively, returning both ends of the
// match **in the string it was given**.
//
// Not strings.Index over a lowercased copy: lowercasing can change a string's
// byte length — İ is two bytes and folds to three — so an offset taken in the
// copy indexes the wrong place in the original, and the slice can land
// mid-rune. Scanning the original costs a line's length times the needle's,
// on lines that are already known to hold it.
func indexFold(line, needle string) (at, end int) {
	for at = 0; at < len(line); at++ {
		if end = foldEnd(line, at, needle); end > at {
			return at, end
		}
	}
	return -1, -1
}

// foldEnd returns where a match for needle starting at `at` ends, or 0. The
// window is grown a byte at a time because the match's length in the line is
// not the needle's whenever case folding is involved; a couple of bytes per
// rune is as far as folding ever moves it.
func foldEnd(line string, at int, needle string) int {
	for end := at; end <= len(line) && end-at <= len(needle)*2+4; end++ {
		if strings.ToLower(line[at:end]) == needle {
			return end
		}
	}
	return 0
}

// InstanceCodeRefs is every code recipe of an instance.
//
// Read from each project's recipe listing rather than from its flow graph: the
// listing is one request, carries the recipe type the graph does not, and says
// nothing about the shape of the flow, which this has no use for. Going through
// the graphs is what left the search indexing nothing at all on an instance
// whose graph does not type its nodes.
//
// A project that cannot be read is named rather than skipped: it is a hole in
// every search from then on, and the search is the only thing here that reads
// the whole instance.
func (c *Client) InstanceCodeRefs(ctx context.Context, max int) ([]CodeRef, []Unread, error) {
	projects, err := c.ListProjects(ctx)
	if err != nil {
		return nil, nil, err
	}
	var lost []Unread
	if max <= 0 {
		max = DefaultMaxProjects
	}
	if len(projects) > max {
		for _, p := range projects[max:] {
			lost = append(lost, Unread{
				Ref:    p.Key,
				Reason: fmt.Sprintf("au-delà du plafond de %d projets : cette instance en a %d", max, len(projects)),
			})
		}
		projects = projects[:max]
	}

	types := make([]map[string]string, len(projects))
	errs := make([]error, len(projects))
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func(i int, key string) {
			defer wg.Done()
			types[i], errs[i] = c.RecipeTypes(ctx, key)
		}(i, p.Key)
	}
	wg.Wait()

	var refs []CodeRef
	for i, p := range projects {
		if errs[i] != nil {
			lost = append(lost, Unread{Ref: p.Key, Reason: readFailure(errs[i])})
			continue
		}
		for name, kind := range types[i] {
			if !IsCodeRecipe(kind) {
				continue
			}
			refs = append(refs, CodeRef{
				Ref: p.Key + "." + name, Project: p.Key, Name: name, Type: kind,
			})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Ref < refs[j].Ref })
	sort.Slice(lost, func(i, j int) bool { return lost[i].Ref < lost[j].Ref })
	return refs, lost, nil
}
