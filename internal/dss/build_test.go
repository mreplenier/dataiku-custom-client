package dss

// Reading a job, across the shapes DSS answers with.
//
// A build of one object is its own single step and reads fine whatever the
// shape; a recursive build is the one that came back as a bar at zero with
// nothing under it, because its steps were somewhere this client did not look.

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func jobClient(t *testing.T, body string) *Client {
	t.Helper()
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/jobs/") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	return c
}

// The shape a real instance answers with: the activities nested under
// globalState, and each one naming what it writes with a reference object
// rather than a bare name.
func TestJobReadsActivitiesNestedUnderGlobalState(t *testing.T) {
	body := `{
	  "baseStatus": {"jobId":"Build_2026","state":"RUNNING"},
	  "globalState": {"activities": {
	    "compute_clients_NP": {"state":"DONE",
	      "def":{"targets":[{"projectKey":"P","type":"DATASET","id":"clients"}]}},
	    "compute_scores_NP": {"state":"RUNNING",
	      "def":{"targets":[{"projectKey":"P","type":"DATASET","id":"scores"}]}}
	  }}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "Build_2026")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if job.State != "RUNNING" || job.Done {
		t.Errorf("état = %q done=%v", job.State, job.Done)
	}
	if len(job.Activities) != 2 {
		t.Fatalf("%d étapes, attendait 2 (note: %q)", len(job.Activities), job.Note)
	}
	if job.Activities[0].Target != "clients" || !job.Activities[0].Done {
		t.Errorf("première étape = %+v", job.Activities[0])
	}
	if job.Activities[1].Target != "scores" || job.Activities[1].Done {
		t.Errorf("seconde étape = %+v", job.Activities[1])
	}
	if job.Finished != 1 || job.Total != 2 {
		t.Errorf("avancement = %d/%d", job.Finished, job.Total)
	}
	if job.Note != "" {
		t.Errorf("note = %q, attendait rien à signaler", job.Note)
	}
}

// The flat shape, which is what this client read before and must keep reading.
func TestJobStillReadsActivitiesAtTheTopLevel(t *testing.T) {
	body := `{"baseStatus":{"state":"DONE"},
	  "activities":{"a1":{"state":"DONE","targetDataset":"clients"}}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if len(job.Activities) != 1 || job.Activities[0].Target != "clients" {
		t.Fatalf("étapes = %+v", job.Activities)
	}
	if !job.Done || job.Failed {
		t.Errorf("done=%v failed=%v", job.Done, job.Failed)
	}
}

// A list instead of a map: the id comes off the activity, and the order it was
// sent in is kept.
func TestJobReadsActivitiesSentAsAList(t *testing.T) {
	body := `{"state":"RUNNING","globalState":{"activities":[
	  {"activityId":"build_a","state":"DONE","target":"a"},
	  {"activityId":"build_b","state":"WAITING","target":"b"}]}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if len(job.Activities) != 2 {
		t.Fatalf("%d étapes, attendait 2", len(job.Activities))
	}
	if job.Activities[0].ID != "build_a" || job.Activities[1].Target != "b" {
		t.Errorf("étapes = %+v", job.Activities)
	}
}

// An object built in another project is keyed in the flow the way the graph
// keys it, PROJECT.name — otherwise the step lands on no card at all.
func TestJobPrefixesAForeignTarget(t *testing.T) {
	body := `{"state":"RUNNING","activities":{"a1":{"state":"RUNNING",
	  "def":{"targets":[{"projectKey":"AUTRE","type":"DATASET","id":"clients"}]}}}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if got := job.Activities[0].Target; got != "AUTRE.clients" {
		t.Errorf("cible = %q, attendait AUTRE.clients", got)
	}
}

// What the window says when the steps are not there to be read. The empty list
// and the silence look the same on screen, so the difference is said.
func TestJobSaysWhenItFoundNoActivities(t *testing.T) {
	body := `{"baseStatus":{"jobId":"j1","state":"RUNNING"},"globalState":{"jobId":"j1"}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if len(job.Activities) != 0 {
		t.Fatalf("étapes = %+v", job.Activities)
	}
	if !strings.Contains(job.Note, "baseStatus, globalState") {
		t.Errorf("note = %q, attendait les champs que DSS a bien envoyés", job.Note)
	}
	if job.State != "RUNNING" {
		t.Errorf("état = %q : l'état doit survivre à des étapes illisibles", job.State)
	}
}

// Steps that do not say what they write are still steps: the progress is
// followed, and what cannot be put on the flow is said rather than left to look
// like a build going nowhere.
func TestJobSaysWhenActivitiesNameNoTarget(t *testing.T) {
	body := `{"state":"RUNNING","activities":{
	  "a1":{"state":"DONE"},"a2":{"state":"RUNNING"}}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if job.Finished != 1 || job.Total != 2 {
		t.Errorf("avancement = %d/%d", job.Finished, job.Total)
	}
	if !strings.Contains(job.Note, "2 étapes") {
		t.Errorf("note = %q", job.Note)
	}
}

// A field whose shape this client does not know costs that field, not the
// activity around it: the state of the step is what the panel is for.
func TestJobKeepsAnActivityWhoseTargetIsAnUnknownShape(t *testing.T) {
	body := `{"state":"RUNNING","activities":{"a1":{"state":"RUNNING","target":[1,2],
	  "targetDataset":"clients"}}}`
	job, err := jobClient(t, body).Job(context.Background(), "P", "j1")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if len(job.Activities) != 1 || job.Activities[0].Target != "clients" {
		t.Fatalf("étapes = %+v", job.Activities)
	}
}
