package dss

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// listingServer counts the dataset listings asked of it, per project.
func listingServer(t *testing.T, delay time.Duration) (*Client, func(project string) int64) {
	t.Helper()
	var mu sync.Mutex
	hits := map[string]*int64{}
	count := func(p string) *int64 {
		mu.Lock()
		defer mu.Unlock()
		if hits[p] == nil {
			hits[p] = new(int64)
		}
		return hits[p]
	}
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/public/api/projects/")
		project, tail, _ := strings.Cut(rest, "/")
		if r.Method == http.MethodGet && tail == "datasets/" {
			n := atomic.AddInt64(count(project), 1)
			time.Sleep(delay)
			if project == "BROKEN" && n == 1 {
				http.Error(w, `{"message":"boom"}`, http.StatusBadRequest)
				return
			}
			w.Write([]byte(`[{"name":"clients","type":"PostgreSQL","params":{"connection":"pg"}}]`))
			return
		}
		w.Write([]byte(`{}`))
	}))
	return c, func(p string) int64 { return atomic.LoadInt64(count(p)) }
}

// The flow, the column index, a panel: all within the minute, one listing.
func TestTheDatasetListingIsReadOnceAndShared(t *testing.T) {
	c, hits := listingServer(t, 30*time.Millisecond)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.ListDatasets(ctx, "P"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := c.ProjectConnections(ctx, "P"); err != nil {
		t.Fatal(err)
	}
	if n := hits("P"); n != 1 {
		t.Errorf("%d listings read, want 1", n)
	}
}

// A creation copies a definition and strips it: what one reader does to its
// copy must not reach the next.
func TestEachReaderGetsItsOwnCopyOfTheListing(t *testing.T) {
	c, _ := listingServer(t, 0)
	ctx := context.Background()
	first, _ := c.ListDatasets(ctx, "P")
	delete(first[0], "params")
	first[0]["name"] = "changed"

	second, _ := c.ListDatasets(ctx, "P")
	if second[0]["name"] != "clients" || second[0]["params"] == nil {
		t.Errorf("second reader sees %v", second[0])
	}
}

// Whatever this client writes to a project, the next reader sees the project
// after it — and only that project pays for it.
func TestAWriteForgetsItsProjectsListing(t *testing.T) {
	c, hits := listingServer(t, 0)
	ctx := context.Background()
	c.ListDatasets(ctx, "P")
	c.ListDatasets(ctx, "Q")

	if err := c.put(ctx, "/projects/P/datasets/clients", nil, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	c.ListDatasets(ctx, "P")
	c.ListDatasets(ctx, "Q")
	if hits("P") != 2 || hits("Q") != 1 {
		t.Errorf("P read %d times, Q %d, want 2 and 1", hits("P"), hits("Q"))
	}
}

// A reload is how someone says the project changed in DSS's own interface,
// where this client saw no write.
func TestAFreshContextReadsTheListingAgain(t *testing.T) {
	c, hits := listingServer(t, 0)
	ctx := context.Background()
	c.ListDatasets(ctx, "P")
	c.ListDatasets(Fresh(ctx), "P")
	c.ListDatasets(ctx, "P")
	if n := hits("P"); n != 2 {
		t.Errorf("%d listings read, want 2", n)
	}
}

// A failure is answered to whoever was waiting on it and not kept: the next
// reader tries again.
func TestAFailedListingIsNotKept(t *testing.T) {
	c, hits := listingServer(t, 0)
	ctx := context.Background()
	if _, err := c.ListDatasets(ctx, "BROKEN"); err == nil {
		t.Fatal("want the first listing's error")
	}
	if _, err := c.ListDatasets(ctx, "BROKEN"); err != nil {
		t.Fatalf("second listing: %v", err)
	}
	if n := hits("BROKEN"); n != 2 {
		t.Errorf("%d listings read, want 2", n)
	}
}

// The reader that started the read leaving must not fail those waiting on it.
func TestAReaderLeavingDoesNotFailTheOthers(t *testing.T) {
	c, hits := listingServer(t, 50*time.Millisecond)
	first, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.ListDatasets(first, "P")
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-done; err == nil {
		t.Error("the reader that left should see its own cancellation")
	}
	if _, err := c.ListDatasets(context.Background(), "P"); err != nil {
		t.Fatalf("a reader waiting on the same read: %v", err)
	}
	if n := hits("P"); n != 1 {
		t.Errorf("%d listings read, want 1", n)
	}
}
