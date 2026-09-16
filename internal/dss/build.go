package dss

// Building.
//
// Everything else this client does asks Dataiku a question. This tells it to do
// something — to run recipes, on a cluster, for as long as that takes. So it is
// the one place where the published REST API is used rather than the endpoints
// the Python client happens to call: /projects/{key}/jobs/ is documented and
// carries a stability contract, which matters more here than anywhere else.
//
// A job is started and then watched. DSS answers the start with an id and
// nothing else; whether the thing worked is a separate question asked later.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"dku/internal/model"
)

// BuildMode is how far upstream a build goes.
//
// The three that matter to someone looking at a flow, named for what they do
// rather than for what DSS calls them:
type BuildMode string

const (
	// BuildOnly rebuilds the object and nothing else, whatever state its
	// inputs are in. What you want when you have just changed one recipe.
	BuildOnly BuildMode = "NON_RECURSIVE_FORCED_BUILD"

	// BuildMissing walks upstream and builds whatever is missing or out of
	// date on the way. The ordinary answer to "make this current".
	BuildMissing BuildMode = "RECURSIVE_BUILD"

	// BuildAll rebuilds every dependency whether it needs it or not. Rarely
	// what anyone means, and on a real project it can run for hours.
	BuildAll BuildMode = "RECURSIVE_FORCED_BUILD"
)

// ParseBuildMode reads a mode from the wire. An unknown mode is refused rather
// than defaulted: guessing here would mean running the wrong amount of compute.
func ParseBuildMode(s string) (BuildMode, error) {
	switch BuildMode(s) {
	case BuildOnly, BuildMissing, BuildAll:
		return BuildMode(s), nil
	}
	return "", fmt.Errorf("mode de build inconnu: %q", s)
}

// Recursive reports whether a mode touches anything but the target itself.
func (m BuildMode) Recursive() bool { return m != BuildOnly }

// BuildTarget is one object to build. DSS takes a list, and takes the project
// key on each entry, which is what lets a build reach an object in another
// project.
type BuildTarget struct {
	ProjectKey string `json:"projectKey"`
	ID         string `json:"id"`
	Type       string `json:"type"`
	Partition  string `json:"partition"`
}

// BuildTargetType is what DSS calls the kind of object in a job request. It is
// not the same vocabulary as the flow graph's node types, which is why this
// mapping exists rather than a string conversion.
//
// A recipe has no entry: you do not build a recipe, you build what it writes.
// Callers resolve that before getting here, and an object with no answer is
// refused rather than sent as something it is not.
func BuildTargetType(kind model.NodeKind) (string, bool) {
	switch kind {
	case model.KindDataset:
		return "DATASET", true
	case model.KindManagedFolder:
		return "MANAGED_FOLDER", true
	case model.KindSavedModel:
		return "SAVED_MODEL", true
	case model.KindModelEvaluationStore:
		return "MODEL_EVALUATION_STORE", true
	case model.KindStreamingEndpoint:
		return "STREAMING_ENDPOINT", true
	}
	return "", false
}

type buildRequest struct {
	Type    BuildMode     `json:"type"`
	Outputs []BuildTarget `json:"outputs"`
}

// startBuildResponse is what DSS answers a job start with. Only the id is
// promised; the state comes from asking about the job afterwards.
type startBuildResponse struct {
	ID    string `json:"id"`
	JobID string `json:"jobId"`
}

// StartBuild asks DSS to build the given objects and returns the job's id.
//
// It does not wait. A build of anything real outlasts an HTTP request, and a
// caller that wants to know how it went asks Job.
func (c *Client) StartBuild(ctx context.Context, projectKey string, targets []BuildTarget, mode BuildMode) (string, error) {
	if len(targets) == 0 {
		return "", fmt.Errorf("rien à construire")
	}
	var resp startBuildResponse
	path := "/projects/" + escape(projectKey) + "/jobs/"
	body := buildRequest{Type: mode, Outputs: targets}
	if err := c.post(ctx, path, nil, body, &resp); err != nil {
		return "", err
	}
	id := firstNonEmpty(resp.ID, resp.JobID)
	if id == "" {
		return "", fmt.Errorf("DSS a accepté le build sans renvoyer d'identifiant de job")
	}
	return id, nil
}

// Job is where a build has got to.
type Job struct {
	ID    string `json:"id"`
	State string `json:"state"`

	// Done and Failed are derived rather than reported, so that every caller
	// agrees on what a state means. DSS has more states than these two
	// questions, and more of them than any one version documents.
	Done   bool `json:"done"`
	Failed bool `json:"failed"`

	// Activities are the steps the job breaks down into — one per recipe it
	// runs. A build of one object with its dependencies is a dozen of these,
	// and "running" said about the whole thing is not an answer to how far
	// along it is.
	//
	// Empty when the instance does not report them, and the job is then exactly
	// what it was before: a state and nothing else.
	Activities []Activity `json:"activities,omitempty"`
	Finished   int        `json:"finished"`
	Total      int        `json:"total"`
}

// Activity is one step of a job: a recipe being run to write something.
type Activity struct {
	ID     string `json:"id"`
	Target string `json:"target,omitempty"` // what it writes, when DSS says
	State  string `json:"state"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed"`
}

// jobResponse reads the job payload from either shape DSS has used: the status
// nested under baseStatus, or flat at the top level.
//
// The activities are read as raw JSON and decoded one by one, because this part
// of the payload is the least documented and the most likely to differ between
// versions — and a job whose activities cannot be read should still report the
// one thing that was never in doubt, which is whether it is still running.
type jobResponse struct {
	BaseStatus struct {
		JobID string    `json:"jobId"`
		State stateName `json:"state"`
	} `json:"baseStatus"`
	ID    string    `json:"id"`
	JobID string    `json:"jobId"`
	State stateName `json:"state"`

	Activities map[string]json.RawMessage `json:"activities"`
	Globals    struct {
		Activities map[string]json.RawMessage `json:"activities"`
	} `json:"globalState"`
}

// jobActivity is one activity, read across the spellings DSS has used for the
// two things worth knowing: where it has got to, and what it is writing.
//
// The states go through stateName for the reason the listing's do: a field DSS
// spells as a boolean in some version should cost the state of that one step,
// never the decoding of everything around it.
type jobActivity struct {
	State         stateName `json:"state"`
	ActivityState stateName `json:"activityState"`

	TargetDataset string `json:"targetDataset"`
	Target        string `json:"target"`
	TargetRef     string `json:"targetRef"`
	Def           struct {
		TargetDataset string `json:"targetDataset"`
		Target        string `json:"target"`
	} `json:"def"`
}

// readActivities turns whichever activity map the instance sent into a sorted
// list, so the panel that shows them does not reshuffle on every poll.
func readActivities(resp jobResponse) []Activity {
	raw := resp.Activities
	if len(raw) == 0 {
		raw = resp.Globals.Activities
	}
	if len(raw) == 0 {
		return nil
	}
	ids := make([]string, 0, len(raw))
	for id := range raw {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := make([]Activity, 0, len(ids))
	for _, id := range ids {
		var a jobActivity
		if err := json.Unmarshal(raw[id], &a); err != nil {
			continue
		}
		state := strings.ToUpper(firstNonEmpty(string(a.State), string(a.ActivityState)))
		act := Activity{
			ID:     id,
			Target: firstNonEmpty(a.TargetDataset, a.Target, a.TargetRef, a.Def.TargetDataset, a.Def.Target),
			State:  state,
		}
		act.Done, act.Failed = finished(state)
		// A step DSS skipped did not run and did not fail: it had nothing to do.
		if strings.Contains(strings.ToUpper(state), "SKIP") {
			act.Done, act.Failed = true, false
		}
		out = append(out, act)
	}
	return out
}

// Job asks how a build is getting on.
func (c *Client) Job(ctx context.Context, projectKey, jobID string) (Job, error) {
	var resp jobResponse
	path := "/projects/" + escape(projectKey) + "/jobs/" + escape(jobID) + "/"
	if err := c.get(ctx, path, nil, &resp); err != nil {
		return Job{}, err
	}
	state := strings.ToUpper(firstNonEmpty(string(resp.BaseStatus.State), string(resp.State)))
	job := Job{
		ID:         firstNonEmpty(resp.BaseStatus.JobID, resp.ID, resp.JobID, jobID),
		State:      state,
		Activities: readActivities(resp),
	}
	job.Total = len(job.Activities)
	for _, a := range job.Activities {
		if a.Done {
			job.Finished++
		}
	}
	job.Done, job.Failed = finished(state)
	return job, nil
}

// finished says what a job or activity state means, and says as little as it
// can get away with.
//
// Only a state that plainly names a failure counts as one. Everything else this
// client does not recognise is left running — which is the opposite of what it
// did at first, and the reason: DSS has more job states than any one version
// documents, they differ between versions, and treating the unknown as failure
// meant a build that was running perfectly well was reported as broken. A build
// wrongly shown as still going is corrected by the next poll a few seconds
// later. A build wrongly shown as failed sends someone looking for a problem
// that does not exist.
func finished(state string) (done, failed bool) {
	u := strings.ToUpper(strings.ReplaceAll(state, "_", ""))
	switch {
	case strings.Contains(u, "FAIL"), strings.Contains(u, "ABORT"), strings.Contains(u, "ERROR"):
		return true, true
	case u == "DONE", u == "SUCCESS", strings.Contains(u, "SUCCEED"), strings.Contains(u, "FINISHED"):
		return true, false
	}
	return false, false
}
