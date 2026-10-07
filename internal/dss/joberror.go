package dss

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// Failure is why a build failed, read from what the instance said about it.
//
// Two sources, in this order, and the answer says which one it came from: the
// message DSS attached to the failed step, when the job payload carries one,
// and otherwise the end of that step's log. The log is the published way to
// read a job's output, so it is the source that works on every version; the
// step's own message is shorter and better, when there is one.
type Failure struct {
	// Activity and Target name the step that failed: its id, and what it was
	// writing. Empty when no step is marked failed — the job then failed as a
	// whole, and the log read is the job's.
	Activity string `json:"activity,omitempty"`
	Target   string `json:"target,omitempty"`

	// Message is the error itself: the step's own message, or the last line of
	// its log that reads as an error. Source says which, and the panel says it
	// too, because "the last line that looks like an error" is a reading and
	// not something DSS said.
	Message string `json:"message,omitempty"`
	Source  string `json:"source,omitempty"` // "job" or "log"

	// Log is the end of the step's log, as it was written. Kept even when a
	// message was found in it: an error line is rarely the whole story, and
	// the lines before it are usually the rest.
	Log []string `json:"log,omitempty"`

	// Note says what could not be read, when the log could not.
	Note string `json:"note,omitempty"`
}

// failureText reads a failure message whichever way it is spelled: a plain
// string, or an object carrying it under one of the names DSS uses for a
// message. Anything else reads as no message, never as an error — the field is
// a bonus, and the job it sits in must decode regardless.
type failureText string

func (f *failureText) UnmarshalJSON(b []byte) error {
	*f = ""
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			*f = failureText(strings.TrimSpace(s))
		}
	case '{':
		var o struct {
			Message         string `json:"message"`
			DetailedMessage string `json:"detailedMessage"`
			Title           string `json:"title"`
			Clazz           string `json:"clazz"`
		}
		if json.Unmarshal(b, &o) == nil {
			msg := strings.TrimSpace(firstNonEmpty(o.DetailedMessage, o.Message, o.Title))
			// The exception class says what kind of error it was, and on its
			// own it is still more than nothing.
			if msg == "" {
				msg = strings.TrimSpace(o.Clazz)
			}
			*f = failureText(msg)
		}
	}
	return nil
}

// logTailLines is how much of a log is kept. Enough for a stack trace's head
// and the lines that led to it; a whole log is the job page's business.
const logTailLines = 40

// ExplainFailure says why a failed job failed. It never fails itself: what it
// could not read goes in the answer's Note, next to whatever it could.
func (c *Client) ExplainFailure(ctx context.Context, projectKey string, job Job) *Failure {
	if !job.Failed {
		return nil
	}
	f := &Failure{}
	for _, a := range job.Activities {
		if a.Failed {
			f.Activity, f.Target, f.Message = a.ID, a.Target, a.Error
			break
		}
	}
	if f.Message != "" {
		f.Source = "job"
	}

	log, err := c.JobLog(ctx, projectKey, job.ID, f.Activity)
	if err != nil {
		if f.Message == "" {
			f.Note = "DSS n'a pas dit pourquoi ce build a échoué, et son log n'a pas pu être lu : " + err.Error()
		}
		return f
	}
	tail, errLine := LogTail(log, logTailLines)
	f.Log = tail
	if f.Message == "" && errLine != "" {
		f.Message, f.Source = shortClass(errLine), "log"
	}
	if f.Message == "" && len(tail) == 0 {
		f.Note = "DSS n'a pas dit pourquoi ce build a échoué, et son log est vide."
	}
	return f
}

// JobLog reads a job's log: one activity's when one is named, the whole job's
// otherwise. It is plain text, not JSON.
func (c *Client) JobLog(ctx context.Context, projectKey, jobID, activity string) (string, error) {
	var q url.Values
	if activity != "" {
		q = url.Values{"activity": {activity}}
	}
	var raw []byte
	path := "/projects/" + escape(projectKey) + "/jobs/" + escape(jobID) + "/log/"
	if err := c.get(ctx, path, q, &raw); err != nil {
		return "", err
	}
	return string(raw), nil
}

// LogTail is the end of a log, and the last of its lines that reads as an
// error.
//
// "Reads as an error" is a marker match and not an understanding of the log:
// a level tag, an exception, a "Caused by". It is the line someone would scroll
// to, and it is labelled as a reading wherever it is shown. A log with no such
// line gives no message rather than its last line, which is as often a
// "Finished" as anything useful.
func LogTail(log string, n int) (tail []string, errLine string) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil, ""
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if looksLikeError(lines[i]) {
			errLine = strings.TrimSpace(lines[i]) + continuation(lines[i+1:])
			break
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, errLine
}

// continuation is the rest of an error message that runs over several lines,
// as a database's does: "SQL compilation error: error line 4" and, on the next
// line, the "invalid identifier" that is the actual answer. It stops at the
// next log entry, at the stack trace, and after a few lines in any case.
func continuation(after []string) string {
	var b strings.Builder
	for i, l := range after {
		t := strings.TrimSpace(l)
		if i == 3 || t == "" || strings.HasPrefix(t, "[") || strings.HasPrefix(t, "at ") || looksLikeError(l) {
			break
		}
		b.WriteString("\n" + t)
	}
	return b.String()
}

// javaClass is an exception named with its package, at the start of a line.
var javaClass = regexp.MustCompile(`^(?:[a-z_][a-z0-9_]*\.)+([A-Z][A-Za-z0-9_$]*(?:Exception|Error)):`)

// shortClass drops the package from an exception that opens a message:
// "com.dataiku.dip.exceptions.DKUSQLException: …" is "DKUSQLException: …"
// with thirty characters of nothing in front, in a panel 286 px wide. The log
// under the message keeps the whole name.
func shortClass(msg string) string {
	return javaClass.ReplaceAllString(msg, "$1:")
}

func looksLikeError(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "at ") {
		return false
	}
	for _, m := range []string{"[ERROR]", " ERROR ", "Exception:", "Error:", "Caused by:"} {
		if strings.Contains(t, m) {
			return true
		}
	}
	return false
}
