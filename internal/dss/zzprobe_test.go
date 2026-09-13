package dss

// Throwaway probe: finds out what a real instance actually answers, for the
// endpoints that are not in the published REST reference and whose payloads
// therefore cannot be written against with any confidence. Run it against a
// project you can read:
//
//	PROBE_PROJECT=MY_PROJECT go test ./internal/dss -run ZZProbe -v
//
// Deleted once the adapter it informs is written.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"dku/internal/config"
	"dku/internal/secret"
)

func probeClient(t *testing.T) (*Client, string) {
	t.Helper()
	project := os.Getenv("PROBE_PROJECT")
	if project == "" {
		t.Skip("no PROBE_PROJECT")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	inst, err := cfg.Instance(os.Getenv("PROBE_INSTANCE"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := secret.Open(config.Dir())
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := inst.ResolveAPIKey(store)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewWithKey(inst, key)
	if err != nil {
		t.Fatal(err)
	}
	return c, project
}

// TestZZProbe asks where a dataset's build state lives.
//
// Three places are plausible and only the instance can say: the flow graph may
// already carry it on each node, the dataset listing may carry it per dataset,
// or it may have an endpoint of its own. The probe prints one whole node and
// one whole dataset entry rather than guessing at field names, and tries the
// candidate endpoints to see which exist at all.
func TestZZProbe(t *testing.T) {
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	base := "/projects/" + escape(project)

	// 1. One entire node of the flow graph, fields and all.
	var graph struct {
		Nodes map[string]json.RawMessage `json:"nodes"`
	}
	if err := c.get(ctx, base+"/flow/graph/", nil, &graph); err != nil {
		fmt.Printf("=== flow/graph err=%v\n", err)
	} else {
		fmt.Printf("=== flow/graph: %d noeuds\n", len(graph.Nodes))
		for _, ref := range firstKeys(graph.Nodes, 2) {
			fmt.Printf("--- noeud %s\n%s\n", ref, indent(graph.Nodes[ref]))
		}
	}

	// 2. One entire entry of the dataset listing.
	var datasets []json.RawMessage
	if err := c.get(ctx, base+"/datasets/", nil, &datasets); err != nil {
		fmt.Printf("=== datasets err=%v\n", err)
	} else if len(datasets) > 0 {
		fmt.Printf("=== datasets: %d\n--- premier\n%s\n", len(datasets), indent(datasets[0]))
	}

	// 3. Candidate endpoints for the state itself. A 404 here is an answer.
	for _, path := range []string{
		base + "/flow/state/",
		base + "/flow/build-state/",
		base + "/flow/recipes-and-datasets-state/",
		base + "/jobs/",
	} {
		var raw json.RawMessage
		start := time.Now()
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %-48s err=%v %7d octets en %v\n", path, err, len(raw), time.Since(start))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 40))
		}
	}
}

// TestZZProbeJob dumps one job whole. Run it with the id of a build you have
// just started — the one thing a job payload cannot be guessed from is a job
// that is not running:
//
//	PROBE_PROJECT=MY_PROJECT PROBE_JOB=Build_xxx go test ./internal/dss -run ZZProbeJob -v
func TestZZProbeJob(t *testing.T) {
	job := os.Getenv("PROBE_JOB")
	if job == "" {
		t.Skip("no PROBE_JOB")
	}
	c, project := probeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Both spellings, because which one answers is itself the question.
	for _, path := range []string{
		"/projects/" + escape(project) + "/jobs/" + escape(job) + "/",
		"/projects/" + escape(project) + "/jobs/" + escape(job),
	} {
		var raw json.RawMessage
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %s\n    err=%v %d octets\n", path, err, len(raw))
		if err == nil && len(raw) > 0 {
			fmt.Printf("%s\n", head(indent(raw), 120))
		}
	}
}

func firstKeys(m map[string]json.RawMessage, n int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > n {
		keys = keys[:n]
	}
	return keys
}

func indent(raw json.RawMessage) string {
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return string(raw)
	}
	pretty, err := json.MarshalIndent(out, "   ", "  ")
	if err != nil {
		return string(raw)
	}
	return "   " + string(pretty)
}

func head(s string, lines int) string {
	n := 0
	for i, r := range s {
		if r != '\n' {
			continue
		}
		if n++; n == lines {
			return s[:i] + "\n   […]"
		}
	}
	return s
}
