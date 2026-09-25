package ui

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// The instance view: every project of one instance in a single flow.
//
// It reuses FlowResponse whole rather than inventing a payload. The renderer
// already knows how to draw a flow cut into bands, and at instance scale the
// bands are the projects — so the picture costs nothing new on the front, and
// the one thing that had to travel with the nodes is which project to address
// each of them to.

// instanceCacheKey is where an instance-wide flow is kept. A project key is
// uppercase letters, digits and underscores, so "*" cannot collide with one.
func instanceCacheKey(instance string) string { return instance + "/*" }

// InstanceResponse is the instance flow plus what it does and does not cover.
type InstanceResponse struct {
	*FlowResponse

	// Projects is what the view holds, and Lost what it does not. Lost is the
	// half that matters: a flow drawn from eleven of an instance's fourteen
	// projects looks exactly like a complete one, and the three missing are
	// invisible unless they are named.
	Projects []dss.InstanceProject `json:"projects"`
	Lost     []dss.LostProject     `json:"lost,omitempty"`
}

// elsewhere is the project a node belongs to when that is not the flow's own.
// An instance-wide flow has no project of its own, so every node answers.
func elsewhere(n model.Node, graphKey string) string {
	owner := n.Owner(graphKey)
	if owner == graphKey {
		return ""
	}
	return owner
}

func (s *Server) handleInstance(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	instanceName := client.Instance().Name

	opts := dss.InstanceOptions{}
	if only := strings.TrimSpace(q.Get("only")); only != "" {
		for _, key := range strings.Split(only, ",") {
			if key = strings.TrimSpace(key); key != "" {
				opts.Only = append(opts.Only, key)
			}
		}
	}
	if max, err := strconv.Atoi(q.Get("max")); err == nil {
		opts.Max = max
	}

	// A narrowed view is its own picture and must not be served from, or
	// overwrite, the whole instance's.
	cacheKey := instanceCacheKey(instanceName)
	if len(opts.Only) > 0 {
		cacheKey += "?" + strings.Join(opts.Only, ",")
	}
	if q.Get("refresh") != "1" {
		if hit := s.cached(cacheKey); hit != nil && hit.instance != nil {
			flow := *hit.instance.FlowResponse
			flow.Stats.Cached = true
			writeJSON(w, http.StatusOK, InstanceResponse{
				FlowResponse: &flow,
				Projects:     hit.instance.Projects,
				Lost:         hit.instance.Lost,
			})
			return
		}
	}

	// Longer than a project's flow on purpose: this is one round trip per
	// project, and an instance with sixty of them is the case the view is for.
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	fetchStart := time.Now()
	inst, err := client.InstanceFlow(ctx, opts)
	if err != nil {
		writeError(w, err)
		return
	}
	fetchMS := time.Since(fetchStart).Milliseconds()

	flow := buildFlowResponse(inst.Graph, instanceName, fetchMS)
	resp := &InstanceResponse{FlowResponse: flow, Projects: inst.Projects, Lost: inst.Lost}

	s.cacheMu.Lock()
	s.cache[cacheKey] = &cachedFlow{payload: flow, fetched: time.Now(), graphRaw: inst.Graph, instance: resp}
	s.cacheMu.Unlock()

	writeJSON(w, http.StatusOK, resp)
}
