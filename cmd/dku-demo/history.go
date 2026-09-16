package main

// A history of past builds.
//
// The durations view reads DSS's job history, and a demo whose jobs only exist
// while you watch them has none — so it would show an empty panel, which is not
// a thing to look at. This makes up a fortnight of nightly builds.
//
// Two properties matter, and neither is "realistic numbers":
//
//   The durations are **deterministic**, derived from the object's name, so the
//   same demo gives the same heat map twice and a screenshot means something.
//
//   They are **uneven in the way a real project is uneven**: a couple of steps
//   cost more than all the others put together, and they are not the ones at the
//   end. A history where everything took four seconds would show a flat flow and
//   prove nothing about a view whose whole job is to make the expensive corner
//   obvious.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// pastRuns is how many nights the history covers.
const pastRuns = 12

// baseDuration is what one object costs to build, in milliseconds, derived from
// its name. The spread is wide on purpose: a tenth of the objects land in the
// minutes, the rest in seconds.
func baseDuration(name string) int64 {
	r := newRNG("duration:" + name)
	// A long tail rather than a uniform draw: most steps are cheap, a few are
	// not, and the few are what the view exists to find.
	switch n := r.next(100); {
	case n < 6:
		return int64(120_000 + r.next(600_000)) // deux à douze minutes
	case n < 22:
		return int64(20_000 + r.next(70_000)) // vingt secondes à une minute et demie
	default:
		return int64(900 + r.next(12_000))
	}
}

// runDuration is that base with the night's own variation on it, which is what
// makes an average different from the last run.
func runDuration(name string, run int) int64 {
	base := baseDuration(name)
	r := newRNG(fmt.Sprintf("run:%s:%d", name, run))
	// ±25 %, and never zero.
	delta := int64(r.next(int(base/2 + 1)))
	d := base - base/4 + delta
	if d < 1 {
		d = 1
	}
	return d
}

// jobsJSON is the project's job listing, newest first.
func (p *project) jobsJSON(now time.Time) string {
	// The shape a real instance sends, which is not the one this demo sent at
	// first: `state` names the state, and `stableState` is a **boolean** saying
	// the job has settled. Spelling stableState as the state name here is what
	// hid, until an instance was in front of it, a client that could not decode
	// the listing at all.
	type entry struct {
		ID          string `json:"id"`
		State       string `json:"state"`
		StableState bool   `json:"stableState"`
		StartTime   int64  `json:"startTime"`
		EndTime     int64  `json:"endTime"`
		Def         struct {
			Name      string `json:"name"`
			Initiator string `json:"initiator"`
		} `json:"def"`
	}
	out := make([]entry, 0, pastRuns)
	for run := 0; run < pastRuns; run++ {
		start, end := p.runWindow(now, run)
		var e entry
		e.ID = fmt.Sprintf("history_%d", run)
		e.State, e.StableState = "DONE", true
		// One night in the middle went wrong, because a history where every
		// build succeeded would never exercise the rule that drops the failures.
		if run == 3 {
			e.State = "FAILED"
		}
		e.StartTime = start
		e.EndTime = end
		e.Def.Name = "Build nocturne"
		e.Def.Initiator = "scheduler"
		out = append(out, e)
	}
	payload, _ := json.Marshal(out)
	return string(payload)
}

// runWindow is when a given night's build ran: one a day, going back.
func (p *project) runWindow(now time.Time, run int) (start, end int64) {
	night := now.Add(-time.Duration(run) * 24 * time.Hour).
		Truncate(time.Hour).Add(-4 * time.Hour)
	var total int64
	for _, ref := range p.order {
		if len(p.nodes[ref].Predecessors) == 0 {
			continue // a source is read, not built
		}
		total += runDuration(ref, run)
	}
	start = night.UnixMilli()
	// The wall-clock span is shorter than the sum: a real build runs its
	// independent branches together, and the demo should not claim otherwise.
	return start, start + total/3
}

// historyJSON is one past job in the shape the job endpoint answers with, so the
// durations view reads it exactly as it reads a live one.
func (p *project) historyJSON(id string, now time.Time) (string, bool) {
	var run int
	if _, err := fmt.Sscanf(id, "history_%d", &run); err != nil || run < 0 || run >= pastRuns {
		return "", false
	}
	start, _ := p.runWindow(now, run)

	acts := map[string]any{}
	at := start
	for _, ref := range p.order {
		n := p.nodes[ref]
		if len(n.Predecessors) == 0 || n.Type == "RUNNABLE_RECIPE" {
			continue
		}
		d := runDuration(ref, run)
		acts[strings.ReplaceAll(ref, ".", "_")] = map[string]any{
			"targetDataset": ref,
			"state":         "DONE",
			"startTime":     at,
			"endTime":       at + d,
		}
		// Laid end to end rather than overlapped: the durations are what this
		// view reads, and faking a schedule on top of them would only make the
		// demo's own arithmetic harder to check.
		at += d
	}
	payload, _ := json.Marshal(map[string]any{
		"baseStatus": map[string]any{"jobId": id, "state": "DONE"},
		"activities": acts,
	})
	return string(payload), true
}
