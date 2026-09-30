package dss

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"dku/internal/model"
)

// A diamond: two branches between the same two ends, one of them slow. The whole
// build waits on the slow one, and that is the only place making something
// faster makes the build faster.
func timingGraph() *model.Graph {
	nodes := []model.Node{
		{ID: "src", Name: "src", Kind: model.KindDataset},
		{ID: "r_fast", Name: "r_fast", Kind: model.KindRecipe},
		{ID: "fast", Name: "fast", Kind: model.KindDataset},
		{ID: "r_slow", Name: "r_slow", Kind: model.KindRecipe},
		{ID: "slow", Name: "slow", Kind: model.KindDataset},
		{ID: "r_join", Name: "r_join", Kind: model.KindRecipe},
		{ID: "out", Name: "out", Kind: model.KindDataset},
	}
	edges := []model.Edge{
		{From: "src", To: "r_fast"}, {From: "r_fast", To: "fast"},
		{From: "src", To: "r_slow"}, {From: "r_slow", To: "slow"},
		{From: "fast", To: "r_join"}, {From: "slow", To: "r_join"},
		{From: "r_join", To: "out"},
	}
	return model.NewGraph("TEST", nodes, edges)
}

func TestCriticalPathFollowsTheSlowBranch(t *testing.T) {
	g := timingGraph()
	durations := map[string]int64{
		"src": 1000, "fast": 2000, "slow": 30000, "out": 5000,
	}

	path, total := CriticalPath(g, durations)
	if got := strings.Join(path, " → "); got != "src → r_slow → slow → r_join → out" {
		t.Errorf("chemin = %q", got)
	}
	// 1000 + 30000 + 5000: the recipes themselves have no duration of their own,
	// which is right — what takes time is writing the object.
	if total != 36000 {
		t.Errorf("durée = %d, attendait 36000", total)
	}
}

// The longest chain of durations, not the longest chain of objects: a build
// waits on time, not on steps.
func TestCriticalPathIsNotSimplyTheLongestChain(t *testing.T) {
	nodes := []model.Node{
		{ID: "a", Kind: model.KindDataset}, {ID: "b", Kind: model.KindDataset},
		{ID: "c", Kind: model.KindDataset}, {ID: "d", Kind: model.KindDataset},
		{ID: "z", Kind: model.KindDataset},
	}
	// a → b → c → z is three short steps; a → d → z has one very long one.
	edges := []model.Edge{
		{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "c", To: "z"},
		{From: "a", To: "d"}, {From: "d", To: "z"},
	}
	g := model.NewGraph("TEST", nodes, edges)
	durations := map[string]int64{"a": 1, "b": 1, "c": 1, "d": 900, "z": 1}

	path, total := CriticalPath(g, durations)
	if got := strings.Join(path, " → "); got != "a → d → z" {
		t.Errorf("chemin = %q, attendait la branche lente et non la plus longue", got)
	}
	if total != 902 {
		t.Errorf("durée = %d", total)
	}
}

func TestCriticalPathOfAProjectNeverBuiltIsEmpty(t *testing.T) {
	if path, total := CriticalPath(timingGraph(), map[string]int64{}); path != nil || total != 0 {
		t.Errorf("chemin = %v (%d), attendait rien", path, total)
	}
}

// The durations are read out of the same payload the live build panel reads, so
// they have to survive the same shape: activities under globalState, naming what
// they wrote with a reference object. A version of this that only knew the flat
// shape showed an empty durations view against a real instance.
func TestTimingsReadTheNestedActivityShape(t *testing.T) {
	listing := `[{"id":"j1","state":"DONE","stableState":true,"startTime":1000,"endTime":1900}]`
	detail := `{"baseStatus":{"jobId":"j1","state":"DONE"},"globalState":{"activities":{
	  "compute_clients_NP":{"state":"DONE","startTime":1000,"endTime":1600,
	    "def":{"targets":[{"projectKey":"P","type":"DATASET","id":"clients"}]}}}}}`
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/jobs/") {
			w.Write([]byte(listing))
			return
		}
		w.Write([]byte(detail))
	}))

	tm, err := c.Timings(context.Background(), "P", 0)
	if err != nil {
		t.Fatalf("Timings: %v", err)
	}
	if len(tm.Objects) != 1 || tm.Objects[0].Ref != "clients" || tm.Objects[0].LastMS != 600 {
		t.Fatalf("objets = %+v", tm.Objects)
	}
}

// The aggregation: the last run, the mean, the max, and a total that is what one
// full run costs.
func TestTimingsAddUpTheRecentBuilds(t *testing.T) {
	// Two finished jobs and one that failed. The failed one must not count: its
	// steps say how long they took before it stopped.
	listing := `[
	 {"id":"j3","stableState":"FAILED","startTime":3000,"endTime":3900},
	 {"id":"j2","stableState":"DONE","startTime":2000,"endTime":2900},
	 {"id":"j1","stableState":"DONE","startTime":1000,"endTime":1900}
	]`
	details := map[string]string{
		"j1": `{"activities":{
		  "a1":{"targetDataset":"clients","state":"DONE","startTime":1000,"endTime":1600},
		  "a2":{"targetDataset":"scores","state":"DONE","startTime":1600,"endTime":1900}}}`,
		"j2": `{"activities":{
		  "a1":{"targetDataset":"clients","state":"DONE","startTime":2000,"endTime":2400},
		  "a2":{"targetDataset":"scores","state":"DONE","startTime":2400,"endTime":2900}}}`,
		"j3": `{"activities":{
		  "a1":{"targetDataset":"clients","state":"DONE","startTime":3000,"endTime":3900}}}`,
	}
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/jobs/") {
			w.Write([]byte(listing))
			return
		}
		for id, body := range details {
			if strings.Contains(r.URL.Path, "/jobs/"+id+"/") {
				w.Write([]byte(body))
				return
			}
		}
		http.NotFound(w, r)
	}))

	tm, err := c.Timings(context.Background(), "P", 0)
	if err != nil {
		t.Fatalf("Timings: %v", err)
	}
	if tm.Jobs != 2 {
		t.Errorf("%d builds retenus, attendait les 2 terminés", tm.Jobs)
	}
	got := map[string]ObjectTiming{}
	for _, o := range tm.Objects {
		got[o.Ref] = o
	}
	clients := got["clients"]
	// Last is j2's 400, mean of 400 and 600 is 500, max is 600.
	if clients.LastMS != 400 || clients.MeanMS != 500 || clients.MaxMS != 600 || clients.Runs != 2 {
		t.Errorf("clients = %+v", clients)
	}
	// Slowest first, and the total is what one full run costs.
	if tm.Objects[0].Ref != "scores" {
		t.Errorf("premier = %s, attendait le plus lent", tm.Objects[0].Ref)
	}
	if tm.Total != 900 {
		t.Errorf("total = %d, attendait 500 + 400", tm.Total)
	}
}

// The shape a real instance sends: `stableState` is a boolean, and the state is
// named by `state`. A listing read as a string there decoded to nothing at all,
// and the whole durations view came back as an error.
func TestListJobsReadsTheRealListingShape(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"j2","state":"DONE","stableState":true,"startTime":2000,"endTime":2900},
		                 {"id":"j1","state":"RUNNING","stableState":false,"startTime":1000}]`))
	}))

	jobs, err := c.ListJobs(context.Background(), "P")
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("%d builds lus, attendait 2", len(jobs))
	}
	// The state comes from the field that names one; `true` never becomes a state.
	if jobs[0].State != "DONE" || jobs[1].State != "RUNNING" {
		t.Errorf("états = %q et %q", jobs[0].State, jobs[1].State)
	}
}

// A job that cannot be read costs that job, not the answer.
func TestTimingsSurviveAnUnreadableJob(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs/"):
			w.Write([]byte(`[{"id":"good","stableState":"DONE","startTime":2000,"endTime":2900},
			                 {"id":"bad","stableState":"DONE","startTime":1000,"endTime":1900}]`))
		case strings.Contains(r.URL.Path, "/jobs/good/"):
			w.Write([]byte(`{"activities":{"a":{"targetDataset":"clients","state":"DONE","startTime":2000,"endTime":2500}}}`))
		default:
			http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
		}
	}))

	tm, err := c.Timings(context.Background(), "P", 0)
	if err != nil {
		t.Fatalf("Timings: %v", err)
	}
	if len(tm.Objects) != 1 || tm.Objects[0].LastMS != 500 {
		t.Errorf("objets = %+v", tm.Objects)
	}
}

func TestHumaniseReadsLikeSomeoneSayingIt(t *testing.T) {
	for _, tc := range []struct {
		ms   int64
		want string
	}{
		{0, ""}, {450, "450 ms"}, {2500, "2.5 s"},
		{90_000, "1 min 30 s"}, {7_500_000, "2 h 05 min"},
	} {
		if got := Humanise(tc.ms); got != tc.want {
			t.Errorf("Humanise(%d) = %q, attendait %q", tc.ms, got, tc.want)
		}
	}
}

// The durations view covers every dataset with its metrics, and the inspector's
// prefetch has usually read them all already: those are taken as they are, and
// only the rest cost a request.
func TestAddMetricsReadsOnlyWhatItWasNotGiven(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]bool{}
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path] = true
		mu.Unlock()
		w.Write([]byte(`{"metrics":[{"metric":{"id":"reporting:BUILD_DURATION"},"lastValues":[{"value":"700"}]}]}`))
	}))

	tm := &Timing{Objects: []ObjectTiming{{Ref: "clients", Runs: 2, LastMS: 400}}, Total: 400}
	have := map[string]*DatasetMetrics{"scores": {BuildMS: 300}}
	c.AddMetrics(context.Background(), "P", tm, []string{"clients", "scores", "ventes"}, have)

	if len(asked) != 1 || !asked["/public/api/projects/P/datasets/ventes/metrics/last/NP"] {
		t.Errorf("lu %v, attendait ventes seul", asked)
	}
	if tm.Total != 400+300+700 || tm.FromMetrics != 2 || tm.Unread != 0 {
		t.Errorf("total %d, %d par les métriques, %d illisibles", tm.Total, tm.FromMetrics, tm.Unread)
	}
}
