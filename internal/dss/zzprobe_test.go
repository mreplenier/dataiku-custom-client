package dss

// Throwaway probe: discovers the real shape of the flow-zones payload on the dev
// instance. Deleted once the adapter is written.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"dku/internal/config"
	"dku/internal/secret"
)

func TestZZProbe(t *testing.T) {
	project := os.Getenv("PROBE_PROJECT")
	if project == "" {
		t.Skip("no PROBE_PROJECT")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	inst, err := cfg.Instance("")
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
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	type zone struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
		Items []struct {
			ObjectID   string `json:"objectId"`
			ObjectType string `json:"objectType"`
		} `json:"items"`
	}
	var zones []zone
	start := time.Now()
	err = c.get(ctx, "/projects/"+escape(project)+"/flow/zones/", nil, &zones)
	fmt.Printf("\n=== zones err=%v n=%d in %v\n", err, len(zones), time.Since(start))
	total := 0
	for _, z := range zones {
		fmt.Printf("   %-12s %-30s %-9s %d items\n", z.ID, z.Name, z.Color, len(z.Items))
		total += len(z.Items)
	}
	fmt.Printf("   total items = %d\n", total)

	// Cost of the two metadata listings, and of the graph, measured separately.
	for _, path := range []string{
		"/projects/" + escape(project) + "/flow/graph/",
		"/projects/" + escape(project) + "/recipes/",
		"/projects/" + escape(project) + "/datasets/",
	} {
		var raw json.RawMessage
		start := time.Now()
		err := c.get(ctx, path, nil, &raw)
		fmt.Printf("=== %-46s err=%v %7d octets en %v\n", path, err, len(raw), time.Since(start))
	}
}
