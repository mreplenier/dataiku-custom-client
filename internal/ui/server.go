// Package ui serves the local application: a small JSON API over the DSS
// client, plus the embedded frontend that consumes it.
//
// Everything heavy happens on this side. The frontend receives node positions
// that are already final and only paints them, which is the whole reason a large
// flow stays interactive here when it does not in a browser-side layout engine.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/layout"
	"dku/internal/model"
	"dku/internal/secret"
)

//go:embed assets
var assetsFS embed.FS

// Server is the local application server.
type Server struct {
	// token guards the API. A local HTTP server is reachable from any page the
	// user has open in a browser; requiring a header that only our own page
	// knows blocks that, because a cross-origin request cannot set a custom
	// header without a CORS preflight, which we never approve.
	token string

	// store holds API keys and the GitLab token. It may be nil, which the
	// settings panel surfaces as "keys entered here will not be kept".
	store *secret.Store

	// mu guards cfg and clients together: the settings endpoint replaces the
	// configuration and must drop the clients built from the old one in the same
	// critical section, or a request in flight could pick up a client for an
	// instance that no longer exists.
	mu      sync.Mutex
	cfg     *config.Config
	clients map[string]*dss.Client // by instance name

	// cache holds computed layouts. Fetching a flow costs a round trip to DSS,
	// so a repeat visit to the same project should be instant.
	cacheMu sync.RWMutex
	cache   map[string]*cachedFlow
	columns map[string]*cachedColumns

	tmpl *template.Template
}

type cachedFlow struct {
	payload  *FlowResponse
	fetched  time.Time
	graphRaw *model.Graph
}

type cachedColumns struct {
	payload *ColumnsResponse
	fetched time.Time
}

// CacheTTL is how long a fetched flow is reused. A flow's shape changes when
// someone edits the project, which is minutes-to-hours work, so a short TTL
// keeps the view fresh without making navigation feel sluggish.
const CacheTTL = 60 * time.Second

// New builds a server. store may be nil, in which case secrets are read from the
// environment and the config file only.
func New(cfg *config.Config, store *secret.Store) (*Server, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generating session token: %w", err)
	}

	tmpl, err := template.ParseFS(assetsFS, "assets/index.html")
	if err != nil {
		return nil, fmt.Errorf("parsing embedded index.html: %w", err)
	}

	return &Server{
		cfg:     cfg,
		store:   store,
		token:   hex.EncodeToString(raw),
		clients: map[string]*dss.Client{},
		cache:   map[string]*cachedFlow{},
		columns: map[string]*cachedColumns{},
		tmpl:    tmpl,
	}, nil
}

// Token is the session token the frontend must present.
func (s *Server) Token() string { return s.token }

// secrets adapts the store to the interface config expects, returning a genuine
// nil interface when there is no store. Handing config a typed nil pointer would
// give it a non-nil interface holding nil, and the nil check on the far side
// would not fire.
func (s *Server) secrets() config.Secrets {
	if s.store == nil {
		return nil
	}
	return s.store
}

// client returns a cached DSS client for an instance.
func (s *Server) client(name string) (*dss.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inst, err := s.cfg.Instance(name)
	if err != nil {
		return nil, err
	}
	// Resolve by canonical name rather than by the requested one, so that "" and
	// "dev" share a client instead of building two.
	if c, ok := s.clients[inst.Name]; ok {
		return c, nil
	}
	key, _, err := inst.ResolveAPIKey(s.secrets())
	if err != nil {
		return nil, err
	}
	c, err := dss.NewWithKey(inst, key)
	if err != nil {
		return nil, err
	}
	s.clients[inst.Name] = c
	return c, nil
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", s.handleIndex)
	mux.Handle("/static/", http.StripPrefix("/static/", s.staticHandler()))

	mux.Handle("/api/instances", s.guard(http.HandlerFunc(s.handleInstances)))
	mux.Handle("/api/projects", s.guard(http.HandlerFunc(s.handleProjects)))
	mux.Handle("/api/flow", s.guard(http.HandlerFunc(s.handleFlow)))
	mux.Handle("/api/columns", s.guard(http.HandlerFunc(s.handleColumns)))
	mux.Handle("/api/settings", s.guard(http.HandlerFunc(s.handleSettings)))
	mux.Handle("/api/settings/test", s.guard(http.HandlerFunc(s.handleTestConnection)))

	return mux
}

func (s *Server) staticHandler() http.Handler {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		// Impossible unless the embed directive changed; failing loudly here is
		// better than serving a blank page.
		panic(fmt.Sprintf("ui: embedded assets missing: %v", err))
	}
	return http.FileServer(http.FS(sub))
}

// guard enforces the session token and rejects cross-origin callers.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-DKU-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			http.Error(w, "invalid or missing session token", http.StatusForbidden)
			return
		}
		// A browser sets Origin on cross-origin requests. Anything other than
		// our own origin is refused outright.
		if origin := r.Header.Get("Origin"); origin != "" {
			if !strings.HasPrefix(origin, "http://127.0.0.1:") && !strings.HasPrefix(origin, "http://localhost:") {
				http.Error(w, "cross-origin requests are not allowed", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// No caching: the token is baked into the page and must not be reused
	// across server restarts.
	w.Header().Set("Cache-Control", "no-store")

	if err := s.tmpl.Execute(w, struct{ Token string }{Token: s.token}); err != nil {
		log.Printf("ui: rendering index: %v", err)
	}
}

// writeJSON sends a JSON response, and reports encoding failures in the log
// rather than to the client, since by then the status is already written.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("ui: encoding response: %v", err)
	}
}

// errorResponse is the shape the frontend expects for a failure, so that it can
// show DSS's own message instead of a generic one.
type errorResponse struct {
	Error string `json:"error"`

	// Hint carries an actionable next step when we can infer one. A permission
	// failure in this tool almost always means a specific right to request, and
	// saying which one saves a support round trip.
	Hint string `json:"hint,omitempty"`
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	resp := errorResponse{Error: err.Error()}

	switch {
	case dss.IsForbidden(err):
		status = http.StatusForbidden
		resp.Hint = "The API key lacks permission. Reading a flow needs READ_CONF on the project."
	case dss.IsNotFound(err):
		status = http.StatusNotFound
		resp.Hint = "Check the project key: DSS keys are case-sensitive and usually uppercase."
	}
	writeJSON(w, status, resp)
}

// InstanceInfo describes one configured instance to the frontend.
type InstanceInfo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Role     string `json:"role"`
	Writable bool   `json:"writable"`
	HasKey   bool   `json:"hasKey"`

	// KeySource tells the user where a working key came from, which matters
	// when several are configured and one of them is stale.
	KeySource string `json:"keySource,omitempty"`
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.cfg
	secrets := s.secrets()
	s.mu.Unlock()

	out := make([]InstanceInfo, 0, len(cfg.Instances))
	for _, inst := range cfg.Instances {
		info := InstanceInfo{
			Name:     inst.Name,
			URL:      inst.URL,
			Role:     string(inst.Role),
			Writable: inst.Writable(),
		}
		if _, source, err := inst.ResolveAPIKey(secrets); err == nil {
			info.HasKey = true
			info.KeySource = source
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instances": out,
		"default":   cfg.DefaultInstance,
	})
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	client, err := s.client(r.URL.Query().Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	projects, err := client.ListProjects(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

// FlowNode is a laid-out node plus the metadata the renderer needs for its
// label, colour and detail panel.
type FlowNode struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"`
	SubType string  `json:"subType,omitempty"`
	Foreign string  `json:"foreign,omitempty"`
	Zone    string  `json:"zone,omitempty"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
	Layer   int     `json:"layer"`
}

// FlowResponse is the complete payload for one project's flow.
type FlowResponse struct {
	ProjectKey string        `json:"projectKey"`
	Instance   string        `json:"instance"`
	Nodes      []FlowNode    `json:"nodes"`
	Edges      []layout.Edge `json:"edges"`
	Width      float64       `json:"width"`
	Height     float64       `json:"height"`

	// Zones are the bands to paint behind the flow, absent when the project has
	// none or when DSS would not give them up.
	Zones []layout.ZoneBox `json:"zones,omitempty"`

	// Stats are surfaced in the UI: they make the tool's speed legible and
	// give an immediate sense of a flow's size.
	Stats FlowStats `json:"stats"`
}

// FlowStats reports both the flow's size and what the layout cost.
type FlowStats struct {
	NodeCount  int    `json:"nodeCount"`
	EdgeCount  int    `json:"edgeCount"`
	LayerCount int    `json:"layerCount"`
	Crossings  int    `json:"crossings"`
	ZoneCount  int    `json:"zoneCount"`
	FetchMS    int64  `json:"fetchMs"`
	LayoutMS   int64  `json:"layoutMs"`
	Cached     bool   `json:"cached"`
	FetchedAt  string `json:"fetchedAt"`
}

func (s *Server) handleFlow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectKey := strings.TrimSpace(q.Get("project"))
	if projectKey == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "missing project parameter"})
		return
	}
	instanceName := q.Get("instance")
	client, err := s.client(instanceName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	instanceName = client.Instance().Name

	cacheKey := instanceName + "/" + projectKey
	if q.Get("refresh") != "1" {
		if hit := s.cached(cacheKey); hit != nil {
			resp := *hit.payload
			resp.Stats.Cached = true
			writeJSON(w, http.StatusOK, &resp)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	fetchStart := time.Now()

	// The zones are fetched alongside the graph rather than after it: they are a
	// second round trip to the same instance, and paying for it serially would
	// show up directly in the number this page puts on screen.
	type zoneFetch struct {
		zones []model.Zone
		byRef map[string]string
		err   error
	}
	zoneCh := make(chan zoneFetch, 1)
	go func() {
		zones, byRef, err := client.FlowZones(ctx, projectKey)
		zoneCh <- zoneFetch{zones, byRef, err}
	}()

	graph, err := client.FlowGraph(ctx, projectKey)
	if err != nil {
		writeError(w, err)
		return
	}
	// Zones are decoration: a flow without them is complete and correct, so a
	// failure here is logged and the graph is served anyway. The endpoint is
	// undocumented and has moved between DSS versions, which makes this the
	// difference between a plainer flow and no flow at all.
	if z := <-zoneCh; z.err != nil {
		log.Printf("ui: zones de %s/%s indisponibles: %v", instanceName, projectKey, z.err)
	} else {
		graph.AttachZones(z.zones, z.byRef)
	}
	fetchMS := time.Since(fetchStart).Milliseconds()

	resp := buildFlowResponse(graph, instanceName, fetchMS)

	s.cacheMu.Lock()
	s.cache[cacheKey] = &cachedFlow{payload: resp, fetched: time.Now(), graphRaw: graph}
	s.cacheMu.Unlock()

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) cached(key string) *cachedFlow {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	hit, ok := s.cache[key]
	if !ok || time.Since(hit.fetched) > CacheTTL {
		return nil
	}
	return hit
}

// buildFlowResponse runs the layout and merges it with node metadata.
func buildFlowResponse(graph *model.Graph, instance string, fetchMS int64) *FlowResponse {
	layoutStart := time.Now()
	res := layout.Compute(graph, layout.Options{})
	layoutMS := time.Since(layoutStart).Milliseconds()

	nodes := make([]FlowNode, 0, len(res.Nodes))
	layers := 0
	for _, ln := range res.Nodes {
		meta, _ := graph.Node(ln.ID)
		name := meta.Name
		if name == "" {
			name = ln.ID
		}
		nodes = append(nodes, FlowNode{
			ID:      ln.ID,
			Name:    name,
			Kind:    meta.Kind.String(),
			SubType: meta.SubType,
			Foreign: meta.ForeignProject,
			Zone:    meta.Zone,
			X:       ln.X,
			Y:       ln.Y,
			W:       ln.W,
			H:       ln.H,
			Layer:   ln.Layer,
		})
		if ln.Layer+1 > layers {
			layers = ln.Layer + 1
		}
	}

	return &FlowResponse{
		ProjectKey: graph.ProjectKey,
		Instance:   instance,
		Nodes:      nodes,
		Edges:      res.Edges,
		Width:      res.Width,
		Height:     res.Height,
		Zones:      res.Zones,
		Stats: FlowStats{
			NodeCount:  len(res.Nodes),
			EdgeCount:  len(res.Edges),
			LayerCount: layers,
			Crossings:  res.Crossings,
			ZoneCount:  len(res.Zones),
			FetchMS:    fetchMS,
			LayoutMS:   layoutMS,
			FetchedAt:  time.Now().Format(time.RFC3339),
		},
	}
}

// ColumnsResponse is a project's dataset schemas, which is what a column search
// runs against.
type ColumnsResponse struct {
	ProjectKey string              `json:"projectKey"`
	Instance   string              `json:"instance"`
	Datasets   []dss.DatasetSchema `json:"datasets"`

	// Counts are what the UI reports back to the user after a load; computing
	// them here keeps the frontend from walking the whole index to say how big
	// it is.
	DatasetCount int   `json:"datasetCount"`
	ColumnCount  int   `json:"columnCount"`
	FetchMS      int64 `json:"fetchMs"`
	Cached       bool  `json:"cached"`
}

// handleColumns serves the project's column index.
//
// It is a separate endpoint from the flow, and deliberately not folded into it:
// the schemas are a second, heavier request that most visits never need, and
// paying for it on every flow open would tax the common case to serve the rare
// one. The frontend asks for it the first time a column search or a dataset's
// column list needs it.
func (s *Server) handleColumns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectKey := strings.TrimSpace(q.Get("project"))
	if projectKey == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "missing project parameter"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	instanceName := client.Instance().Name

	cacheKey := instanceName + "/" + projectKey
	if q.Get("refresh") != "1" {
		if hit := s.cachedColumns(cacheKey); hit != nil {
			resp := *hit.payload
			resp.Cached = true
			writeJSON(w, http.StatusOK, &resp)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	start := time.Now()
	schemas, err := client.Schemas(ctx, projectKey)
	if err != nil {
		writeError(w, err)
		return
	}

	columns := 0
	for _, d := range schemas {
		columns += len(d.Columns)
	}
	resp := &ColumnsResponse{
		ProjectKey:   projectKey,
		Instance:     instanceName,
		Datasets:     schemas,
		DatasetCount: len(schemas),
		ColumnCount:  columns,
		FetchMS:      time.Since(start).Milliseconds(),
	}

	s.cacheMu.Lock()
	s.columns[cacheKey] = &cachedColumns{payload: resp, fetched: time.Now()}
	s.cacheMu.Unlock()

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) cachedColumns(key string) *cachedColumns {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	hit, ok := s.columns[key]
	if !ok || time.Since(hit.fetched) > CacheTTL {
		return nil
	}
	return hit
}

// Listen binds a loopback listener. Binding to 127.0.0.1 rather than to all
// interfaces keeps the API off the network entirely; port 0 lets the OS pick a
// free port so two instances of the tool can run side by side.
func Listen(port int) (net.Listener, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listening on %s: %w", addr, err)
	}
	return ln, nil
}

// Serve runs the HTTP server until the context is cancelled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
