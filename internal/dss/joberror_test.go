package dss

// Saying why a build failed, from the step's own message or from its log.

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// failedJobClient serves one failed job and, under /log/, the given log — or a
// 500 when log is empty, the way an instance that refuses the read answers.
func failedJobClient(t *testing.T, job, log string) (*Client, *string) {
	t.Helper()
	asked := new(string)
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/log/"):
			*asked = r.URL.Query().Get("activity")
			if log == "" {
				http.Error(w, `{"message":"log indisponible"}`, http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte(log))
		case strings.Contains(r.URL.Path, "/jobs/"):
			w.Write([]byte(job))
		default:
			http.NotFound(w, r)
		}
	}))
	return c, asked
}

const failedJob = `{
  "baseStatus": {"jobId":"Build_1","state":"FAILED"},
  "globalState": {"activities": {
    "compute_a_NP": {"state":"DONE", "def":{"targets":[{"projectKey":"P","id":"a"}]}},
    "compute_b_NP": {"state":"FAILED", "def":{"targets":[{"projectKey":"P","id":"b"}]}%s}
  }}}`

// The step's own message, when the job carries one, wins over anything read
// from the log — and the log is still kept under it.
func TestAFailureIsReadFromTheStepFirst(t *testing.T) {
	body := strings.Replace(failedJob, "%s", `, "firstFailure": {"clazz":"java.sql.SQLException","message":"invalid identifier 'X'"}`, 1)
	c, asked := failedJobClient(t, body, "INFO start\n[ERROR] boom\n")
	job, err := c.Job(context.Background(), "P", "Build_1")
	if err != nil {
		t.Fatal(err)
	}
	f := c.ExplainFailure(context.Background(), "P", job)
	if f.Source != "job" || f.Message != "invalid identifier 'X'" {
		t.Errorf("échec = %+v", f)
	}
	if f.Activity != "compute_b_NP" || f.Target != "b" || *asked != "compute_b_NP" {
		t.Errorf("étape = %q → %q, log demandé pour %q", f.Activity, f.Target, *asked)
	}
	if len(f.Log) != 2 {
		t.Errorf("log = %q", f.Log)
	}
}

// Without a message in the job, the last line of the step's log that reads as
// an error is the message, said to come from the log — with the lines that
// continue it, since a database's error says what is wrong on the second one.
func TestAFailureFallsBackOnTheLog(t *testing.T) {
	body := strings.Replace(failedJob, "%s", "", 1)
	log := "[INFO] Running compute_b_NP\n[ERROR] [dku.flow] - Activity failed\ncom.dataiku.dip.exceptions.DKUSQLException: SQL compilation error\ninvalid identifier 'X'\n\tat com.dataiku.X.run(X.java:12)\n[INFO] Done\n\n"
	c, _ := failedJobClient(t, body, log)
	job, _ := c.Job(context.Background(), "P", "Build_1")
	f := c.ExplainFailure(context.Background(), "P", job)
	if f.Source != "log" || f.Message != "DKUSQLException: SQL compilation error\ninvalid identifier 'X'" {
		t.Errorf("échec = %+v", f)
	}
	if len(f.Log) != 6 || f.Log[5] != "[INFO] Done" {
		t.Errorf("log = %q", f.Log)
	}
}

// A log that cannot be read is said, never replaced by a reason made up.
func TestAnUnreadableLogIsSaid(t *testing.T) {
	c, _ := failedJobClient(t, strings.Replace(failedJob, "%s", "", 1), "")
	job, _ := c.Job(context.Background(), "P", "Build_1")
	f := c.ExplainFailure(context.Background(), "P", job)
	if f.Message != "" || !strings.Contains(f.Note, "log n'a pas pu être lu") {
		t.Errorf("échec = %+v", f)
	}
}

// A log with no line that reads as an error gives its tail and no message:
// its last line is as often "Done" as anything useful.
func TestALogWithoutAnErrorGivesNoMessage(t *testing.T) {
	tail, msg := LogTail("a\nb\nc\n", 2)
	if msg != "" || strings.Join(tail, ",") != "b,c" {
		t.Errorf("tail=%q msg=%q", tail, msg)
	}
}

// A message spelled as a plain string is read as well as one in an object.
func TestAStepMessageMayBeAString(t *testing.T) {
	c, _ := failedJobClient(t, strings.Replace(failedJob, "%s", `, "errorMessage": "Table not found"`, 1), "x")
	job, _ := c.Job(context.Background(), "P", "Build_1")
	if job.Activities[1].Error != "Table not found" {
		t.Errorf("étapes = %+v", job.Activities)
	}
}

// A running job is not explained.
func TestARunningJobHasNoFailure(t *testing.T) {
	if f := (&Client{}).ExplainFailure(context.Background(), "P", Job{Done: false}); f != nil {
		t.Errorf("échec = %+v", f)
	}
}
