package ui

import (
	"context"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"dku/internal/layout"
	"dku/internal/model"
)

// FlowThumb is a project's flow reduced to what a landing-page tile can show:
// rectangles and lines in the layout's own coordinates, for the page to scale
// into a viewBox. It is the real layout, not a picture of a generic flow — a
// tile that drew the same three boxes for every project would say nothing,
// and would be believed.
type FlowThumb struct {
	W float64 `json:"w"`
	H float64 `json:"h"`
	// Count is the number of objects, which the tile prints: at this size a
	// flow of forty objects and one of four hundred can look alike.
	Count int         `json:"count"`
	Zones []ThumbRect `json:"zones,omitempty"`
	Nodes []ThumbRect `json:"nodes,omitempty"`
	// Lines are polylines, each flattened to x0,y0,x1,y1…
	Lines [][]float64 `json:"lines,omitempty"`
	// ByZone says the objects were left out and the zones drawn as solid
	// blocks: past a few hundred objects a card is a fraction of a pixel, and
	// the zones are what the project's shape is made of — the same choice the
	// canvas makes when it is pulled back that far.
	ByZone bool `json:"byZone,omitempty"`
}

// ThumbRect is one box of a thumbnail: an object (Kind) or a zone (Color).
type ThumbRect struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Kind  string  `json:"k,omitempty"`
	Color string  `json:"c,omitempty"`
}

// thumbByZoneAbove is the object count past which a zoned flow is drawn by
// zone. A tile is about 330 px wide; a flow of 150 objects is some fifteen
// layers, so a card is already down to a few pixels there.
const thumbByZoneAbove = 150

// thumbByZoneZones is the zone count past which a flow is drawn by zone however
// few its objects: dozens of boxes each holding a few cards draw as a mesh of
// links, and the arrangement of the zones is then the only thing that reads.
const thumbByZoneZones = 12

// thumbFrom reduces a laid-out flow. Coordinates are rounded to the unit: the
// tile divides them by twenty or more, and the decimals were most of the bytes.
func thumbFrom(resp *FlowResponse) *FlowThumb {
	t := &FlowThumb{W: math.Ceil(resp.Width), H: math.Ceil(resp.Height), Count: len(resp.Nodes)}
	named := namedZones(resp.Zones)
	t.ByZone = named >= 2 && len(resp.Nodes) > thumbByZoneAbove || named > thumbByZoneZones
	for _, z := range resp.Zones {
		if z.Empty {
			continue
		}
		t.Zones = append(t.Zones, ThumbRect{X: round(z.X), Y: round(z.Y), W: round(z.W), H: round(z.H), Color: z.Color})
	}
	for _, zl := range resp.ZoneLinks {
		t.Lines = append(t.Lines, flatten(zl.Points))
	}
	if t.ByZone {
		return t
	}
	for _, n := range resp.Nodes {
		t.Nodes = append(t.Nodes, ThumbRect{X: round(n.X), Y: round(n.Y), W: round(n.W), H: round(n.H), Kind: n.Kind})
	}
	// Cross edges are left out for the reason the canvas leaves them out: the
	// zone links above already stand for them.
	for _, e := range resp.Edges {
		if !e.Cross {
			t.Lines = append(t.Lines, flatten(e.Points))
		}
	}
	return t
}

func round(v float64) float64 { return math.Round(v) }

func flatten(pts []layout.Point) []float64 {
	out := make([]float64, 0, 2*len(pts))
	for _, p := range pts {
		out = append(out, round(p.X), round(p.Y))
	}
	return out
}

// thumbCache keeps thumbnails by instance/project, with the modification date
// the page said the project had when it asked. The same date asked again is
// the same flow, so the tile costs nothing on the next visit to the landing
// page; a newer one means someone worked in the project, and it is read again.
type thumbCache struct {
	mu sync.Mutex
	m  map[string]cachedThumb
}

type cachedThumb struct {
	thumb   *FlowThumb
	version int64
	fetched time.Time
}

func (c *thumbCache) get(key string, version int64) *FlowThumb {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit, ok := c.m[key]
	if !ok || hit.version != version {
		return nil
	}
	// Without a date there is nothing to compare, so the flow cache's own
	// age limit applies.
	if version == 0 && time.Since(hit.fetched) > CacheTTL {
		return nil
	}
	return hit.thumb
}

func (c *thumbCache) put(key string, version int64, t *FlowThumb) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]cachedThumb{}
	}
	c.m[key] = cachedThumb{thumb: t, version: version, fetched: time.Now()}
}

// handleFlowThumb serves one project's thumbnail for the landing page.
//
// A flow already read for the canvas is reduced as it is, with no request to
// DSS. Otherwise the graph and the zones are read — not the types, not the
// details, not the history: those are what opening the project starts, and a
// tile has no use for them. Nor does the reading go into the flow cache, since
// a hit there skips the inspector's prefetch, and the project opened from the
// tile would then have a slower first click than one opened from the list.
func (s *Server) handleFlowThumb(w http.ResponseWriter, r *http.Request) {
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
	version, _ := strconv.ParseInt(q.Get("v"), 10, 64)
	key := instanceName + "/" + projectKey

	if t := s.thumbs.get(key, version); t != nil {
		writeJSON(w, http.StatusOK, t)
		return
	}
	// The canvas's own reading, when it is at least as recent as the
	// modification the page knows of.
	s.cacheMu.RLock()
	hit := s.cache[key]
	s.cacheMu.RUnlock()
	if hit != nil && hit.payload != nil && (s.cached(key) != nil || version > 0 && hit.fetched.UnixMilli() >= version) {
		t := thumbFrom(hit.payload)
		s.thumbs.put(key, version, t)
		writeJSON(w, http.StatusOK, t)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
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
	if z := <-zoneCh; z.err != nil {
		log.Printf("ui: zones de %s/%s indisponibles pour la vignette: %v", instanceName, projectKey, z.err)
	} else {
		graph.AttachZones(z.zones, z.byRef)
	}
	t := thumbFrom(buildFlowResponse(graph, instanceName, 0, 1, s.laneNames(instanceName, projectKey)))
	s.thumbs.put(key, version, t)
	writeJSON(w, http.StatusOK, t)
}
