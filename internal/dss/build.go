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
	"bytes"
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

	// Note says what could not be read of this job, and is shown as it is. A
	// recursive build whose steps came back empty looks exactly like a build
	// that has not started yet — same empty list, same bar at zero — and the
	// difference between "nothing has happened" and "this instance did not say"
	// is the whole answer someone is looking at the panel for.
	Note string `json:"note,omitempty"`

	// Failure is why a failed job failed, as far as it could be read. Nil until
	// the job has failed, and filled by ExplainFailure rather than by Job: the
	// log it may have to read is a second request nobody needs while the job
	// is still running.
	Failure *Failure `json:"failure,omitempty"`
}

// Activity is one step of a job: a recipe being run to write something.
type Activity struct {
	ID     string `json:"id"`
	Target string `json:"target,omitempty"` // what it writes, when DSS says
	State  string `json:"state"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed"`

	// Error is the message DSS attached to a failed step, when it attached one.
	Error string `json:"error,omitempty"`
}

// jobResponse reads the job payload from either shape DSS has used: the status
// nested under baseStatus, or flat at the top level.
//
// It stops at the state. The activities are not a field here because there is no
// one field they are in — see findActivities — and a job whose activities cannot
// be read should still report the one thing that was never in doubt, which is
// whether it is still running.
type jobResponse struct {
	BaseStatus struct {
		JobID string    `json:"jobId"`
		State stateName `json:"state"`
	} `json:"baseStatus"`
	ID    string    `json:"id"`
	JobID string    `json:"jobId"`
	State stateName `json:"state"`
}

// activityBlob is one activity as the instance sent it, under the id it was
// filed with.
type activityBlob struct {
	ID  string
	Raw json.RawMessage
}

// findActivities pulls a job's steps out of its payload, wherever they are.
//
// A build of one object is its own single step, so this only ever shows up on a
// recursive build — which is exactly the build worth watching, and the one that
// came back as a bar at zero with nothing under it.
//
// Three things vary here and none of them is in the published reference: the
// activities sit at the top level on some versions and under `globalState` or
// `baseStatus` on others; they come as a map keyed by activity id or as a list;
// and an activity names what it writes in half a dozen ways. So the payload is
// *searched* for whatever is called "activities" rather than read from a path
// this client would have had to guess. Breadth-first, so the shallowest wins,
// and bounded in depth and width, because it runs on every poll of a payload
// whose shape is not known.
//
// The second return is the field names the payload did carry. It is what lets
// the window say "DSS sent these fields and none of them were the steps"
// instead of showing an empty list as though the build had none.
func findActivities(raw json.RawMessage) ([]activityBlob, []string) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil
	}
	fields := make([]string, 0, len(top))
	for k := range top {
		fields = append(fields, k)
	}
	sort.Strings(fields)

	const maxDepth, maxObjects = 5, 400
	level, seen := []map[string]json.RawMessage{top}, 0
	for depth := 0; depth < maxDepth && len(level) > 0; depth++ {
		var next []map[string]json.RawMessage
		for _, obj := range level {
			if blobs := activitiesIn(obj["activities"]); len(blobs) > 0 {
				return blobs, fields
			}
			// Sorted, so that two payloads with the same shape are walked in the
			// same order and the answer does not depend on map iteration.
			keys := make([]string, 0, len(obj))
			for k := range obj {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				var child map[string]json.RawMessage
				if json.Unmarshal(obj[k], &child) != nil || len(child) == 0 {
					continue
				}
				if seen++; seen > maxObjects {
					return nil, fields
				}
				next = append(next, child)
			}
		}
		level = next
	}
	return nil, fields
}

// activitiesIn reads the activities container, whichever of the two shapes it
// is: a map from activity id to activity, or a list of them.
func activitiesIn(raw json.RawMessage) []activityBlob {
	if len(raw) == 0 {
		return nil
	}
	var byID map[string]json.RawMessage
	if err := json.Unmarshal(raw, &byID); err == nil {
		ids := make([]string, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		out := make([]activityBlob, 0, len(ids))
		for _, id := range ids {
			out = append(out, activityBlob{ID: id, Raw: byID[id]})
		}
		return out
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	out := make([]activityBlob, 0, len(list))
	for i, blob := range list {
		var named struct {
			ActivityID string `json:"activityId"`
			ID         string `json:"id"`
		}
		json.Unmarshal(blob, &named)
		id := firstNonEmpty(named.ActivityID, named.ID)
		if id == "" {
			id = fmt.Sprintf("#%d", i+1)
		}
		out = append(out, activityBlob{ID: id, Raw: blob})
	}
	return out
}

// objectRef is what an activity says it writes, across the shapes DSS has used
// for it: a bare name, and a reference object naming the project, the type and
// the id.
//
// It never fails to decode. A shape this does not know costs the name of one
// target, never the reading of the activity that carries it — the same rule as
// stateName, and for the same reason: a field that turned out to be an object
// where a string was expected used to make the whole activity disappear, which
// is how a build ends up with steps that write nothing.
type objectRef struct {
	Project string
	ID      string
}

func (r *objectRef) UnmarshalJSON(b []byte) error {
	*r = objectRef{}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			r.ID = s
		}
	case '{':
		var o struct {
			ProjectKey string `json:"projectKey"`
			ID         string `json:"id"`
			Name       string `json:"name"`
			Ref        string `json:"ref"`
		}
		if json.Unmarshal(b, &o) == nil {
			r.Project, r.ID = o.ProjectKey, firstNonEmpty(o.ID, o.Name, o.Ref)
		}
	}
	return nil
}

// ref is the name this object has in the flow graph: bare in its own project,
// prefixed with the project key when it belongs to another one. That is how the
// graph keys a foreign object, and it is what makes a build that reaches into
// another project land on the right card instead of on none.
func (r objectRef) ref(projectKey string) string {
	if r.ID == "" {
		return ""
	}
	// A real instance answers a job's activities with the id already prefixed
	// by its own project — `SPIDER.rst_r_spider_t_noeuds` — while the flow
	// graph names an object of this project without one and keeps the prefix
	// for objects of another. Keeping it here produced refs that matched no
	// card at all: no duration in the inspector, and the whole durations view
	// painting nothing on a project where every job is local.
	id := r.ID
	if projectKey != "" {
		id = strings.TrimPrefix(id, projectKey+".")
	}
	if r.Project != "" && r.Project != projectKey && !strings.Contains(id, ".") {
		return r.Project + "." + id
	}
	return id
}

// jobActivity is one activity, read across the spellings DSS has used for the
// three things worth knowing: where it has got to, what it is writing, and how
// long it took.
//
// The states go through stateName for the reason the listing's do: a field DSS
// spells as a boolean in some version should cost the state of that one step,
// never the decoding of everything around it. The targets go through objectRef
// for the same reason, one shape down.
//
// The times are read from the top level of the activity, which is where the
// Python client reads them. A DSS that keeps them somewhere else shows no
// durations rather than wrong ones, and ZZProbeJob is how to find out.
type jobActivity struct {
	State         stateName `json:"state"`
	ActivityState stateName `json:"activityState"`

	TargetDataset objectRef   `json:"targetDataset"`
	Target        objectRef   `json:"target"`
	TargetRef     objectRef   `json:"targetRef"`
	Targets       []objectRef `json:"targets"`
	Def           struct {
		TargetDataset objectRef   `json:"targetDataset"`
		Target        objectRef   `json:"target"`
		Targets       []objectRef `json:"targets"`
	} `json:"def"`

	StartTime int64 `json:"startTime"`
	EndTime   int64 `json:"endTime"`

	// Where a failed step's message may be. None of these is in the published
	// reference; they are read across, as the targets are, and ZZProbeJob on a
	// failed build is what says which one a given version fills.
	FirstFailure failureText `json:"firstFailure"`
	Failure      failureText `json:"failure"`
	Error        failureText `json:"error"`
	ErrorMessage failureText `json:"errorMessage"`
}

// message is the first message any of the failure fields carries.
func (a jobActivity) message() string {
	return firstNonEmpty(string(a.FirstFailure), string(a.Failure), string(a.Error), string(a.ErrorMessage))
}

// target is the one object this step writes, by its name in the flow.
//
// An activity that writes several — a recipe with more than one output — is
// reported by the first of them rather than by all: what this answers is "where
// is the build right now", and one card lit per step is the answer to that.
func (a jobActivity) target(projectKey string) string {
	refs := []objectRef{a.TargetDataset, a.Target, a.TargetRef, a.Def.TargetDataset, a.Def.Target}
	refs = append(refs, a.Targets...)
	refs = append(refs, a.Def.Targets...)
	for _, r := range refs {
		if ref := r.ref(projectKey); ref != "" {
			return ref
		}
	}
	return ""
}

// readActivities turns the activities the instance sent into a list in a fixed
// order, so the panel that shows them does not reshuffle on every poll. The
// second return is what could not be read, said out loud.
func readActivities(raw json.RawMessage, projectKey string) ([]Activity, string) {
	blobs, fields := findActivities(raw)
	if len(blobs) == 0 {
		note := "DSS n'a pas détaillé ce build en étapes : seul son état est suivi."
		if len(fields) > 0 {
			note += " La réponse ne portait que : " + strings.Join(fields, ", ") + "."
		}
		return nil, note
	}

	out := make([]Activity, 0, len(blobs))
	for _, blob := range blobs {
		var a jobActivity
		if err := json.Unmarshal(blob.Raw, &a); err != nil {
			continue
		}
		state := strings.ToUpper(firstNonEmpty(string(a.State), string(a.ActivityState)))
		act := Activity{
			ID:     blob.ID,
			Target: a.target(projectKey),
			State:  state,
		}
		act.Done, act.Failed = finished(state)
		if act.Failed {
			act.Error = a.message()
		}
		// A step DSS skipped did not run and did not fail: it had nothing to do.
		if strings.Contains(strings.ToUpper(state), "SKIP") {
			act.Done, act.Failed = true, false
		}
		out = append(out, act)
	}

	named := 0
	for _, a := range out {
		if a.Target != "" {
			named++
		}
	}
	// Steps without a target are counted and followed all the same — but they
	// cannot be put on the flow, and a canvas that lights nothing while a build
	// runs through it would otherwise look like a build going nowhere.
	if named == 0 && len(out) > 0 {
		return out, fmt.Sprintf("DSS ne dit pas ce que les %d étapes de ce build écrivent : la progression est suivie, pas sa place sur le flow.", len(out))
	}
	return out, ""
}

// Job asks how a build is getting on.
//
// The payload is kept as raw JSON and read twice: once through a struct for the
// state, which every version spells the same way, and once by searching for the
// activities, which no two versions agree on.
func (c *Client) Job(ctx context.Context, projectKey, jobID string) (Job, error) {
	var raw json.RawMessage
	path := "/projects/" + escape(projectKey) + "/jobs/" + escape(jobID) + "/"
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return Job{}, err
	}
	var resp jobResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return Job{}, fmt.Errorf("réponse du job %s illisible: %w", jobID, err)
	}
	state := strings.ToUpper(firstNonEmpty(string(resp.BaseStatus.State), string(resp.State)))
	acts, note := readActivities(raw, projectKey)
	job := Job{
		ID:         firstNonEmpty(resp.BaseStatus.JobID, resp.ID, resp.JobID, jobID),
		State:      state,
		Activities: acts,
		Note:       note,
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
