package dss

// What DSS has last computed about a dataset.
//
// This is the answer to "when was it built, how long did it take, how many rows
// are in it" — and it comes from DSS itself, per object, rather than being
// reconstructed from the job history. The difference matters: the job history
// covers the last twenty builds of a project, which on a real one is thirty-two
// objects out of five hundred and sixty-six. The metrics cover every dataset
// that has ever been built.
//
// The endpoint takes the partition as its last segment, and `NP` is what a
// non-partitioned dataset is called — which is the whole reason the first four
// spellings tried against a real instance answered 404.
//
// Everything here is read defensively. The metric ids are stable enough to key
// on (`reporting:BUILD_DURATION` has the same spelling across the versions seen)
// but the payload around them is not documented, the values arrive as strings,
// and a metric that exists with no value is a real shape — a dataset whose row
// count has never been computed. So an absent value is absent, never zero.

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// DatasetMetrics is the handful of last-computed values worth putting on screen.
type DatasetMetrics struct {
	// BuiltAt is when the last build of this dataset started, in milliseconds
	// since the epoch, and zero when DSS has no such metric.
	BuiltAt int64 `json:"builtAt,omitempty"`

	// BuildMS is how long that build took. Cross-checked against the job
	// history on a real instance: the two agree to the millisecond.
	BuildMS int64 `json:"buildMs,omitempty"`

	// Built is "ok" or "failed", from reporting:BUILD_SUCCESS, and empty when
	// the instance did not say. It is about the *last build*, not about whether
	// the data is still current — nothing here can say that, and a label
	// claiming "à jour" from this would be inventing one.
	Built string `json:"built,omitempty"`

	// Warnings is how many the last build raised. Present tells the difference
	// between "none" and "not measured".
	Warnings        int64 `json:"warnings,omitempty"`
	WarningsPresent bool  `json:"warningsPresent"`

	Records        int64 `json:"records,omitempty"`
	RecordsPresent bool  `json:"recordsPresent"`

	// Note says why there is nothing, rather than leaving an empty struct to be
	// read as "this dataset has never been built".
	Note string `json:"note,omitempty"`

	// Unreadable says the request itself failed, which Note alone does not
	// tell from a dataset that was simply never built.
	Unreadable bool `json:"-"`
}

// Empty reports whether nothing at all was read.
func (m *DatasetMetrics) Empty() bool {
	return m == nil || (m.BuiltAt == 0 && m.BuildMS == 0 && m.Built == "" &&
		!m.WarningsPresent && !m.RecordsPresent)
}

// metricsResponse is the shape the endpoint answers with, kept to the fields
// that are read.
type metricsResponse struct {
	Metrics []struct {
		Meta struct {
			Name string `json:"name"`
		} `json:"meta"`
		Metric struct {
			ID string `json:"id"`
		} `json:"metric"`
		LastValues []struct {
			Value    string `json:"value"`
			Computed int64  `json:"computed"`
		} `json:"lastValues"`
	} `json:"metrics"`
}

// DatasetMetrics reads the last computed values for one dataset.
//
// A failure costs the metrics and nothing else: the panel that asks for them
// already has the definition, and an object whose metrics cannot be read is
// still an object worth showing.
func (c *Client) DatasetMetrics(ctx context.Context, projectKey, name string) *DatasetMetrics {
	var resp metricsResponse
	path := "/projects/" + escape(projectKey) + "/datasets/" + escape(name) + "/metrics/last/NP"
	if err := c.get(ctx, path, nil, &resp); err != nil {
		return &DatasetMetrics{Note: "métriques illisibles : " + err.Error(), Unreadable: true}
	}
	out := &DatasetMetrics{}
	for _, m := range resp.Metrics {
		if len(m.LastValues) == 0 {
			continue
		}
		v := strings.TrimSpace(m.LastValues[0].Value)
		if v == "" {
			continue
		}
		switch m.Metric.ID {
		case "reporting:BUILD_START_DATE":
			out.BuiltAt = parseMetricTime(v, m.LastValues[0].Computed)
		case "reporting:BUILD_DURATION":
			out.BuildMS, _ = strconv.ParseInt(v, 10, 64)
		case "reporting:BUILD_SUCCESS":
			if v == "true" {
				out.Built = "ok"
			} else {
				out.Built = "failed"
			}
		case "reporting:WARNING_COUNT":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				out.Warnings, out.WarningsPresent = n, true
			}
		case "records:COUNT_RECORDS":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				out.Records, out.RecordsPresent = n, true
			}
		}
	}
	if out.Empty() {
		out.Note = "aucune métrique de build : cet objet n'a jamais été construit depuis cette instance, ou ses métriques ne sont pas calculées."
	}
	return out
}

// parseMetricTime reads the build date, which arrives as an ISO instant rather
// than as the epoch milliseconds every other date in this API uses.
//
// The fallback is the moment the metric was computed, which for a build metric
// is the build itself: a date that is a few milliseconds off is worth far more
// than no date at all, and the two have agreed everywhere they were compared.
func parseMetricTime(v string, computed int64) int64 {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UnixMilli()
	}
	return computed
}
