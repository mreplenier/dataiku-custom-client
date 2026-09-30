package dss

// How long a project takes to build, object by object.
//
// A flow says what depends on what. It does not say where the night goes — and
// on a project that takes four hours, that is the question. DSS holds the
// answer, spread across every past job: each one breaks into activities, each
// activity writes one object and has a start and an end. Nobody reads that,
// because reading it means opening twenty jobs and adding up.
//
// So it is added up here. What comes out is three things, and the third is the
// one worth the work:
//
//   How long each object took, last time and on average, so the flow can be
//   painted by it and the expensive corner stops being a matter of opinion.
//
//   What a full run costs, as the sum of the last durations.
//
//   The **critical path**: the longest chain of durations through the flow. It
//   is what a full run actually waits on, and it is the only one of the three
//   that says what to do — shortening anything off that chain changes nothing at
//   all, and every hour spent on the wrong step is spent because this was never
//   computed.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"dku/internal/model"
)

// Timing is a project's build history, reduced to durations.
type Timing struct {
	Project string `json:"project"`

	// Jobs is how many past builds were read, and Window the span they cover in
	// milliseconds. Both are shown: an average over three builds from this
	// morning and one over twenty from the last month are different claims.
	Jobs   int   `json:"jobs"`
	Window int64 `json:"window,omitempty"`

	Objects []ObjectTiming `json:"objects"`

	// FromMetrics is how many of those objects got their duration from the
	// dataset's own metrics rather than from a job. Zero on the cheap read.
	FromMetrics int `json:"fromMetrics,omitempty"`

	// Unread is how many datasets of the project still have no duration after
	// everything that was asked. Said rather than left out: a total that covers
	// a third of a project and looks like a whole one is the sort of number
	// people plan around.
	Unread int `json:"unread,omitempty"`

	// Coverage says in words what the total covers. It is built here because
	// the sentence depends on which reads were made, and the page paints.
	Coverage string `json:"coverage,omitempty"`

	// Total is what one full run costs, as the sum of what each object last
	// took. Critical is the chain that decides when it finishes, and CriticalMS
	// its length — which is the number to compare Total against, because the
	// difference between them is what runs in parallel.
	Total      int64    `json:"total"`
	Critical   []string `json:"critical,omitempty"`
	CriticalMS int64    `json:"criticalMs,omitempty"`
}

// ObjectTiming is one object's history.
type ObjectTiming struct {
	Ref  string `json:"ref"`
	Runs int    `json:"runs"`

	LastMS int64 `json:"lastMs"`
	MeanMS int64 `json:"meanMs"`
	MaxMS  int64 `json:"maxMs"`

	// LastAt is when the most recent of those runs finished, so a duration can
	// be read with the date it belongs to rather than as a timeless fact.
	LastAt int64 `json:"lastAt,omitempty"`

	// FromMetric marks an object whose duration is its last build's, read from
	// its own metrics. There is exactly one value behind it, so there is no
	// mean and no maximum — and MeanMS stays zero rather than repeating LastMS,
	// which would present one measurement as an average of measurements.
	FromMetric bool `json:"fromMetric,omitempty"`
}

// JobSummary is one line of the job listing.
type JobSummary struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	State string `json:"state,omitempty"`
	Start int64  `json:"start,omitempty"`
	End   int64  `json:"end,omitempty"`
}

// stateName reads a field that is supposed to name a job state, across the
// types DSS has given it.
//
// `stableState` is why this exists: on a real instance it is a boolean — "this
// job has settled" — while elsewhere it carries the state name, and a plain
// string field made the whole listing fail to decode, which took the durations
// view down with it.
//
// Anything that is not a string decodes to empty rather than to its literal
// text: `true` is not a state, and a state invented from it would be believed.
// The state is then read from the fields that do name one.
type stateName string

func (s *stateName) UnmarshalJSON(b []byte) error {
	*s = ""
	if len(b) == 0 || b[0] != '"' {
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return err
	}
	*s = stateName(str)
	return nil
}

// jobListEntry reads the listing defensively. DSS has moved these fields
// between the entry and a nested `def` across versions, and a listing this
// client cannot read is a feature that silently reports no history at all.
type jobListEntry struct {
	ID          string    `json:"id"`
	JobID       string    `json:"jobId"`
	State       stateName `json:"state"`
	StableState stateName `json:"stableState"`
	StartTime   int64     `json:"startTime"`
	EndTime     int64     `json:"endTime"`
	Def         struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Initiator string `json:"initiator"`
	} `json:"def"`
	Name       string `json:"name"`
	BaseStatus struct {
		JobID     string    `json:"jobId"`
		State     stateName `json:"state"`
		StartTime int64     `json:"startTime"`
		EndTime   int64     `json:"endTime"`
	} `json:"baseStatus"`
}

// ListJobs returns the project's past builds, most recent first.
func (c *Client) ListJobs(ctx context.Context, projectKey string) ([]JobSummary, error) {
	var raw []jobListEntry
	path := "/projects/" + escape(projectKey) + "/jobs/"
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]JobSummary, 0, len(raw))
	for _, e := range raw {
		id := firstNonEmpty(e.ID, e.JobID, e.Def.ID, e.BaseStatus.JobID)
		if id == "" {
			continue
		}
		out = append(out, JobSummary{
			ID:    id,
			Name:  firstNonEmpty(e.Def.Name, e.Name),
			State: strings.ToUpper(firstNonEmpty(string(e.StableState), string(e.State), string(e.BaseStatus.State))),
			Start: firstNonZero(e.StartTime, e.BaseStatus.StartTime),
			End:   firstNonZero(e.EndTime, e.BaseStatus.EndTime),
		})
	}
	// Newest first, and by start time rather than by the order DSS listed them:
	// that order is not documented and has changed.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	return out, nil
}

// jobDurations reads one job and returns how long each object it wrote took.
//
// The activities are read by the same pair — findActivities and jobActivity —
// that the live build panel uses, and deliberately so: the two views ask the
// same payload the same question, and when they each had their own reader, a
// version of DSS that moved the activities broke one of them and not the other.
func (c *Client) jobDurations(ctx context.Context, projectKey, jobID string) (map[string]int64, int64, error) {
	var raw json.RawMessage
	path := "/projects/" + escape(projectKey) + "/jobs/" + escape(jobID) + "/"
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, 0, err
	}
	blobs, _ := findActivities(raw)
	out := make(map[string]int64, len(blobs))
	var last int64
	for _, blob := range blobs {
		var a jobActivity
		if err := json.Unmarshal(blob.Raw, &a); err != nil {
			continue
		}
		target := a.target(projectKey)
		start, end := a.StartTime, a.EndTime
		if target == "" || start <= 0 || end <= start {
			continue
		}
		// The longest of them, when an object was written more than once in the
		// same job: what someone wants to know is what it costs to build, not
		// what a retry of it cost.
		if d := end - start; d > out[target] {
			out[target] = d
		}
		if end > last {
			last = end
		}
	}
	return out, last, nil
}

// maxTimingJobs is how far back this looks. Twenty builds is a fortnight on a
// project built nightly, which is recent enough to be about the project as it is
// now and long enough for an average to mean something.
const maxTimingJobs = 20

// Timings reads the project's recent builds and adds them up.
//
// One request for the listing, then one per job, run together: they are
// independent reads and the client's own concurrency limit is what keeps them
// from becoming a burst. A job that cannot be read is skipped rather than
// failing the lot — a history with nineteen builds in it is an answer.
func (c *Client) Timings(ctx context.Context, projectKey string, want int) (*Timing, error) {
	if want <= 0 || want > maxTimingJobs {
		want = maxTimingJobs
	}
	jobs, err := c.ListJobs(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	// Only builds that finished. A job that failed halfway says how long its
	// steps took before it stopped, which is not how long they take.
	done := make([]JobSummary, 0, want)
	for _, j := range jobs {
		if j.State == "DONE" || j.State == "SUCCESS" {
			done = append(done, j)
		}
		if len(done) == want {
			break
		}
	}
	out := &Timing{Project: projectKey, Jobs: len(done)}
	if len(done) == 0 {
		return out, nil
	}
	out.Window = done[0].End - done[len(done)-1].Start

	type run struct {
		durations map[string]int64
		at        int64
	}
	runs := make([]run, len(done))
	var wg sync.WaitGroup
	for i, j := range done {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			d, at, err := c.jobDurations(ctx, projectKey, id)
			if err != nil {
				return
			}
			runs[i] = run{durations: d, at: at}
		}(i, j.ID)
	}
	wg.Wait()

	type acc struct {
		runs         int
		sum, max     int64
		last, lastAt int64
	}
	byRef := map[string]*acc{}
	// Walked newest first, so the first duration seen for an object is its last.
	for _, r := range runs {
		for ref, d := range r.durations {
			a := byRef[ref]
			if a == nil {
				a = &acc{}
				byRef[ref] = a
			}
			a.runs++
			a.sum += d
			if d > a.max {
				a.max = d
			}
			if a.last == 0 {
				a.last, a.lastAt = d, r.at
			}
		}
	}

	for ref, a := range byRef {
		t := ObjectTiming{
			Ref:    ref,
			Runs:   a.runs,
			LastMS: a.last,
			MeanMS: a.sum / int64(a.runs),
			MaxMS:  a.max,
			LastAt: a.lastAt,
		}
		out.Objects = append(out.Objects, t)
		out.Total += t.LastMS
	}
	sortTimings(out.Objects)
	return out, nil
}

// AddMetrics fills in the objects the job history did not reach.
//
// The history covers the project's last twenty builds, which on a real project
// is thirty-two objects out of five hundred and sixty-six — so the total it adds
// up to is a fraction of a run, and the critical path is the longest chain
// through that fraction. Each dataset's own metrics carry its last build's
// duration, so asking every one of them is what makes both numbers cover the
// project.
//
// It costs one read per dataset, which is why nothing calls it on its own: it is
// what an explicit, armed action asks for. have is the metrics already read —
// the inspector's prefetch reads every dataset's — and only the rest are asked
// for again.
//
// An object already timed by the history keeps that timing. The two agree — the
// same object came back at 373650 ms from both on the instance this was checked
// against — and the history is the richer of the two, carrying a mean and a
// maximum where a metric carries one value.
func (c *Client) AddMetrics(ctx context.Context, projectKey string, t *Timing, datasets []string, have map[string]*DatasetMetrics) {
	if t == nil {
		return
	}
	known := make(map[string]bool, len(t.Objects))
	for _, o := range t.Objects {
		known[o.Ref] = true
	}
	var missing []string
	for _, ref := range datasets {
		if !known[ref] {
			missing = append(missing, ref)
		}
	}

	found := make([]*DatasetMetrics, len(missing))
	var wg sync.WaitGroup
	for i, ref := range missing {
		if m := have[ref]; m != nil {
			found[i] = m
			continue
		}
		wg.Add(1)
		go func(i int, ref string) {
			defer wg.Done()
			found[i] = c.DatasetMetrics(ctx, projectKey, ref)
		}(i, ref)
	}
	wg.Wait()

	for i, m := range found {
		if m == nil || m.BuildMS <= 0 {
			continue
		}
		t.Objects = append(t.Objects, ObjectTiming{
			Ref:        missing[i],
			Runs:       1,
			LastMS:     m.BuildMS,
			LastAt:     m.BuiltAt,
			FromMetric: true,
		})
		t.Total += m.BuildMS
		t.FromMetrics++
	}
	sortTimings(t.Objects)
	t.Unread = len(missing) - t.FromMetrics
}

// Clone is a copy that AddMetrics, Describe and the critical path can write
// to without touching the original, which a cache hands to every reader.
func (t *Timing) Clone() *Timing {
	out := *t
	out.Objects = append([]ObjectTiming(nil), t.Objects...)
	out.Critical = append([]string(nil), t.Critical...)
	return &out
}

// Describe writes, in words, what the total covers. Called once everything
// that was going to be read has been.
func (t *Timing) Describe(datasets int) {
	timed := len(t.Objects)
	switch {
	case timed == 0:
		t.Coverage = "aucun build lu : ce projet n'a pas d'historique, et aucun de ses objets ne porte de métrique de durée."
	case t.FromMetrics > 0:
		t.Coverage = fmt.Sprintf("%d objets datés : %d par les %d derniers builds, %d par leurs métriques.",
			timed, timed-t.FromMetrics, t.Jobs, t.FromMetrics)
		if t.Unread > 0 {
			t.Coverage += fmt.Sprintf(" %d n'ont jamais été construits ou ne portent pas de métrique.", t.Unread)
		}
	case datasets > timed:
		t.Coverage = fmt.Sprintf("%d objets datés, ceux que les %d derniers builds ont touchés. Le reste du projet — %d objets — n'y était pas : ce total ne couvre pas un run complet.",
			timed, t.Jobs, datasets-timed)
	default:
		t.Coverage = fmt.Sprintf("%d objets datés, sur les %d derniers builds.", timed, t.Jobs)
	}
}

func sortTimings(objects []ObjectTiming) {
	// Slowest first: the list is read to find where the time goes.
	sort.Slice(objects, func(i, j int) bool {
		if objects[i].LastMS != objects[j].LastMS {
			return objects[i].LastMS > objects[j].LastMS
		}
		return objects[i].Ref < objects[j].Ref
	})
}

// CriticalPath is the longest chain of durations through the flow.
//
// Not the longest chain of objects: the one whose durations add up to the most.
// A full build finishes when its slowest chain does, so this is the only part of
// the flow where making something faster makes the build faster — and on a real
// project it is rarely the step people assume.
//
// The graph is a DAG, so this is one pass in topological order: the cost of
// reaching an object is its own duration plus the most expensive way in.
func CriticalPath(g *model.Graph, durations map[string]int64) ([]string, int64) {
	order, ok := topological(g)
	if !ok {
		// A cycle means the flow is not a flow. Refusing beats returning a path
		// that is really a loop travelled once.
		return nil, 0
	}
	cost := make(map[string]int64, len(order))
	from := make(map[string]string, len(order))
	up := map[string][]string{}
	for _, e := range g.Edges {
		up[e.To] = append(up[e.To], e.From)
	}

	var best string
	var bestCost int64
	for _, ref := range order {
		var bestIn int64
		var bestPred string
		for _, pred := range up[ref] {
			if cost[pred] > bestIn {
				bestIn, bestPred = cost[pred], pred
			}
		}
		cost[ref] = bestIn + durations[ref]
		from[ref] = bestPred
		if cost[ref] > bestCost {
			best, bestCost = ref, cost[ref]
		}
	}
	if bestCost == 0 {
		return nil, 0
	}
	var path []string
	for ref := best; ref != ""; ref = from[ref] {
		path = append(path, ref)
	}
	// Walked back from the end, so it comes out reversed.
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path, bestCost
}

// topological orders the graph so every object comes after what it depends on.
func topological(g *model.Graph) ([]string, bool) {
	indegree := map[string]int{}
	down := map[string][]string{}
	for _, n := range g.Nodes {
		indegree[n.ID] += 0
	}
	for _, e := range g.Edges {
		down[e.From] = append(down[e.From], e.To)
		indegree[e.To]++
	}
	// Seeded in the graph's own node order rather than a map's, so the same
	// graph gives the same path twice.
	queue := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if indegree[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}
	out := make([]string, 0, len(g.Nodes))
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		out = append(out, ref)
		for _, next := range down[ref] {
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	return out, len(out) == len(g.Nodes)
}

// Humanise is how a duration is said out loud. In Go rather than in the page
// because it is the same sentence in the panel, the inspector and the legend,
// and three implementations of it would disagree on the day one of them changed.
func Humanise(ms int64) string {
	switch {
	case ms <= 0:
		return ""
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	case ms < 3_600_000:
		return fmt.Sprintf("%d min %02d s", ms/60_000, (ms%60_000)/1000)
	default:
		return fmt.Sprintf("%d h %02d min", ms/3_600_000, (ms%3_600_000)/60_000)
	}
}
