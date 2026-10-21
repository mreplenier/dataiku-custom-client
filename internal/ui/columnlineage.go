package ui

// The column lineage of a dataset, ready to paint.
//
// The walk needs the recipes along the way and the page has only the flow, so
// this is a request; the layout is done here too, so that what reaches the page
// is boxes, rows and wires at their final coordinates, and the page only has to
// grow the cards it already shows into them.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/layout"
	"dku/internal/model"
)

// ColumnLineageResponse is a dataset's column lineage, laid out.
type ColumnLineageResponse struct {
	Project string `json:"project"`
	Dataset string `json:"dataset"`

	Boxes []LineageBox  `json:"boxes"`
	Links []LineageLink `json:"links"`
	// Lanes are the flow's zones the tables are in, one band each, when the
	// project has zones; absent otherwise.
	Lanes []LineageLane `json:"lanes,omitempty"`

	Width  float64 `json:"width"`
	Height float64 `json:"height"`

	// Counts the page writes in its pill and its list of impasses, said once.
	Summary string `json:"summary"`

	Reason  string `json:"reason,omitempty"`
	Partial string `json:"partial,omitempty"`
}

// LineageBox is a table, or a recipe the lineage could not read.
type LineageBox struct {
	layout.ColPlacedBox
	// Kind is "dataset" or "stop"; SubType is the connection or the recipe's
	// type, which is what the card's icon is drawn from.
	Kind    string `json:"kind"`
	SubType string `json:"subType,omitempty"`
	Title   string `json:"title"`
	Sub     string `json:"sub,omitempty"`
	Focus   bool   `json:"focus,omitempty"`
	Others  int    `json:"others,omitempty"`
	// Undeclared: the table has no schema, its rows are only what links named.
	Undeclared bool `json:"undeclared,omitempty"`
	Foreign    bool `json:"foreign,omitempty"`
	// Reason is why a stop could not be read.
	Reason string `json:"reason,omitempty"`

	// Ends are the places a row's lineage stopped, by row name.
	Ends map[string][]dss.LineageEnd `json:"ends,omitempty"`
}

// LineageLane is a zone's band, named and coloured as the flow draws the zone.
type LineageLane struct {
	layout.ColLane
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// LineageLink is a hop between two rows, or between a row and a stop.
type LineageLink struct {
	layout.ColPlacedWire
	From    string `json:"from"`
	FromCol string `json:"fromCol,omitempty"`
	To      string `json:"to"`
	ToCol   string `json:"toCol,omitempty"`
	Recipe  string `json:"recipe"`
	Derived bool   `json:"derived,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Expr    string `json:"expr,omitempty"`
	Inner   string `json:"inner,omitempty"`
	Note    string `json:"note,omitempty"`
	// Stop: the far end is a recipe that was not read, so this is where the
	// lineage was cut, drawn dashed.
	Stop bool `json:"stop,omitempty"`
}

func (s *Server) handleColumnLineage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "méthode non autorisée"})
		return
	}
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	dataset := strings.TrimSpace(q.Get("dataset"))
	if project == "" || dataset == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "paramètres project et dataset requis"})
		return
	}
	client, err := s.client(q.Get("instance"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// One read per recipe crossed, against an instance that may be slow, and
	// asked once per click rather than polled.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	graph, err := s.graphFor(ctx, client, project)
	if err != nil {
		writeError(w, err)
		return
	}
	if node, ok := graph.Node(dataset); !ok || node.Kind != model.KindDataset {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "« " + dataset + " » n'est pas un dataset de ce flow"})
		return
	}
	lineage, err := client.TraceDataset(ctx, project, graph, dataset)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, layoutLineage(lineage, graph, flowScale(q.Get("em"))))
}

// layoutLineage turns a lineage into boxes and wires. Apart from the handler
// so that it can be tested on a lineage written by hand.
func layoutLineage(l *dss.DatasetLineage, graph *model.Graph, scale float64) *ColumnLineageResponse {
	out := &ColumnLineageResponse{Project: l.Project, Dataset: l.Dataset, Reason: l.Reason, Partial: l.Partial}

	var boxes []layout.ColBox
	var metas []LineageBox
	for _, t := range l.Tables {
		b := layout.ColBox{ID: t.Name, Title: t.Name, Others: t.Others, Focus: t.Name == l.Dataset}
		if n, ok := graph.Node(t.Name); ok {
			b.Zone = n.Zone
		}
		for _, c := range t.Columns {
			b.Columns = append(b.Columns, layout.ColCell{Name: c.Name, Type: c.Type})
		}
		meta := LineageBox{Kind: "dataset", Title: t.Name, Focus: b.Focus, Others: t.Others, Undeclared: t.Undeclared}
		if n, ok := graph.Node(t.Name); ok {
			meta.SubType = n.SubType
			meta.Sub = n.SubType
			meta.Foreign = n.ForeignProject != ""
			if n.Name != "" {
				meta.Title = n.Name
				b.Title = n.Name
			}
		}
		boxes = append(boxes, b)
		metas = append(metas, meta)
	}
	for _, s := range l.Stops {
		label := s.Type
		if n, ok := graph.Node(s.Recipe); ok {
			label = layout.RecipeLabel(n)
		}
		sub := label + " · non lu"
		stop := layout.ColBox{ID: s.Recipe, Title: s.Recipe, Sub: sub, Stop: true}
		if n, ok := graph.Node(s.Recipe); ok {
			stop.Zone = n.Zone
		}
		boxes = append(boxes, stop)
		metas = append(metas, LineageBox{Kind: "stop", SubType: s.Type, Title: s.Recipe, Sub: sub, Reason: s.Reason})
	}

	var wires []layout.ColWire
	for _, s := range l.Links {
		wires = append(wires, layout.ColWire{From: s.FromDataset, FromCol: s.FromColumn, To: s.ToDataset, ToCol: s.ToColumn})
		out.Links = append(out.Links, LineageLink{
			From: s.FromDataset, FromCol: s.FromColumn, To: s.ToDataset, ToCol: s.ToColumn,
			Recipe: s.Recipe, Derived: s.Derived, Kind: s.Kind, Expr: s.Expr, Inner: s.Inner, Note: s.Note,
		})
	}
	ends := map[string]map[string][]dss.LineageEnd{}
	cut := map[[3]string]bool{}
	var impasses int
	for _, e := range l.Lost {
		if ends[e.Dataset] == nil {
			ends[e.Dataset] = map[string][]dss.LineageEnd{}
		}
		ends[e.Dataset][e.Column] = append(ends[e.Dataset][e.Column], e)
		// A column born in its recipe is where it starts, not where the
		// reading failed: it is shown on its row and not counted as an impasse.
		// A recipe that could not be read is one impasse however many columns
		// run into it — the count the page's list makes.
		if !e.Origin && !e.Stop {
			impasses++
		}
		if !e.Stop || cut[[3]string{e.Dataset, e.Column, e.Recipe}] {
			continue
		}
		cut[[3]string{e.Dataset, e.Column, e.Recipe}] = true
		link := LineageLink{From: e.Dataset, FromCol: e.Column, To: e.Recipe, Recipe: e.Recipe, Stop: true}
		if e.Side == "up" {
			link = LineageLink{From: e.Recipe, To: e.Dataset, ToCol: e.Column, Recipe: e.Recipe, Stop: true}
		}
		wires = append(wires, layout.ColWire{From: link.From, FromCol: link.FromCol, To: link.To, ToCol: link.ToCol})
		out.Links = append(out.Links, link)
	}

	// One lane per zone the tables are in, in the order DSS lists the zones —
	// the order the flow stacks its own. A project without zones has none.
	var lanes []string
	named := map[string]LineageLane{}
	for _, z := range graph.Zones {
		for _, b := range boxes {
			if b.Zone != z.ID {
				continue
			}
			name := z.Name
			if name == "" {
				name = "Zone par défaut"
			}
			lanes = append(lanes, z.ID)
			named[z.ID] = LineageLane{Name: name, Color: z.Color}
			break
		}
	}

	placed := layout.LayoutColumnsIn(boxes, wires, scale, lanes)
	for _, p := range placed.Lanes {
		lane := named[p.ID]
		lane.ColLane = p
		out.Lanes = append(out.Lanes, lane)
	}
	for i, p := range placed.Boxes {
		m := metas[i]
		m.ColPlacedBox = p
		m.Ends = ends[p.ID]
		out.Boxes = append(out.Boxes, m)
	}
	for i := range out.Links {
		out.Links[i].ColPlacedWire = placed.Wires[i]
	}
	out.Width, out.Height = placed.Width, placed.Height
	out.Summary = columnsSummary(len(l.Tables), len(l.Links), impasses+len(l.Stops))
	return out
}

func columnsSummary(tables, links, impasses int) string {
	s := plural(tables, "table", "tables") + " · " + plural(links, "lien", "liens")
	if impasses > 0 {
		s += " · " + plural(impasses, "impasse", "impasses")
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
