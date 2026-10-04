package ui

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"dku/internal/dss"
	"dku/internal/model"
)

// What changed in a project lately. The timeline is read and grouped in dss;
// here it meets the graph, so that each object that has a card says which, and
// the key's owner, so that "without mine" can be asked.

// ChangesResponse is the grouped timeline of one window.
type ChangesResponse struct {
	*dss.Changes
	Days int `json:"days"`

	// Me is who the API key acts as; MeUnread why that is not known. Without
	// it, "you" cannot be told from everyone else, and the panel says so.
	Me       string `json:"me,omitempty"`
	MeUnread string `json:"meUnread,omitempty"`
}

// whoamis remembers each instance's answer to /auth/info: it does not change
// while the key does not.
type whoamis struct {
	mu  sync.Mutex
	who map[string]string
}

func (s *Server) whoami(ctx context.Context, client *dss.Client) (string, error) {
	name := client.Instance().Name
	s.who.mu.Lock()
	who, ok := s.who.who[name]
	s.who.mu.Unlock()
	if ok {
		return who, nil
	}
	who, err := client.Whoami(ctx)
	if err != nil {
		return "", err
	}
	s.who.mu.Lock()
	if s.who.who == nil {
		s.who.who = map[string]string{}
	}
	s.who.who[name] = who
	s.who.mu.Unlock()
	return who, nil
}

func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	if project == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètre project requis"})
		return
	}
	days, _ := strconv.Atoi(q.Get("days"))
	if days <= 0 {
		days = 7
	}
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
	raw, err := client.Timeline(ctx, project, dss.TimelineCount)
	<-done
	if err != nil {
		writeError(w, err)
		return
	}

	// hide is the logins whose actions are left out. A person hidden is still
	// counted among the contributors, so that the panel can offer them back.
	changes := dss.ReadTimeline(raw, dss.TimelineWindow{
		Since: time.Now().AddDate(0, 0, -days),
		Hide:  splitList(q.Get("hide")),
	}, dss.TimelineCount)
	resp := &ChangesResponse{Days: days}
	if meErr != nil {
		resp.MeUnread = "l'instance ne dit pas à qui appartient la clé d'API"
	} else {
		resp.Me = me
	}
	placeOnFlow(changes, s.graphForNames(client.Instance().Name+"/"+project))
	resp.Changes = changes
	writeJSON(w, http.StatusOK, resp)
}

// placeOnFlow names each object's card. An object is matched on its id and
// its kind both: a recipe and a dataset may share a name, and a card of the
// wrong kind lit up is worse than none. A deleted object has no card, even
// when the graph on hand is older than its deletion.
func placeOnFlow(c *dss.Changes, g *model.Graph) {
	if g == nil {
		return
	}
	byID := map[string]model.Node{}
	for _, n := range g.Nodes {
		if !n.Foreign() {
			byID[n.ID] = n
		}
	}
	place := func(o *dss.ObjectChange) {
		if o.Kind == dss.ChangeDeleted {
			return
		}
		n, ok := byID[o.ID]
		if !ok {
			return
		}
		if kind, ok := timelineKinds[o.Type]; ok && kind == n.Kind {
			o.Ref = n.ID
		}
	}
	for i := range c.Objects {
		place(&c.Objects[i])
	}
	for i := range c.Sessions {
		for j := range c.Sessions[i].Objects {
			if o := &c.Sessions[i].Objects[j]; !o.Gone {
				place(o)
			}
		}
	}
}

// timelineKinds is which card a timeline object type is drawn as. A type not
// here is not on the flow.
var timelineKinds = map[string]model.NodeKind{
	"DATASET":                model.KindDataset,
	"RECIPE":                 model.KindRecipe,
	"MANAGED_FOLDER":         model.KindManagedFolder,
	"SAVED_MODEL":            model.KindSavedModel,
	"MODEL_EVALUATION_STORE": model.KindModelEvaluationStore,
	"STREAMING_ENDPOINT":     model.KindStreamingEndpoint,
}
