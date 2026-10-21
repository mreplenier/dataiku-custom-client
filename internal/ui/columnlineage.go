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
	// Lanes are the flow's lanes the tables stand in, with the header the flow
	// writes over each; absent when the flow has none.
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

// LineageLane is a run of columns under the header of a flow lane. Color, Name
// and Index are the flow's own, so that the page names it as the flow does,
// with the name the user may have given it.
type LineageLane struct {
	layout.ColPlacedLane
	Color string `json:"color,omitempty"`
	Name  string `json:"name,omitempty"`
	Index int    `json:"index"`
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
	// ByName: the two rows are joined by their name across a recipe that was
	// not read — a lead, drawn dotted.
	ByName bool `json:"byName,omitempty"`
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
	scale := flowScale(q.Get("em"))
	// The flow's lanes, read off its cached layout when it is warm, as a
	// subflow does: the tables stand in the lanes the flow shows them in.
	var lanes []layout.Lane
	if hit := s.cached(client.Instance().Name + "/" + project); hit != nil && hit.payload != nil {
		lanes = hit.payload.Lanes
	} else {
		names := s.laneNames(client.Instance().Name, project)
		lanes = layout.Compute(graph, layout.Options{CharScale: scale, LaneNames: names}).Lanes
	}
	writeJSON(w, http.StatusOK, layoutLineage(lineage, graph, scale, lanes...))
}

// layoutLineage turns a lineage into boxes and wires. Apart from the handler
// so that it can be tested on a lineage written by hand.
func layoutLineage(l *dss.DatasetLineage, graph *model.Graph, scale float64, lanes ...layout.Lane) *ColumnLineageResponse {
	// Links is a list even when empty: a table nothing reads or writes is
	// drawn alone, and the page walks the list without asking first.
	out := &ColumnLineageResponse{Project: l.Project, Dataset: l.Dataset, Reason: l.Reason, Partial: l.Partial, Links: []LineageLink{}}

	// A lane is a colour: a box stands in the lane of its zone's colour, by
	// its place, from 1, in the flow's lanes.
	laneOfColor := map[string]int{}
	for i, ln := range lanes {
		laneOfColor[strings.ToLower(ln.Color)] = i + 1
	}
	zoneColor := map[string]string{}
	zoneName := map[string]string{}
	for _, z := range graph.Zones {
		zoneColor[z.ID] = strings.ToLower(z.Color)
		zoneName[z.ID] = z.Name
	}
	laneOf := func(id string) int {
		if len(lanes) == 0 {
			return 0
		}
		n, ok := graph.Node(id)
		if !ok {
			return 0
		}
		c, ok := zoneColor[n.Zone]
		if !ok {
			return 0
		}
		return laneOfColor[c]
	}

	var boxes []layout.ColBox
	var metas []LineageBox
	for _, t := range l.Tables {
		b := layout.ColBox{ID: t.Name, Title: t.Name, Others: t.Others, Focus: t.Name == l.Dataset, Lane: laneOf(t.Name)}
		for _, c := range t.Columns {
			b.Columns = append(b.Columns, layout.ColCell{Name: c.Name, Type: c.Type})
		}
		meta := LineageBox{Kind: "dataset", Title: t.Name, Focus: b.Focus, Others: t.Others, Undeclared: t.Undeclared}
		if t.Undeclared {
			meta.Sub = "schéma non déclaré"
		}
		if n, ok := graph.Node(t.Name); ok {
			meta.SubType = n.SubType
			if !t.Undeclared {
				meta.Sub = n.SubType
			}
			meta.Foreign = n.ForeignProject != ""
			if n.Name != "" {
				meta.Title = n.Name
				b.Title = n.Name
			}
			// The lane says the kind of zone, not which one: the zone's own
			// name goes on the card, after what it already said.
			if z := zoneName[n.Zone]; z != "" {
				meta.Sub = strings.TrimPrefix(meta.Sub+" · "+z, " · ")
			}
		}
		b.Sub = meta.Sub
		boxes = append(boxes, b)
		metas = append(metas, meta)
	}
	for _, s := range l.Stops {
		label := s.Type
		if n, ok := graph.Node(s.Recipe); ok {
			label = layout.RecipeLabel(n)
		}
		sub := label + " · non lu"
		boxes = append(boxes, layout.ColBox{ID: s.Recipe, Title: s.Recipe, Sub: sub, Stop: true, Lane: laneOf(s.Recipe)})
		metas = append(metas, LineageBox{Kind: "stop", SubType: s.Type, Title: s.Recipe, Sub: sub, Reason: s.Reason})
	}

	var wires []layout.ColWire
	byName := 0
	for _, s := range l.Links {
		if s.ByName {
			byName++
		}
		wires = append(wires, layout.ColWire{From: s.FromDataset, FromCol: s.FromColumn, To: s.ToDataset, ToCol: s.ToColumn})
		out.Links = append(out.Links, LineageLink{
			From: s.FromDataset, FromCol: s.FromColumn, To: s.ToDataset, ToCol: s.ToColumn,
			Recipe: s.Recipe, Derived: s.Derived, Kind: s.Kind, Expr: s.Expr, Inner: s.Inner, Note: s.Note,
			ByName: s.ByName,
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

	placed := layout.LayoutColumns(boxes, wires, scale)
	for i, p := range placed.Boxes {
		m := metas[i]
		m.ColPlacedBox = p
		m.Ends = ends[p.ID]
		out.Boxes = append(out.Boxes, m)
	}
	for i := range out.Links {
		out.Links[i].ColPlacedWire = placed.Wires[i]
	}
	for _, p := range placed.Lanes {
		ln := lanes[p.Lane-1]
		out.Lanes = append(out.Lanes, LineageLane{ColPlacedLane: p, Color: ln.Color, Name: ln.Name, Index: ln.Index})
	}
	out.Width, out.Height = placed.Width, placed.Height
	out.Summary = columnsSummary(len(l.Tables), len(l.Links), byName, impasses+len(l.Stops))
	return out
}

func columnsSummary(tables, links, byName, impasses int) string {
	s := plural(tables, "table", "tables") + " · " + plural(links, "lien", "liens")
	if byName > 0 {
		s += " dont ≈ " + strconv.Itoa(byName) + " par le nom"
	}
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
