package dss

// One dataset listing per project, shared by everything that reads it.
//
// The listing carries every dataset's definition whole, schemas included, which
// makes it the heaviest read of a project — and the flow, the column index, a
// dataset's settings, a column trail, a removal plan, a draft and a comparison
// all want it. Read separately, opening a project and then a panel or two paid
// for it three or four times within a minute.
//
// Three rules keep the shared copy honest:
//
//   - It is kept as the bytes DSS sent and decoded again for each reader. The
//     definitions are maps, and a creation copies one and strips it; a decoded
//     copy handed to two readers would let one's edits show up in the other's.
//   - Any write this client makes to a project forgets that project's listing,
//     before the write is even answered. A write can change a definition, add
//     a dataset or remove one, and the next reader must see it.
//   - A write made elsewhere — in DSS's own interface — is only seen once the
//     copy ages out, or when a reader asks for a fresh one: reloading the flow
//     does, through Fresh.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ListingTTL is how long a project's dataset listing is reused. The flow on
// screen is cached as long, and a listing older than the flow drawn from it
// would be answering about a project the user is no longer looking at.
const ListingTTL = 60 * time.Second

type listing struct {
	done chan struct{}
	raw  json.RawMessage
	err  error
	at   time.Time // when the read finished; zero while it runs
}

type listings struct {
	mu     sync.Mutex
	byProj map[string]*listing
}

type freshKey struct{}

// Fresh marks a context whose dataset listings must be read again rather than
// reused: an explicit reload is how someone says the project has changed
// behind this client's back.
func Fresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshKey{}, true)
}

func isFresh(ctx context.Context) bool {
	f, _ := ctx.Value(freshKey{}).(bool)
	return f
}

// ListDatasets returns every dataset definition of a project, as DSS lists
// them. The listing is shared: a recent one is decoded again rather than read
// again, and a reader arriving while it is being read waits for that read.
func (c *Client) ListDatasets(ctx context.Context, projectKey string) ([]map[string]any, error) {
	raw, err := c.datasetListing(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) datasetListing(ctx context.Context, projectKey string) (json.RawMessage, error) {
	c.listings.mu.Lock()
	l := c.listings.byProj[projectKey]
	if isFresh(ctx) {
		// An explicit reload says the project changed behind this client's
		// back, and that goes for the recipes a trail kept as much as for this.
		c.recipes.forget(projectKey)
	}
	stale := l == nil || isFresh(ctx) ||
		(!l.at.IsZero() && (l.err != nil || time.Since(l.at) > ListingTTL))
	if stale {
		l = &listing{done: make(chan struct{})}
		if c.listings.byProj == nil {
			c.listings.byProj = map[string]*listing{}
		}
		c.listings.byProj[projectKey] = l
		// Not the caller's context: others may be waiting on this read, and
		// the first of them going away must not fail the rest. Its lane is
		// kept, so a prefetch's listing is still a prefetch.
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		go func() {
			defer cancel()
			var raw json.RawMessage
			err := c.get(readCtx, "/projects/"+escape(projectKey)+"/datasets/", nil, &raw)
			c.listings.mu.Lock()
			l.raw, l.err, l.at = raw, err, time.Now()
			c.listings.mu.Unlock()
			close(l.done)
		}()
	}
	c.listings.mu.Unlock()

	select {
	case <-l.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return l.raw, l.err
}

// forgetListing drops the listing of the project a write is aimed at. A read
// still running is dropped too: it may have been answered before the write
// landed, and the next reader starts its own.
func (c *Client) forgetListing(method, path string) {
	if method == http.MethodGet || method == http.MethodHead {
		return
	}
	rest, ok := strings.CutPrefix(path, "/projects/")
	if !ok {
		return
	}
	key, _, _ := strings.Cut(rest, "/")
	if key == "" {
		return
	}
	if k, err := url.PathUnescape(key); err == nil {
		key = k
	}
	c.listings.mu.Lock()
	delete(c.listings.byProj, key)
	c.listings.mu.Unlock()
	c.recipes.forget(key)
}
