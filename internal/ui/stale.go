package ui

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
)

// Whether the flow on screen is still the project's.
//
// The flow is read once, when the project opens. A colleague who adds a recipe
// or saves a dataset meanwhile leaves a picture that looks current and is not.
// The page asks now and then what others did since it read, and offers the
// reload when there is something. It is the project's activity feed that
// answers, so what is reported is what people did, not a guess at what the
// flow would look like.

// staleCount is how many actions of the feed are read: the newest ones are all
// that is needed, and a read that comes back full says so.
const staleCount = 100

// StaleResponse is what others did in a project since a point in its feed.
type StaleResponse struct {
	// Newest is the time of the newest action the feed holds, on DSS's clock:
	// the point the next question is asked from.
	Newest int64 `json:"newest"`
	// Objects are what others touched after `since`, the most recent first.
	// Empty when no point was given: that call only reads Newest.
	Objects []dss.ObjectChange `json:"objects"`
	// People are the names behind the logins of Objects.
	People map[string]string `json:"people,omitempty"`
	// More says the feed read was full of newer actions, so that there are more
	// than the objects listed.
	More bool `json:"more,omitempty"`
	// MeUnread says why the actions of the person asking could not be left out:
	// the instance does not say who the key is. They are then counted, and a
	// save made from here is counted with them.
	MeUnread string `json:"meUnread,omitempty"`
}

func (s *Server) handleFlowStale(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	if project == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètre project requis"})
		return
	}
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var me string
	var meErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		me, meErr = s.whoami(ctx, client)
	}()
	raw, err := client.Timeline(ctx, project, staleCount)
	<-done
	if err != nil {
		writeError(w, err)
		return
	}
	resp := &StaleResponse{Newest: dss.TimelineNewest(raw), Objects: []dss.ObjectChange{}}
	if since <= 0 {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	window := dss.TimelineWindow{Since: time.UnixMilli(since + 1)}
	if meErr != nil {
		resp.MeUnread = "l'instance ne dit pas à qui appartient la clé d'API"
	} else {
		window.Hide = []string{me}
	}
	changes := dss.ReadTimeline(raw, window, staleCount)
	resp.Objects = changes.Objects
	resp.More = changes.Partial
	resp.People = changes.People
	placeOnFlow(changes, s.graphForNames(client.Instance().Name+"/"+project))
	writeJSON(w, http.StatusOK, resp)
}
