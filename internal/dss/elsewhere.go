package dss

import (
	"context"
	"sort"
	"sync"
)

// The first dataset of a project has nothing in its project to copy. The
// instance's other projects do: a dataset that works on a connection is a
// definition that works on that connection, whichever project holds it. So
// the copy rule holds for the first dataset too — it is looked for one level
// up rather than invented.

// elsewhereLimit bounds how many other projects are read: one listing each,
// run together. Enough to meet the connections a team actually uses; not a
// sweep of an instance of five hundred projects for one dataset.
const elsewhereLimit = 30

// elsewhereDef is a dataset definition read in another project.
type elsewhereDef struct {
	project string
	def     map[string]any
}

// datasetsElsewhere reads the dataset listings of other projects of the
// instance. A project that cannot be read is skipped: this is a search for an
// example, and one fewer example is not an error.
func (c *Client) datasetsElsewhere(ctx context.Context, projectKey string) []elsewhereDef {
	projects, err := c.ListProjects(ctx)
	if err != nil {
		return nil
	}
	var keys []string
	for _, p := range projects {
		if p.Key != projectKey {
			keys = append(keys, p.Key)
		}
		if len(keys) == elsewhereLimit {
			break
		}
	}
	results := make([][]elsewhereDef, len(keys))
	var wg sync.WaitGroup
	for i, key := range keys {
		wg.Add(1)
		go func(i int, key string) {
			defer wg.Done()
			defs, err := c.ListDatasets(ctx, key)
			if err != nil {
				return
			}
			for _, d := range defs {
				results[i] = append(results[i], elsewhereDef{project: key, def: d})
			}
		}(i, key)
	}
	wg.Wait()
	var out []elsewhereDef
	for _, r := range results {
		out = append(out, r...)
	}
	return out
}

// templateElsewhere is templateFor across the instance: a dataset on the
// connection, in any other project.
func (c *Client) templateElsewhere(ctx context.Context, projectKey, connection string) map[string]any {
	if connection == "" {
		return nil
	}
	for _, e := range c.datasetsElsewhere(ctx, projectKey) {
		params, _ := e.def["params"].(map[string]any)
		if firstString(params, "connection") == connection {
			return cleanTemplate(e.def)
		}
	}
	return nil
}

// filterConnection keeps the definitions on one connection.
func filterConnection(defs []elsewhereDef, connection string) []elsewhereDef {
	var out []elsewhereDef
	for _, e := range defs {
		params, _ := e.def["params"].(map[string]any)
		if firstString(params, "connection") == connection {
			out = append(out, e)
		}
	}
	return out
}

// homeElsewhere picks the address a project's first dataset is modelled on:
// a source on the connection the instance's other projects read from most,
// and the connections seen, most used first.
func homeElsewhere(defs []elsewhereDef) (*DatasetSettings, string, []string) {
	known := map[string]*DatasetSettings{}
	from := map[string]string{}
	var order []string
	count := map[string]int{}
	for _, e := range defs {
		name := firstString(e.def, "name")
		if name == "" {
			continue
		}
		key := e.project + "." + name
		s := readDatasetSettings(name, e.def)
		known[key] = s
		from[key] = e.project
		order = append(order, key)
		if conn := fieldValue(s.Storage, "connection"); conn != "" {
			count[conn]++
		}
	}
	conns := make([]string, 0, len(count))
	for c := range count {
		conns = append(conns, c)
	}
	sort.Slice(conns, func(i, j int) bool {
		if count[conns[i]] != count[conns[j]] {
			return count[conns[i]] > count[conns[j]]
		}
		return conns[i] < conns[j]
	})
	home := sourceHome(known, order)
	if home == nil {
		return nil, "", conns
	}
	for key, s := range known {
		if s == home {
			return home, from[key], conns
		}
	}
	return home, "", conns
}
