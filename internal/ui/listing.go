package ui

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

// The landing page's listing is read ahead of the page. The server is up
// before the window has been made, the WebView started and the modules
// evaluated; reading the default instance's projects in that time means the
// first /api/projects finds them on the way or already here, instead of
// starting a round trip that, on a real instance, takes longer than all of it.

// earlyListing is the one read made ahead. It is taken by the first request
// for its instance and never served twice: after that, the page asks when it
// wants to know, and an answer older than its question would be a guess.
type earlyListing struct {
	done chan struct{}
	at   time.Time
	body projectsResponse
	err  error
}

type listings struct {
	mu    sync.Mutex
	early map[string]*earlyListing
}

type projectsResponse struct {
	Projects any `json:"projects"`
	Me       *Me `json:"me"`
}

// Warm starts reading the default instance's projects. An instance that does
// not answer costs nothing here: the page's own request reads again and
// shows the failure where it happens.
func (s *Server) Warm() {
	client, err := s.client("")
	if err != nil {
		return
	}
	name := client.Instance().Name
	e := &earlyListing{done: make(chan struct{})}
	s.lists.mu.Lock()
	if s.lists.early == nil {
		s.lists.early = map[string]*earlyListing{}
	}
	s.lists.early[name] = e
	s.lists.mu.Unlock()
	go func() {
		defer close(e.done)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		e.body, e.err = s.readListing(ctx, client.Instance().Name)
		e.at = time.Now()
	}()
}

// takeEarly hands over the listing read ahead for name, waiting for it if it
// is still on the way. ok is false when there is none to use.
func (s *Server) takeEarly(r *http.Request, name string) (projectsResponse, bool) {
	s.lists.mu.Lock()
	e := s.lists.early[name]
	delete(s.lists.early, name)
	s.lists.mu.Unlock()
	if e == nil {
		return projectsResponse{}, false
	}
	select {
	case <-e.done:
	case <-r.Context().Done():
		return projectsResponse{}, false
	}
	if e.err != nil || time.Since(e.at) > CacheTTL {
		return projectsResponse{}, false
	}
	return e.body, true
}

// forgetEarly drops a listing read with the settings that were replaced.
func (s *Server) forgetEarly() {
	s.lists.mu.Lock()
	s.lists.early = nil
	s.lists.mu.Unlock()
}

func (s *Server) readListing(ctx context.Context, instance string) (projectsResponse, error) {
	client, err := s.client(instance)
	if err != nil {
		return projectsResponse{}, err
	}
	// Who the key acts as, read alongside the listing: the landing page greets
	// them and can narrow to their projects. A key /auth/info will not name is
	// still a key that lists projects, so a failure here only leaves it out.
	meCh := make(chan string, 1)
	go func() {
		who, err := s.whoami(ctx, client)
		if err != nil {
			log.Printf("ui: auth/info de %s indisponible: %v", client.Instance().Name, err)
		}
		meCh <- who
	}()
	projects, err := client.ListProjects(ctx)
	if err != nil {
		return projectsResponse{}, err
	}
	return projectsResponse{Projects: projects, Me: meOf(<-meCh, projects)}, nil
}
