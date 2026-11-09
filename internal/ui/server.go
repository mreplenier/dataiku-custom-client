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
	"strconv"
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
	details map[string]*detailsJob

	// sqlRefused remembers the connections whose query API refused the key,
	// by instance and connection: a right that is missing now is missing on
	// the next read too, and asking again would add a round trip to every
	// filtered read before it falls back to DSS anyway.
	sqlRefused sync.Map

	// search holds one code index per instance. Separate from cache because it
	// is filled in the background and outlives the request that started it.
	search *searchStore

	// vars keeps each project's variables for the recipe editor's lookups.
	vars varCache

	// who is whom each instance's API key acts as.
	who whoamis

	// hist keeps each project's object histories, by the commit read at.
	hist histories
	// histDir is where they are kept between sessions; see historystore.go.
	histDir string

	// prefs is the interface state kept between sessions; see prefs.go.
	prefs prefs

	// presence is the pages holding the session open; see presence.go.
	presence presence

	// lists is the project listing read before the page asked; see listing.go.
	lists listings

	// exportDir is where documentation is written, opener how a written file
	// is shown, and exported the paths an export of this session wrote — the
	// only ones the open endpoint hands to the desktop. See docexport.go.
	exportDir string
	opener    func(path string) error
	exported  sync.Map

	tmpl *template.Template

	// modules is every ES module the page imports, announced in its head. The
	// browser otherwise finds them one level of imports at a time — app.js,
	// then what app.js imports, then what those import — and the page cannot
	// run until the deepest one has arrived.
	modules []string
}

type cachedFlow struct {
	payload  *FlowResponse
	fetched  time.Time
	graphRaw *model.Graph

	// scale is the font calibration the payload was laid out with. The graph is
	// independent of it, so a window with different metrics re-runs the layout
	// on the graph already in hand rather than reading the project again.
	scale float64
	// lanes is the lane names the layout was run with, written out: a rename
	// changes the lanes' widths, so it is a second reason to lay out again.
	lanes string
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

	modules, err := fs.Glob(assetsFS, "assets/*.js")
	if err != nil {
		return nil, fmt.Errorf("listing embedded modules: %w", err)
	}
	for i, m := range modules {
		modules[i] = strings.TrimPrefix(m, "assets/")
	}

	return &Server{
		modules: modules,
		cfg:     cfg,
		store:   store,
		token:   hex.EncodeToString(raw),
		clients: map[string]*dss.Client{},
		cache:   map[string]*cachedFlow{},
		columns: map[string]*cachedColumns{},
		details: map[string]*detailsJob{},
		search:  newSearchStore(),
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
	if route := s.snowflakeRoute(s.cfg.Snowflake); route != nil {
		c.SetDirect(route)
	}
	s.clients[inst.Name] = c
	return c, nil
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", s.handleIndex)
	mux.Handle("/static/", http.StripPrefix("/static/", s.staticHandler()))
	mux.HandleFunc("/api/session", s.handleSession)

	mux.Handle("/api/instances", s.guard(http.HandlerFunc(s.handleInstances)))
	mux.Handle("/api/projects", s.guard(http.HandlerFunc(s.handleProjects)))
	mux.Handle("/api/flow", s.guard(http.HandlerFunc(s.handleFlow)))
	mux.Handle("/api/flow/details", s.guard(http.HandlerFunc(s.handleFlowDetails)))
	mux.Handle("/api/flow/loading", s.guard(http.HandlerFunc(s.handleFlowLoading)))
	mux.Handle("/api/search/code", s.guard(http.HandlerFunc(s.handleCodeSearch)))
	mux.Handle("/api/scenarios", s.guard(http.HandlerFunc(s.handleScenarios)))
	mux.Handle("/api/scenario", s.guard(http.HandlerFunc(s.handleScenario)))
	mux.Handle("/api/scenario/run", s.guard(http.HandlerFunc(s.handleScenarioRun)))
	mux.Handle("/api/scenario/create", s.guard(http.HandlerFunc(s.handleScenarioCreate)))
	mux.Handle("/api/columns", s.guard(http.HandlerFunc(s.handleColumns)))
	mux.Handle("/api/recipe", s.guard(http.HandlerFunc(s.handleRecipe)))
	mux.Handle("/api/recipe/schema", s.guard(http.HandlerFunc(s.handleRecipeSchema)))
	mux.Handle("/api/dataset", s.guard(http.HandlerFunc(s.handleDataset)))
	mux.Handle("/api/dataset/data", s.guard(http.HandlerFunc(s.handleDatasetData)))
	mux.Handle("/api/dataset/count", s.guard(http.HandlerFunc(s.handleDatasetCount)))
	mux.Handle("/api/diff/data", s.guard(http.HandlerFunc(s.handleDataDiff)))
	mux.Handle("/api/recipe/run", s.guard(http.HandlerFunc(s.handleRecipeRun)))
	mux.Handle("/api/console", s.guard(http.HandlerFunc(s.handleConsole)))
	mux.Handle("/api/console/run", s.guard(http.HandlerFunc(s.handleConsoleRun)))
	mux.Handle("/api/console/table", s.guard(http.HandlerFunc(s.handleConsoleTable)))
	mux.Handle("/api/recipe/inputs", s.guard(http.HandlerFunc(s.handleRecipeInputs)))
	mux.Handle("/api/recipe/format", s.guard(http.HandlerFunc(s.handleFormat)))
	mux.Handle("/api/sql/lint", s.guard(http.HandlerFunc(s.handleLint)))
	mux.Handle("/api/recipe/scope", s.guard(http.HandlerFunc(s.handleScope)))
	mux.Handle("/api/dataset/schema", s.guard(http.HandlerFunc(s.handleDatasetSchema)))
	mux.Handle("/api/dataset/rename", s.guard(http.HandlerFunc(s.handleDatasetRename)))
	mux.Handle("/api/recipe/rename", s.guard(http.HandlerFunc(s.handleRecipeRename)))
	mux.Handle("/api/recipe/settings", s.guard(http.HandlerFunc(s.handleRecipeSettings)))
	mux.Handle("/api/create", s.guard(http.HandlerFunc(s.handleCreate)))
	mux.Handle("/api/create/draft", s.guard(http.HandlerFunc(s.handleDraft)))
	mux.Handle("/api/delete", s.guard(http.HandlerFunc(s.handleRemove)))
	mux.Handle("/api/delete/plan", s.guard(http.HandlerFunc(s.handleRemovalPlan)))
	mux.Handle("/api/storage", s.guard(http.HandlerFunc(s.handleStorage)))
	mux.Handle("/api/storage/plan", s.guard(http.HandlerFunc(s.handleStoragePlan)))
	mux.Handle("/api/zone/move", s.guard(http.HandlerFunc(s.handleZoneMove)))
	mux.Handle("/api/zone/plan", s.guard(http.HandlerFunc(s.handleZonePlan)))
	mux.Handle("/api/zone", s.guard(http.HandlerFunc(s.handleZone)))
	mux.Handle("/api/diff", s.guard(http.HandlerFunc(s.handleDiff)))
	mux.Handle("/api/diff/recipe", s.guard(http.HandlerFunc(s.handleRecipeDiff)))
	mux.Handle("/api/diff/dataset", s.guard(http.HandlerFunc(s.handleDatasetDiff)))
	mux.Handle("/api/diff/scenario", s.guard(http.HandlerFunc(s.handleScenarioDiff)))
	mux.Handle("/api/timing", s.guard(http.HandlerFunc(s.handleTiming)))
	mux.Handle("/api/column-lineage", s.guard(http.HandlerFunc(s.handleColumnLineage)))
	mux.Handle("/api/subflow", s.guard(http.HandlerFunc(s.handleSubflow)))
	mux.Handle("/api/build", s.guard(http.HandlerFunc(s.handleBuild)))
	mux.Handle("/api/job", s.guard(http.HandlerFunc(s.handleJob)))
	mux.Handle("/api/flow/stale", s.guard(http.HandlerFunc(s.handleFlowStale)))
	mux.Handle("/api/history", s.guard(http.HandlerFunc(s.handleHistory)))
	mux.Handle("/api/history/diff", s.guard(http.HandlerFunc(s.handleHistoryDiff)))
	mux.Handle("/api/history/restore", s.guard(http.HandlerFunc(s.handleHistoryRestore)))
	mux.Handle("/api/changes", s.guard(http.HandlerFunc(s.handleChanges)))
	mux.Handle("/api/variables", s.guard(http.HandlerFunc(s.handleVariables)))
	mux.Handle("/api/prefs", s.guard(http.HandlerFunc(s.handlePrefs)))
	mux.Handle("/api/tour", s.guard(http.HandlerFunc(s.handleTour)))
	mux.Handle("/api/doc/export", s.guard(http.HandlerFunc(s.handleDocExport)))
	mux.Handle("/api/doc/open", s.guard(http.HandlerFunc(s.handleDocOpen)))
	mux.Handle("/api/settings", s.guard(http.HandlerFunc(s.handleSettings)))
	mux.Handle("/api/settings/test", s.guard(http.HandlerFunc(s.handleTestConnection)))
	mux.Handle("/api/settings/snowflake-test", s.guard(http.HandlerFunc(s.handleSnowflakeTest)))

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

	// The theme to open in is stamped on <html> with the page, so the inline
	// script can apply it before the first paint: asked for over the API, it
	// would arrive after the page had already flashed the other one.
	s.mu.Lock()
	theme, names := s.cfg.Theme, s.cfg.SQLNames
	s.mu.Unlock()
	// The case columns are read in is stamped the same way, so that the first
	// schema drawn is already in it rather than redrawn once a request answers.
	//
	// And so is the instance list: asked for over the API, it would be a round
	// trip that only starts once every module has been evaluated, and the
	// flow's own request waits behind it.
	page := struct {
		Token     string
		Modules   []string
		Theme     string
		Names     string
		Prefs     map[string]string
		Hold      bool
		Instances InstanceListing
	}{Token: s.token, Modules: s.modules, Theme: theme, Names: names, Prefs: s.prefs.snapshot(), Hold: s.presence.holding(), Instances: s.instanceListing()}
	if err := s.tmpl.Execute(w, page); err != nil {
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

// InstanceListing is what /api/instances answers, and what the page is
// stamped with at load.
type InstanceListing struct {
	Instances []InstanceInfo `json:"instances"`
	Default   string         `json:"default"`
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.instanceListing())
}

func (s *Server) instanceListing() InstanceListing {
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
	return InstanceListing{Instances: out, Default: cfg.DefaultInstance}
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	client, err := s.client(r.URL.Query().Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if body, ok := s.takeEarly(r, client.Instance().Name); ok {
		writeJSON(w, http.StatusOK, body)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	body, err := s.readListing(ctx, client.Instance().Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// Me is the person behind the API key.
type Me struct {
	Login string `json:"login"`
	// Name is the display name DSS gives the login as a project owner. DSS
	// says it nowhere else to an API key, so someone who owns no project has
	// none, and is greeted by login rather than by a name made up from it.
	Name string `json:"name,omitempty"`
}

func meOf(login string, projects []dss.Project) *Me {
	if login == "" {
		return nil
	}
	me := &Me{Login: login}
	for _, p := range projects {
		if p.OwnerLogin == login && p.OwnerName != "" {
			me.Name = p.OwnerName
			break
		}
	}
	return me
}

// FlowNode is a laid-out node plus the metadata the renderer needs for its
// label, colour and detail panel.
type FlowNode struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	SubType string `json:"subType,omitempty"`
	Foreign string `json:"foreign,omitempty"`
	Zone    string `json:"zone,omitempty"`

	// Operation is what a recipe's chip says ("SQL", "Prepare"), the same
	// string the layout sized the chip for — so the two cannot disagree, and
	// the table of DSS's type names lives in one place (layout.RecipeLabel).
	Operation string `json:"operation,omitempty"`

	// Details are the inspector's lines about a dataset, carried with the flow
	// so that selecting one shows them at once.
	Details []model.Detail `json:"details,omitempty"`

	// State is how up to date the object is, and LastBuilt when it was last
	// written, in milliseconds since the epoch. Both are absent when the
	// instance did not say — which is the case on any DSS whose flow graph does
	// not carry them, and the flow is drawn exactly as it was before.
	State     string  `json:"state,omitempty"`
	LastBuilt int64   `json:"lastBuilt,omitempty"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	W         float64 `json:"w"`
	H         float64 `json:"h"`
	Layer     int     `json:"layer"`
}

// FlowResponse is the complete payload for one project's flow.
type FlowResponse struct {
	ProjectKey string        `json:"projectKey"`
	Instance   string        `json:"instance"`
	Nodes      []FlowNode    `json:"nodes"`
	Edges      []layout.Edge `json:"edges"`
	Width      float64       `json:"width"`
	Height     float64       `json:"height"`

	// Zones are the boxes to paint behind the flow, absent when the project has
	// none or when DSS would not give them up.
	Zones []layout.ZoneBox `json:"zones,omitempty"`

	// ZoneLinks is what runs between zones, one entry per ordered pair. It is
	// what the renderer draws in place of the individual dependencies crossing
	// between boxes.
	ZoneLinks []layout.ZoneLink `json:"zoneLinks,omitempty"`

	// Lanes are the zones' columns grouped by colour, each with a header.
	Lanes []layout.Lane `json:"lanes,omitempty"`

	// Proxies are the objects of other zones drawn again beside the recipes
	// that read or write them. Each names the object it stands for, which is
	// all the page needs to draw it as that object: the name, the kind, the
	// state are the object's own, read from Nodes.
	Proxies []layout.Proxy `json:"proxies,omitempty"`

	// ZonePalette is what a zone's colour is picked from when it is edited —
	// the list new zones are coloured from, sent rather than repeated.
	ZonePalette []string `json:"zonePalette"`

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

	// La mise en page dépend maintenant de la largeur des noms, donc de la
	// police que la fenêtre a vraiment. La clé, elle, ne change pas : ce qui
	// coûte cher est la lecture du projet, et elle ne dépend d'aucune police.
	// Une fenêtre aux métriques différentes refait la mise en page sur le
	// graphe déjà en main.
	scale := flowScale(q.Get("em"))
	laneNames := s.laneNames(instanceName, projectKey)
	lanesSig := fmt.Sprint(laneNames)
	cacheKey := instanceName + "/" + projectKey
	if q.Get("refresh") != "1" {
		if hit := s.cached(cacheKey); hit != nil && hit.scale == scale && hit.lanes == lanesSig {
			resp := *hit.payload
			resp.Stats.Cached = true
			writeJSON(w, http.StatusOK, &resp)
			return
		} else if hit != nil && hit.graphRaw != nil {
			resp := buildFlowResponse(hit.graphRaw, instanceName, 0, scale, laneNames)
			resp.Stats.Cached = true
			s.cacheMu.Lock()
			s.cache[cacheKey] = &cachedFlow{
				payload: resp, fetched: hit.fetched, graphRaw: hit.graphRaw, scale: scale, lanes: lanesSig,
			}
			s.cacheMu.Unlock()
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	// R, a finished build, a save: each is someone saying the project may have
	// changed, possibly in DSS's own interface where this client saw no write.
	// So the dataset listing is read again too rather than shared.
	if q.Get("refresh") == "1" {
		ctx = dss.Fresh(ctx)
	}

	fetchStart := time.Now()

	graph, types, err := readGraph(ctx, client, instanceName, projectKey)
	if err != nil {
		writeError(w, err)
		return
	}
	fetchMS := time.Since(fetchStart).Milliseconds()

	resp := buildFlowResponse(graph, instanceName, fetchMS, scale, laneNames)

	s.cacheMu.Lock()
	s.cache[cacheKey] = &cachedFlow{payload: resp, fetched: time.Now(), graphRaw: graph, scale: scale, lanes: lanesSig}
	s.cacheMu.Unlock()
	// The listing the types came from carries every schema: the column index
	// is kept now, so the page's request for it right after is a cache hit
	// rather than a second reading of the same listing.
	if types != nil && types.Schemas != nil {
		s.storeColumns(cacheKey, projectKey, instanceName, types.Schemas, fetchMS)
	}
	// The inspector's reading starts now, while the page is still drawing the
	// flow, so that it is done — or well on its way — by the first click.
	s.startDetails(cacheKey, client, projectKey, graph, true)
	// And the history of every object, for the same first click on its tab.
	// Kept across fetches: it is checked against the newest commit, not aged.
	s.fillHistory(cacheKey, client, projectKey, graph)

	writeJSON(w, http.StatusOK, resp)
}

// readGraph reads a project's flow graph with what everything drawn from it
// needs on top: what each object is, and which zone it is in.
func readGraph(ctx context.Context, client *dss.Client, instanceName, projectKey string) (*model.Graph, *dss.ObjectTypes, error) {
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

	// What each object is, which the flow graph does not carry on the instances
	// probed so far. Fetched alongside for the same reason the zones are, and
	// costing what they cost when it fails: the types, not the flow.
	typeCh := make(chan *dss.ObjectTypes, 1)
	go func() {
		types, err := client.ObjectTypes(ctx, projectKey)
		if err != nil {
			log.Printf("ui: types de %s/%s indisponibles: %v", instanceName, projectKey, err)
		}
		typeCh <- types
	}()

	graph, err := client.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, nil, err
	}
	types := <-typeCh
	types.AttachTypes(graph)
	// Zones are decoration: a flow without them is complete and correct, so a
	// failure here is logged and the graph is served anyway. The endpoint is
	// undocumented and has moved between DSS versions, which makes this the
	// difference between a plainer flow and no flow at all.
	if z := <-zoneCh; z.err != nil {
		log.Printf("ui: zones de %s/%s indisponibles: %v", instanceName, projectKey, z.err)
	} else {
		graph.AttachZones(z.zones, z.byRef)
	}
	return graph, types, nil
}

// graphForNames is the cached graph, however old, for the one question age does
// not spoil: what an object is called. Everything else about a flow — what is up
// to date, what exists — goes through cached() and its TTL.
func (s *Server) graphForNames(key string) *model.Graph {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	hit, ok := s.cache[key]
	if !ok {
		return nil
	}
	return hit.graphRaw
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

// flowScale turns the page's measurement of the calibration string into the
// factor the layout corrects its advance table by.
//
// Bornée, et pas par prudence vague : la valeur vient d'un paramètre d'URL, et
// une mise en page calculée avec un facteur de mille produirait des cartes plus
// larges que le canvas et un flow que rien ne peut afficher. Hors bornes, on
// garde la table telle qu'elle a été mesurée.
func flowScale(em string) float64 {
	got, err := strconv.ParseFloat(strings.TrimSpace(em), 64)
	if err != nil || got <= 0 || layout.CalibrationWidth <= 0 {
		return 1
	}
	scale := got / layout.CalibrationWidth
	if scale < 0.5 || scale > 2 {
		return 1
	}
	return scale
}

// buildFlowResponse runs the layout and merges it with node metadata.
func buildFlowResponse(graph *model.Graph, instance string, fetchMS int64, scale float64, laneNames map[string]string, frame ...layout.Lane) *FlowResponse {
	layoutStart := time.Now()
	res := layout.Compute(graph, layout.Options{CharScale: scale, LaneNames: laneNames, LaneFrame: frame})
	layoutMS := time.Since(layoutStart).Milliseconds()

	nodes := make([]FlowNode, 0, len(res.Nodes))
	layers := 0
	for _, ln := range res.Nodes {
		meta, _ := graph.Node(ln.ID)
		name := meta.Name
		if name == "" {
			name = ln.ID
		}
		operation := ""
		if meta.Kind == model.KindRecipe {
			operation = layout.RecipeLabel(meta)
		}
		nodes = append(nodes, FlowNode{
			Operation: operation,
			ID:        ln.ID,
			Name:      name,
			Kind:      meta.Kind.String(),
			SubType:   meta.SubType,
			Foreign:   meta.ForeignProject,
			Zone:      meta.Zone,
			State:     stateName(meta.State),
			Details:   meta.Details,

			LastBuilt: meta.LastBuilt,
			X:         ln.X,
			Y:         ln.Y,
			W:         ln.W,
			H:         ln.H,
			Layer:     ln.Layer,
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
		ZoneLinks:  res.ZoneLinks,
		Lanes:      res.Lanes,
		Proxies:    res.Proxies,

		ZonePalette: dss.ZonePalette(),
		Stats: FlowStats{
			NodeCount:  len(res.Nodes),
			EdgeCount:  len(res.Edges),
			LayerCount: layers,
			Crossings:  res.Crossings,
			ZoneCount:  namedZones(res.Zones),
			FetchMS:    fetchMS,
			LayoutMS:   layoutMS,
			FetchedAt:  time.Now().Format(time.RFC3339),
		},
	}
}

// stateName is the build state as the frontend spells it, with Unknown left
// empty so that it disappears from the payload entirely rather than arriving as
// a word the renderer would have to know to ignore.
func stateName(s model.BuildState) string {
	if s == model.StateUnknown {
		return ""
	}
	return s.String()
}

// namedZones counts the zones the project's authors actually declared. The
// layout also returns a box for the objects DSS leaves in no zone, and putting
// that one in the "N zones" the header shows would claim a zone nobody made.
func namedZones(boxes []layout.ZoneBox) int {
	n := 0
	for _, b := range boxes {
		if b.ID != "" {
			n++
		}
	}
	return n
}

// subflowRequest names the objects to lay out on their own.
//
// A POST rather than a query: a lineage on a real project runs to hundreds of
// objects, and their names do not fit in a URL.
type subflowRequest struct {
	Instance string   `json:"instance"`
	Project  string   `json:"project"`
	Only     []string `json:"only"`

	// Em is the page's measurement of layout.CalibrationString, so that an
	// isolated subflow gets cards sized like the flow it was cut out of.
	Em string `json:"em,omitempty"`
}

// handleSubflow answers with part of a project's flow, laid out on its own.
//
// The layout of a subset is a different picture, not a filter over the same
// one, so it is computed on the spot and not kept — and the flow it was cut out
// of stays cached exactly as it was, which is what makes going back instant.
func (s *Server) handleSubflow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body subflowRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	if body.Project == "" || len(body.Only) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et only requis"})
		return
	}

	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	graph, err := s.graphFor(ctx, client, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	keep := make(map[string]bool, len(body.Only))
	for _, id := range body.Only {
		keep[id] = true
	}
	scale := flowScale(body.Em)
	names := s.laneNames(client.Instance().Name, body.Project)
	// The subset is laid out under the project's own lanes: what a path or a
	// zone is part of does not change because the rest was put away. Read off
	// the flow's cached layout when it is warm, and laid out otherwise.
	var frame []layout.Lane
	if hit := s.cached(client.Instance().Name + "/" + body.Project); hit != nil && hit.payload != nil {
		frame = hit.payload.Lanes
	} else {
		frame = layout.Compute(graph, layout.Options{CharScale: scale, LaneNames: names}).Lanes
	}
	writeJSON(w, http.StatusOK,
		buildFlowResponse(graph.Subset(keep), client.Instance().Name, 0, scale, names, frame...))
}

// ---- building ----
//
// The only thing this client asks Dataiku to *do*. Everything else reads.
//
// A build is started and then watched: the request returns a job id and nothing
// else, because a build of anything real outlasts an HTTP request. The frontend
// asks about the job afterwards, and the flow's cache is dropped when the job
// finishes, since the states it holds have just stopped being true.

// buildRequest is what the frontend asks for: one object, and how far upstream
// to go. What that resolves to is worked out here rather than sent, so that the
// list of things a request can build is the flow the server itself fetched.
type buildRequest struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	Object   string `json:"object"`
	Mode     string `json:"mode"`

	// Objects is how a build of several things at once is asked for — which is
	// what relaunching one is, since a job started from a recipe already has as
	// many targets as the recipe writes. One request and one job, rather than
	// one job per object: a retry that came back as three separate builds would
	// not be the same build.
	Objects []string `json:"objects,omitempty"`
}

// BuildResponse names the job that was started and what it was pointed at.
type BuildResponse struct {
	JobID   string   `json:"jobId"`
	Mode    string   `json:"mode"`
	Targets []string `json:"targets"`

	// SchemaUpdated names the outputs whose schema was brought up to date
	// before the job started, and SchemaNotes what could not be: the build went
	// ahead either way, and a failure that follows has to be explainable.
	SchemaUpdated []string `json:"schemaUpdated,omitempty"`
	SchemaNotes   []string `json:"schemaNotes,omitempty"`
}

// JobResponse is where a build has got to, and what it is made of.
//
// A build with dependencies runs one activity per recipe it has to go through,
// so "running" said about the whole job answers nothing. The activities are
// passed on as the instance reported them — absent when it reported none, in
// which case the job is what it always was: a state.
type JobResponse struct {
	JobID      string         `json:"jobId"`
	State      string         `json:"state"`
	Done       bool           `json:"done"`
	Failed     bool           `json:"failed"`
	Finished   int            `json:"finished"`
	Total      int            `json:"total"`
	Activities []dss.Activity `json:"activities,omitempty"`

	// Note is what the instance did not say about this build — no steps at all,
	// or steps that do not name what they write. Passed through and shown: an
	// empty list of steps and a build that has not started look the same.
	Note string `json:"note,omitempty"`

	// Failure is why a failed build failed, once it has.
	Failure *dss.Failure `json:"failure,omitempty"`
}

// buildability answers, in one place, why a build may or may not be started —
// so that the button the inspector shows and the refusal the handler enforces
// can never disagree.
//
// Design nodes only. An automation node is where a bundle has been deployed and
// where a scenario decides what runs and when; a person clicking a card in a
// flow viewer is not that, and the mistake would be expensive rather than
// merely wrong.
func buildability(inst config.Instance) (bool, string) {
	if !inst.Writable() {
		return false, fmt.Sprintf("L'instance %s est en lecture seule (rôle %s) : les builds s'y déclenchent par scénario.", inst.Name, inst.Role)
	}
	return true, ""
}

// graphFor returns the project's flow, from the cache when it is warm. A build
// needs the graph only to work out what a recipe writes, which is not worth a
// second fetch of something the flow view has almost always just loaded.
func (s *Server) graphFor(ctx context.Context, client *dss.Client, projectKey string) (*model.Graph, error) {
	if hit := s.cached(client.Instance().Name + "/" + projectKey); hit != nil && hit.graphRaw != nil {
		return hit.graphRaw, nil
	}
	graph, err := client.FlowGraph(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	// Zones and types are both decoration over a graph that is complete without
	// them: a failure on either is not one, and the caller asked for the graph.
	if zones, byRef, err := client.FlowZones(ctx, projectKey); err == nil {
		graph.AttachZones(zones, byRef)
	}
	if types, err := client.ObjectTypes(ctx, projectKey); err == nil {
		types.AttachTypes(graph)
	}
	return graph, nil
}

// buildTargets works out what "build this" means for the object that was asked
// about.
//
// A dataset is built. A recipe is not: what a recipe does is write its outputs,
// so those are what get built — which is also what DSS does when you ask it the
// same question in its own interface. An object that cannot be built at all is
// refused by name, because "nothing happened" is the worst possible answer to a
// button that was supposed to start work.
func buildTargets(g *model.Graph, projectKey, ref string) ([]dss.BuildTarget, error) {
	node, ok := g.Node(ref)
	if !ok {
		return nil, fmt.Errorf("objet %q absent du flow", ref)
	}

	refs := []model.Node{node}
	if node.Kind == model.KindRecipe {
		refs = refs[:0]
		successors := g.Successors()
		for _, i := range successors[g.Index(ref)] {
			refs = append(refs, g.Nodes[i])
		}
		if len(refs) == 0 {
			return nil, fmt.Errorf("la recipe %s n'écrit rien dans ce flow", node.Name)
		}
	}

	targets := make([]dss.BuildTarget, 0, len(refs))
	for _, n := range refs {
		kind, ok := dss.BuildTargetType(n.Kind)
		if !ok {
			continue
		}
		// A foreign object belongs to its own project, and a build has to be
		// asked for there. A local one is asked for by its bare name: some
		// instances key their own objects `PROJECT.name` in the flow graph, and
		// what DSS wants in a job request is the name inside the project it is
		// already being told about.
		project, name := projectKey, strings.TrimPrefix(n.ID, projectKey+".")
		if n.ForeignProject != "" {
			project = n.ForeignProject
			name = strings.TrimPrefix(n.ID, n.ForeignProject+".")
		}
		targets = append(targets, dss.BuildTarget{ProjectKey: project, ID: name, Type: kind})
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s n'est pas un objet que DSS sait construire", node.Name)
	}
	return targets, nil
}

// producersOf names the recipes whose output schema a build of ref depends on:
// the recipe itself, or the local recipes that write the dataset.
func producersOf(g *model.Graph, projectKey, ref string) []string {
	node, ok := g.Node(ref)
	if !ok {
		return nil
	}
	nodes := []model.Node{node}
	if node.Kind != model.KindRecipe {
		nodes = nodes[:0]
		for _, i := range g.Predecessors()[g.Index(ref)] {
			nodes = append(nodes, g.Nodes[i])
		}
	}
	var out []string
	for _, n := range nodes {
		if n.Kind == model.KindRecipe && n.ForeignProject == "" {
			out = append(out, strings.TrimPrefix(n.ID, projectKey+"."))
		}
	}
	return out
}

// refreshOutputSchemas does before a build what DSS's own interface asks about
// after a save: a recipe that writes columns its output does not declare makes
// the build fail, or succeed against a stale schema. It never drops a table —
// an update that needs that is reported and left, since it would destroy data
// nobody was asked about.
func refreshOutputSchemas(ctx context.Context, client *dss.Client, projectKey string, recipes []string) (updated, notes []string) {
	for _, recipe := range recipes {
		updates, err := client.OutputSchemaUpdates(ctx, projectKey, recipe)
		if err != nil {
			notes = append(notes, fmt.Sprintf("schéma de %s non vérifié : %v", recipe, err))
			continue
		}
		for _, u := range updates {
			if err := client.ApplyOutputSchema(ctx, projectKey, recipe, u, false); err != nil {
				notes = append(notes, fmt.Sprintf("schéma de %s non mis à jour : %v", u.Object, err))
				continue
			}
			updated = append(updated, u.Object)
		}
	}
	return updated, notes
}

func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body buildRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Object = strings.TrimSpace(body.Object)
	refs := body.Objects
	if body.Object != "" {
		refs = append([]string{body.Object}, refs...)
	}
	refs = uniqueNonEmpty(refs)
	if body.Project == "" || len(refs) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et object requis"})
		return
	}
	mode, err := dss.ParseBuildMode(body.Mode)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// Checked here and not only in the inspector: a request can arrive without
	// one, and this one spends money.
	if ok, reason := buildability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	graph, err := s.graphFor(ctx, client, body.Project)
	if err != nil {
		writeError(w, err)
		return
	}
	var targets []dss.BuildTarget
	var producers []string
	seen := map[string]bool{}
	for _, ref := range refs {
		producers = append(producers, producersOf(graph, body.Project, ref)...)
		found, err := buildTargets(graph, body.Project, ref)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		for _, t := range found {
			key := t.ProjectKey + "/" + t.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			targets = append(targets, t)
		}
	}

	updated, notes := refreshOutputSchemas(ctx, client, body.Project, uniqueNonEmpty(producers))
	if len(updated) > 0 {
		log.Printf("ui: schéma mis à jour avant build sur %s/%s: %s", client.Instance().Name, body.Project, strings.Join(updated, ", "))
	}

	jobID, err := client.StartBuild(ctx, body.Project, targets, mode)
	if err != nil {
		writeError(w, err)
		return
	}

	names := make([]string, 0, len(targets))
	for _, t := range targets {
		names = append(names, t.ID)
	}
	log.Printf("ui: build %s sur %s/%s: %s (job %s)", mode, client.Instance().Name, body.Project, strings.Join(names, ", "), jobID)
	writeJSON(w, http.StatusOK, &BuildResponse{JobID: jobID, Mode: string(mode), Targets: names, SchemaUpdated: updated, SchemaNotes: notes})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectKey := strings.TrimSpace(q.Get("project"))
	jobID := strings.TrimSpace(q.Get("job"))
	if projectKey == "" || jobID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et job requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	job, err := client.Job(ctx, projectKey, jobID)
	if err != nil {
		writeError(w, err)
		return
	}
	// Put each step on the flow this window is showing.
	//
	// Read past the cache's age on purpose: what is asked of it here is what
	// objects are *called*, and names do not go stale in a minute the way build
	// states do. With the TTL enforced, a build longer than sixty seconds stopped
	// being placed on the flow halfway through — the steps kept arriving and
	// nothing lit up any more.
	if hit := s.graphForNames(client.Instance().Name + "/" + projectKey); hit != nil {
		if placed := alignTargets(hit, projectKey, job.Activities); placed == 0 && len(job.Activities) > 0 && job.Note == "" {
			job.Note = fmt.Sprintf("Aucune des %d étapes de ce build ne porte le nom d'un objet de ce flow : il ne peut pas être posé dessus.", len(job.Activities))
		}
	}
	if job.Done {
		// Whatever the flow's cache says about what is up to date, it was true
		// before this job ran.
		s.forget(client.Instance().Name + "/" + projectKey)
	}
	// Read once, on the poll that finds the job failed — the window stops
	// asking after that — and after the steps were put on the flow, so the
	// failed step is named the way the flow names it.
	job.Failure = client.ExplainFailure(ctx, projectKey, job)
	writeJSON(w, http.StatusOK, &JobResponse{
		JobID:      job.ID,
		State:      job.State,
		Done:       job.Done,
		Failed:     job.Failed,
		Finished:   job.Finished,
		Total:      job.Total,
		Activities: job.Activities,
		Note:       job.Note,
		Failure:    job.Failure,
	})
}

// alignTargets renames what each step of a build says it writes to the name that
// object has in the flow on screen.
//
// The two do not have to agree, and on a real instance they do not: the job
// payload says SPIDER.int_r_core_t_personnes while the flow keys the same
// dataset bare, or the other way round. Every step then lands on no card — the
// canvas lights nothing while the build walks through it, and the button that
// lays the build out on the flow never appears at all, because it only appears
// once at least one step has been placed.
//
// Matched against the flow itself rather than by a rule about prefixes: the flow
// is the only thing that can say what an object is called here. A step that
// matches nothing is left exactly as DSS spelled it — it may well be an object
// this flow does not contain, and renaming it to something that is not there
// would only hide that.
func alignTargets(g *model.Graph, projectKey string, acts []dss.Activity) int {
	placed := 0
	for i, a := range acts {
		if a.Target == "" {
			continue
		}
		for _, candidate := range []string{
			a.Target,
			strings.TrimPrefix(a.Target, projectKey+"."),
			projectKey + "." + a.Target,
		} {
			if _, ok := g.Node(candidate); !ok {
				continue
			}
			acts[i].Target = candidate
			placed++
			break
		}
	}
	return placed
}

// uniqueNonEmpty keeps the order it was given and drops repeats, so that asking
// for the same object twice does not send DSS a job that builds it twice.
func uniqueNonEmpty(refs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// forget drops a project's cached flow, so that the next view of it is fetched
// rather than remembered.
func (s *Server) forget(key string) {
	s.cacheMu.Lock()
	delete(s.cache, key)
	s.cacheMu.Unlock()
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
// The flow reads the dataset listing that carries every schema, and keeps the
// index as it goes (storeColumns), so this is usually a cache hit. It stays a
// separate response because the index is as heavy as the flow and the flow is
// what has to draw first; the page asks for it right after. Reading it here is
// for what the flow did not cover: another project's dataset in the instance
// view, a listing that failed, an index past its TTL.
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
	// A reload asked for by name reads the project again, down to the dataset
	// listing the client would otherwise share.
	if q.Get("refresh") == "1" {
		ctx = dss.Fresh(ctx)
	}

	start := time.Now()
	schemas, err := client.Schemas(ctx, projectKey)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.storeColumns(cacheKey, projectKey, instanceName, schemas, time.Since(start).Milliseconds()))
}

// storeColumns keeps a project's column index, however it was read.
func (s *Server) storeColumns(key, projectKey, instanceName string, schemas []dss.DatasetSchema, fetchMS int64) *ColumnsResponse {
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
		FetchMS:      fetchMS,
	}
	s.cacheMu.Lock()
	s.columns[key] = &cachedColumns{payload: resp, fetched: time.Now()}
	s.cacheMu.Unlock()
	return resp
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

// DatasetResponse is a dataset's settings and what may be done with them.
//
// Connections come with it rather than from a second request: the panel needs
// them the moment it opens, and they are the project's own — a dataset being
// re-pointed is nearly always moving to a connection the project already uses.
type DatasetResponse struct {
	Project  string               `json:"project"`
	Settings *dss.DatasetSettings `json:"settings"`

	// Metrics is what DSS last computed about the dataset: when it was built,
	// how long that took, how many rows it holds. Fetched alongside the
	// settings rather than on its own endpoint because the one panel that wants
	// it already asks for these — two reads in one round trip instead of two.
	Metrics *dss.DatasetMetrics `json:"metrics,omitempty"`

	Connections []string `json:"connections,omitempty"`
	Editable    bool     `json:"editable"`
	Reason      string   `json:"reason,omitempty"`
	SavedAt     string   `json:"savedAt,omitempty"`
}

// datasetUpdate is the body of a settings save.
type datasetUpdate struct {
	Instance string              `json:"instance"`
	Project  string              `json:"project"`
	Name     string              `json:"name"`
	Settings dss.DatasetSettings `json:"settings"`
}

// datasetRename is the body of a rename, which is deliberately its own request:
// it rewrites every recipe that reads or writes the dataset, and folding it into
// the save would make a typed-over name field do far more than it looks like.
type datasetRename struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	Name     string `json:"name"`
	NewName  string `json:"newName"`
}

func (s *Server) handleDataset(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readDataset(w, r)
	case http.MethodPut:
		s.writeDataset(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
	}
}

func (s *Server) readDataset(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	if project == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et name requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Three independent reads, asked together: one after the other, the panel
	// waited three round trips, the last of them a listing of every dataset.
	metricsCh := make(chan *dss.DatasetMetrics, 1)
	go func() { metricsCh <- client.DatasetMetrics(ctx, project, name) }()
	connsCh := make(chan []string, 1)
	go func() {
		// A project whose datasets cannot be listed is not a failure of this
		// panel: the settings are on screen, and the suggestions are a
		// convenience.
		conns, _ := client.ProjectConnections(ctx, project)
		connsCh <- conns
	}()

	settings, err := client.DatasetSettings(ctx, project, name)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &DatasetResponse{Project: project, Settings: settings}
	resp.Editable, resp.Reason = datasetEditability(client.Instance())
	resp.Metrics = <-metricsCh
	resp.Connections = <-connsCh
	writeJSON(w, http.StatusOK, resp)
}

// datasetEditability answers, in one place, why a dataset's settings may or may
// not be changed. Same rule as a build and a recipe save: a design node is where
// a project is edited, and an automation node is where a bundle is run.
func datasetEditability(inst config.Instance) (bool, string) {
	if !inst.Writable() {
		return false, fmt.Sprintf("L'instance %s est en lecture seule (rôle %s) : ses objets se modifient depuis le nœud de design.", inst.Name, inst.Role)
	}
	return true, ""
}

func (s *Server) writeDataset(w http.ResponseWriter, r *http.Request) {
	var body datasetUpdate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if err := client.SaveDatasetSettings(ctx, body.Project, body.Name, &body.Settings); err != nil {
		writeError(w, err)
		return
	}
	// A connection change shows in the flow — it is what a dataset's card is
	// coloured and labelled by — so the cached graph no longer describes the
	// project it came from.
	s.forget(client.Instance().Name + "/" + body.Project)

	settings, err := client.DatasetSettings(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	log.Printf("ui: réglages de %s/%s enregistrés sur %s", body.Project, body.Name, client.Instance().Name)
	writeJSON(w, http.StatusOK, &DatasetResponse{
		Project:  body.Project,
		Settings: settings,
		Editable: true,
		SavedAt:  time.Now().Format(time.RFC3339),
	})
}

// handleDatasetRename renames a dataset and everything that points at it.
func (s *Server) handleDatasetRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body datasetRename
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	body.NewName = strings.TrimSpace(body.NewName)
	if body.Project == "" || body.Name == "" || body.NewName == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project, name et newName requis"})
		return
	}
	if body.NewName == body.Name {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "le nouveau nom est le nom actuel"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if ok, reason := datasetEditability(client.Instance()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	if err := client.RenameDataset(ctx, body.Project, body.Name, body.NewName); err != nil {
		writeError(w, err)
		return
	}
	// Every recipe around it has just been rewritten, so nothing cached about
	// this project is true any more — neither the graph nor the column index.
	key := client.Instance().Name + "/" + body.Project
	s.forget(key)
	s.cacheMu.Lock()
	delete(s.columns, key)
	s.cacheMu.Unlock()

	settings, err := client.DatasetSettings(ctx, body.Project, body.NewName)
	if err != nil {
		writeError(w, err)
		return
	}
	log.Printf("ui: %s/%s renommé en %s sur %s", body.Project, body.Name, body.NewName, client.Instance().Name)
	writeJSON(w, http.StatusOK, &DatasetResponse{
		Project:  body.Project,
		Settings: settings,
		Editable: true,
		SavedAt:  time.Now().Format(time.RFC3339),
	})
}

// handleRecipeRename renames a recipe. The answer is only the name DSS now
// holds it under: the editor keeps its buffer — a rename does not touch the
// code, and reading it again would throw away keystrokes not yet saved.
func (s *Server) handleRecipeRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body datasetRename
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	body.NewName = strings.TrimSpace(body.NewName)
	if body.Project == "" || body.Name == "" || body.NewName == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project, name et newName requis"})
		return
	}
	if body.NewName == body.Name {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "le nouveau nom est le nom actuel"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if inst := client.Instance(); !inst.Writable() {
		writeJSON(w, http.StatusForbidden, errorResponse{
			Error: fmt.Sprintf("L'instance %s est en lecture seule (rôle %s).", inst.Name, inst.Role),
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	if err := client.RenameRecipe(ctx, body.Project, body.Name, body.NewName); err != nil {
		writeError(w, err)
		return
	}
	// The graph names the recipe by id; the column index does not, and stays.
	s.forget(client.Instance().Name + "/" + body.Project)
	log.Printf("ui: recipe %s/%s renommée en %s sur %s", body.Project, body.Name, body.NewName, client.Instance().Name)
	writeJSON(w, http.StatusOK, map[string]string{"project": body.Project, "name": body.NewName})
}

// recipeSettings is the body of a save of a recipe's description and tags.
type recipeSettings struct {
	Instance  string   `json:"instance"`
	Project   string   `json:"project"`
	Name      string   `json:"name"`
	ShortDesc string   `json:"shortDesc"`
	Tags      []string `json:"tags"`
}

// handleRecipeSettings saves a recipe's description and tags on a fresh read,
// with the code DSS holds and not the editor's: the buffer is saved by its own
// gesture, and a settings save that carried it would commit keystrokes nobody
// asked to send.
func (s *Server) handleRecipeSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	var body recipeSettings
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
		return
	}
	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if inst := client.Instance(); !inst.Writable() {
		writeJSON(w, http.StatusForbidden, errorResponse{
			Error: fmt.Sprintf("L'instance %s est en lecture seule (rôle %s).", inst.Name, inst.Role),
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	current, err := client.Recipe(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	tags := []string{}
	for _, t := range body.Tags {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	saved := ""
	if current.SetLabels(strings.TrimSpace(body.ShortDesc), tags) {
		if err := client.SaveRecipe(ctx, body.Project, body.Name, current); err != nil {
			writeError(w, err)
			return
		}
		saved = time.Now().Format(time.RFC3339)
	}
	resp := &RecipeResponse{Project: body.Project, Name: body.Name, Type: current.Type(), SavedAt: saved, SettingsEditable: true}
	resp.ShortDesc, resp.Tags = current.Labels()
	writeJSON(w, http.StatusOK, resp)
}

// RecipeResponse is one recipe's code and what may be done with it.
type RecipeResponse struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Payload string `json:"payload"`

	// Editable is the only field the editor needs to decide what to show; the
	// two below explain it. A recipe is editable when its payload is code and
	// the instance it lives on is a design node.
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`

	// SettingsEditable is apart from Editable: a visual recipe has no code to
	// edit here but a name, a description and tags like any other, and only a
	// read-only instance keeps them.
	SettingsEditable bool     `json:"settingsEditable"`
	ShortDesc        string   `json:"shortDesc,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	SavedAt          string   `json:"savedAt,omitempty"`

	// Schema is what DSS would change about the recipe's outputs now that its
	// code has changed — the question its own interface asks after every save,
	// and which this client used not to ask at all. Empty when nothing has to
	// change, which is the ordinary case.
	Schema []dss.SchemaUpdate `json:"schema,omitempty"`

	// Variables are the `${…}` the code uses, each with what DSS will put in
	// its place and where that comes from. Worked out on the text DSS holds,
	// so they follow the saves rather than the keystrokes.
	Variables []dss.VarRef `json:"variables,omitempty"`

	// Inputs are what the editor completes: each input's table and columns.
	Inputs []dss.InputSchema `json:"inputs,omitempty"`

	// Known are the variables a `${` can be completed with: every one the
	// project and the instance define, each with the value that wins. Unlike
	// Variables it does not depend on the text, only on what DSS holds.
	Known []dss.VarRow `json:"known,omitempty"`
}

// recipeUpdate is the body of a save.
type recipeUpdate struct {
	Instance string `json:"instance"`
	Project  string `json:"project"`
	Name     string `json:"name"`
	Payload  string `json:"payload"`

	// Base is the code the editor was working from: what the last read or save
	// left in DSS. A save that finds something else there is on top of someone
	// else's work, and says so instead of writing. Absent for a caller that
	// does not track one — the check is then not made, as before. Asking again
	// with the code the refusal carried is how a save goes over it: it then
	// overwrites what the person has seen, and not a third save they have not.
	Base *string `json:"base,omitempty"`
}

func (s *Server) handleRecipe(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readRecipe(w, r)
	case http.MethodPut:
		s.writeRecipe(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
	}
}

func (s *Server) readRecipe(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	name := strings.TrimSpace(q.Get("name"))
	if project == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et name requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	recipe, err := client.Recipe(ctx, project, name)
	if err != nil {
		writeError(w, err)
		return
	}

	resp := &RecipeResponse{
		Project: project,
		Name:    name,
		Type:    recipe.Type(),
		Payload: recipe.Payload,
	}
	resp.Editable, resp.Reason = editability(client.Instance(), recipe.Type())
	resp.SettingsEditable = client.Instance().Writable()
	resp.ShortDesc, resp.Tags = recipe.Labels()
	resp.Variables = s.recipeVariables(ctx, client, project, recipe.Type(), recipe.Payload)
	// What to complete. Read with the editor rather than per keystroke, and a
	// failure here costs the completion, never the recipe.
	if inputs := dss.RecipeInputs(recipe.Recipe); len(inputs) > 0 {
		if defs, err := s.definitionsOf(ctx, client, project, inputs); err == nil {
			vars, _ := s.variableSources(ctx, client, project, false)
			resp.Inputs = dss.InputSchemas(inputs, defs, vars.src)
		}
	}
	if substitutes(recipe.Type()) {
		if e, err := s.variableSources(ctx, client, project, false); err == nil {
			resp.Known = dss.ResolvedRows(e.src)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// editability answers, in one place, why a recipe may or may not be edited —
// so the refusal the editor shows and the refusal the save enforces can never
// disagree.
func editability(inst config.Instance, recipeType string) (bool, string) {
	if !inst.Writable() {
		return false, fmt.Sprintf("L'instance %s est en lecture seule (rôle %s).", inst.Name, inst.Role)
	}
	if !dss.IsCodeRecipe(recipeType) {
		return false, fmt.Sprintf("Une recipe %s n'a pas de code : son payload est un réglage JSON, à modifier dans DSS.", recipeType)
	}
	return true, ""
}

// writeRecipe saves a recipe's code.
//
// The write is built on a fresh read rather than on whatever the editor was
// opened with: DSS requires an object obtained from a matching read, and the
// round trip is what keeps a save from reverting a change someone else made to
// a different part of the same recipe in the meantime.
func (s *Server) writeRecipe(w http.ResponseWriter, r *http.Request) {
	var body recipeUpdate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
		return
	}
	body.Project = strings.TrimSpace(body.Project)
	body.Name = strings.TrimSpace(body.Name)
	if body.Project == "" || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
		return
	}

	client, err := s.client(body.Instance)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	current, err := client.Recipe(ctx, body.Project, body.Name)
	if err != nil {
		writeError(w, err)
		return
	}

	// Checked here and not only in the editor: a request can arrive without one.
	if ok, reason := editability(client.Instance(), current.Type()); !ok {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
		return
	}

	if current.Payload == body.Payload {
		// Nothing changed. Saying so beats writing a new version of the recipe
		// into the project's history for a keystroke that was undone.
		writeJSON(w, http.StatusOK, &RecipeResponse{
			Project: body.Project, Name: body.Name, Type: current.Type(),
			Payload: current.Payload, Editable: true,
			Variables: s.recipeVariables(ctx, client, body.Project, current.Type(), current.Payload),
		})
		return
	}

	if body.Base != nil && current.Payload != *body.Base {
		writeJSON(w, http.StatusConflict, s.recipeConflict(ctx, client, body.Project, body.Name, current.Payload))
		return
	}

	current.Payload = body.Payload
	if err := client.SaveRecipe(ctx, body.Project, body.Name, current); err != nil {
		writeError(w, err)
		return
	}

	// The code index, on the other hand, is exactly what did change. Updated in
	// place rather than dropped: a search run right after a save should find the
	// query as the recipe now reads, and rebuilding the whole instance's index
	// for one recipe would cost a thousand requests for one.
	if ix := s.search.known(client.Instance().Name); ix != nil {
		ix.Replace(body.Project+"."+body.Name, body.Payload)
	}

	// The flow's shape does not change when a recipe's code does, so the layout
	// cache is left alone deliberately: dropping it would make every save cost a
	// full reload of the graph.
	resp := &RecipeResponse{
		Project:  body.Project,
		Name:     body.Name,
		Type:     current.Type(),
		Payload:  body.Payload,
		Editable: true,
		SavedAt:  time.Now().Format(time.RFC3339),
	}
	resp.Variables = s.recipeVariables(ctx, client, body.Project, current.Type(), body.Payload)

	// And then the question DSS asks itself after a save: does what this recipe
	// now writes still fit what its outputs declare? An instance that will not
	// answer leaves the save exactly as successful as it was — the code is in
	// DSS either way, and refusing to report that because a follow-up question
	// went unanswered would be reporting the wrong thing.
	if updates, err := client.OutputSchemaUpdates(ctx, body.Project, body.Name); err != nil {
		log.Printf("ui: schéma de sortie de %s/%s illisible: %v", body.Project, body.Name, err)
	} else {
		resp.Schema = updates
	}
	writeJSON(w, http.StatusOK, resp)
}

// schemaRequest is the answer to the schema question: which outputs to update,
// and whether a table that cannot be altered in place may be dropped.
type schemaRequest struct {
	Instance        string   `json:"instance"`
	Project         string   `json:"project"`
	Name            string   `json:"name"`
	Objects         []string `json:"objects"`
	DropAndRecreate bool     `json:"dropAndRecreate"`
}

// SchemaResponse says what was done, object by object.
type SchemaResponse struct {
	Updated []string           `json:"updated"`
	Pending []dss.SchemaUpdate `json:"pending,omitempty"`
}

// handleRecipeSchema is the yes and the no of the question a save raises.
//
// GET re-asks it — the editor needs that after reopening a recipe someone left
// with the question unanswered. POST applies it, to the outputs that were named
// and to no others: an update drops and recreates a managed table when the
// connection cannot alter it in place, and that is not something to do to an
// object nobody pointed at.
func (s *Server) handleRecipeSchema(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		project, name := strings.TrimSpace(q.Get("project")), strings.TrimSpace(q.Get("name"))
		client, err := s.client(q.Get("instance"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		if project == "" || name == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et name requis"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		updates, err := client.OutputSchemaUpdates(ctx, project, name)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, &SchemaResponse{Updated: []string{}, Pending: updates})

	case http.MethodPost:
		var body schemaRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "corps de requête illisible: " + err.Error()})
			return
		}
		body.Project = strings.TrimSpace(body.Project)
		body.Name = strings.TrimSpace(body.Name)
		if body.Project == "" || body.Name == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "champs project et name requis"})
			return
		}
		client, err := s.client(body.Instance)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		// A schema update writes to the project, so it is refused on a read-only
		// instance for the same reason a save is.
		if ok, reason := buildability(client.Instance()); !ok {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: reason})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()

		// Re-asked rather than taken from the request: the schema DSS wants is
		// its answer, not the browser's, and the recipe may have been saved
		// again since the question was put on screen.
		updates, err := client.OutputSchemaUpdates(ctx, body.Project, body.Name)
		if err != nil {
			writeError(w, err)
			return
		}
		wanted := map[string]bool{}
		for _, o := range body.Objects {
			wanted[o] = true
		}

		resp := &SchemaResponse{Updated: []string{}}
		for _, u := range updates {
			if len(wanted) > 0 && !wanted[u.Object] {
				resp.Pending = append(resp.Pending, u)
				continue
			}
			if err := client.ApplyOutputSchema(ctx, body.Project, body.Name, u, body.DropAndRecreate); err != nil {
				writeError(w, err)
				return
			}
			resp.Updated = append(resp.Updated, u.Object)
		}
		if len(resp.Updated) > 0 {
			log.Printf("ui: schéma mis à jour sur %s/%s: %s", client.Instance().Name, body.Project, strings.Join(resp.Updated, ", "))
		}
		writeJSON(w, http.StatusOK, resp)

	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
	}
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
	s.Warm()
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Shutdown leaves hijacked connections alone, so the held sessions are
		// closed here.
		s.presence.closeAll()
		srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
