// Package doc turns a project into documentation: pictures of its flow, and
// the documents built around them.
//
// Everything here works on what the client has already read and laid out —
// the graph, the layout's final coordinates — and produces finished files. A
// document opened from a disk, a wiki or a Git forge has no page to compute
// anything in, so nothing is left for a browser to work out.
package doc

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"dku/internal/layout"
	"dku/internal/model"
)

// The card's geometry, as flow.js draws it (CARD, RECIPE, ZONE_RADIUS there).
// A picture of the flow that drew its cards differently would be a second
// vocabulary to learn for the same objects.
const (
	cardRadius  = 8.0
	cardIcon    = 26.0
	cardIconX   = 10.0
	cardTextX   = 46.0
	recipeDotX  = 15.0
	recipeTextX = 25.0
	zoneRadius  = 12.0
	zoneTitle   = 15.0 // ZONE_LABEL.SIZE: the zone's name above its box
	laneFont    = 11.0
	monoAdvance = 0.61 // layout.MonoWidth's em
	pad         = 24.0
)

// style is the picture's palette: app.css's tokens, copied, because a file
// opened from a disk or a Git forge has no stylesheet to read them from. Both
// themes are in it, chosen by the viewer's own preference — an SVG shown as an
// image still honours prefers-color-scheme — and print is always the light one,
// since paper is white whatever the screen was.
const style = `
.g{` + svgLight + `}
@media screen and (prefers-color-scheme:dark){.g{` + svgDark + `}}
.g text{font-family:Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;dominant-baseline:middle}
.g .ground{fill:var(--bg)}.g .zg{fill:var(--zone)}
.g .zone{fill:var(--zone);stroke:var(--border);stroke-width:1}
.g .zone.empty{stroke-dasharray:6 4}
.g .zone.map{fill:var(--panel)}
.g .zt{font-size:15px;font-weight:600;fill:var(--text-dim);dominant-baseline:alphabetic}
.g .zc{font-size:13px;font-weight:600;fill:var(--text);dominant-baseline:alphabetic}
.g .zs{font-family:"JetBrains Mono","SF Mono","Cascadia Mono",Consolas,monospace;fill:var(--text-faint);dominant-baseline:alphabetic}
.g .lane{font-size:11px;font-weight:600;letter-spacing:.66px;fill:var(--text-dim);dominant-baseline:alphabetic}
.g .lc{fill:var(--text-faint)}
.g .e{fill:none;stroke:var(--edge);stroke-width:1}
.g .zl{fill:none;stroke:var(--edge);stroke-width:1.5;stroke-linecap:round}
.g .c{fill:var(--card);stroke:var(--card-edge);stroke-width:1}
.g .c.foreign{stroke-dasharray:4 3}
.g .chip{fill:var(--card);stroke:var(--border-strong);stroke-width:1}
.g .px{fill:none;stroke:var(--border-strong);stroke-width:1;stroke-dasharray:1.5 3}
.g .n{font-family:"JetBrains Mono","SF Mono","Cascadia Mono",Consolas,monospace;font-size:12px;font-weight:500;fill:var(--text)}
.g .pn{fill:var(--text-dim)}
.g .s{font-size:12px;fill:var(--text-faint)}
.g .op{font-size:12px;font-weight:500;fill:var(--text-dim)}
.g .i{fill:none;stroke-width:1.2;stroke-linejoin:round;stroke-linecap:round}
.g .dataset{--k:var(--k-dataset)}.g .recipe{--k:var(--k-recipe)}.g .managed_folder{--k:var(--k-folder)}
.g .saved_model,.g .model_evaluation_store{--k:var(--k-model)}.g .streaming_endpoint{--k:var(--k-streaming)}
.g .unknown,.g .proxy{--k:var(--k-unknown)}
.g .ib{fill:var(--k);fill-opacity:.13}.g .proxy .ib{fill-opacity:.1}
.g .i{stroke:var(--k)}.g .dot{fill:var(--k)}
`

// svgLight and svgDark are the pictures' two palettes. Exported to the page
// that embeds them, so that a theme chosen on the page — not only the one the
// system prefers — reaches the pictures too.
const (
	svgLight = "--bg:#fafafa;--zone:rgb(243,243,243);--panel:#ffffff;--card:#ffffff;--edge:rgba(0,0,0,.16);--card-edge:rgba(0,0,0,.10);--border:rgba(0,0,0,.09);--border-strong:rgba(0,0,0,.17);--text:#16181d;--text-dim:#5f636b;--text-faint:#70757e;--k-dataset:#2563c9;--k-recipe:#b3730f;--k-folder:#6f48c4;--k-model:#157560;--k-streaming:#c23a62;--k-unknown:#6b7078"
	svgDark  = "--bg:#0e0f11;--zone:rgb(21,22,24);--panel:#1a1b1f;--card:#232429;--edge:rgba(255,255,255,.12);--card-edge:rgba(255,255,255,.12);--border:rgba(255,255,255,.09);--border-strong:rgba(255,255,255,.16);--text:#ececef;--text-dim:#9b9fa8;--text-faint:#71757e;--k-dataset:#5b9bff;--k-recipe:#ecb24f;--k-folder:#a48bf0;--k-model:#4cc9a6;--k-streaming:#ef7a9a;--k-unknown:#9b9fa8"
)

// FlowSVG is the whole flow of a project as one picture: zones, the links
// between them, every object and every dependency inside a zone, exactly where
// the client's own canvas puts them.
func FlowSVG(g *model.Graph, res *layout.Result) []byte {
	p := newPicture(g, res)
	p.above = zoneTitle * 1.6
	box := p.bounds()
	p.open(box, box.w)
	p.lanes()
	for _, z := range res.Zones {
		p.zoneBox(z)
	}
	for _, l := range res.ZoneLinks {
		p.zoneLink(l)
	}
	p.edges(func(e layout.Edge) bool { return !e.Cross }, "")
	p.cards(func(n layout.Node) bool { return true }, "")
	return p.close()
}

// ZoneSVG is one zone's flow on its own: its box, its objects, and the objects
// of other zones its recipes read or write, drawn where the zone's own layout
// put them. Nil when the layout has no box for the zone.
//
// It is a crop of the project's layout rather than a layout of the zone alone,
// so that a zone looks the same in its chapter as it does in the whole picture
// and in the client — the reader who goes from one to the other finds the same
// shape.
func ZoneSVG(g *model.Graph, res *layout.Result, zone string) []byte {
	var z *layout.ZoneBox
	for i := range res.Zones {
		if res.Zones[i].ID == zone {
			z = &res.Zones[i]
		}
	}
	if z == nil {
		return nil
	}
	p := newPicture(g, res)
	inside := func(id string) bool {
		n, ok := g.Node(id)
		return ok && n.Zone == z.ID
	}
	// The picture is the zone: its ground is the zone's own, with no box
	// drawn on it. A box inside the frame a page puts round a figure was a
	// second border saying the same thing.
	p.ground = "zone"
	p.open(rect{z.X, z.Y, z.W, z.H}.grow(pad), z.W+2*pad)
	p.edges(func(e layout.Edge) bool { return !e.Cross && inside(e.From) && inside(e.To) }, z.ID)
	p.cards(func(n layout.Node) bool { return inside(n.ID) }, z.ID)
	return p.close()
}

// MapSVG is the project seen from above: one card per zone, saying what it
// holds, and one link for everything running between two zones. Nil for a
// project without zones, whose map would be its flow.
//
// It is what the client shows pulled all the way back, and what a document
// opens on: on a project of fifty zones, the whole flow printed on one page is
// a grey texture, and the map is the part of it a reader can take in.
func MapSVG(res *layout.Result) []byte {
	if len(res.Zones) == 0 {
		return nil
	}
	p := newPicture(nil, res)
	// The type is sized for the picture as it will be seen — a page's width —
	// and not for the flow units the boxes are measured in, which on a large
	// project would make the names specks on cards the size of a thumbnail.
	// A page is not always enough: fifty zones across 960 pixels are cards too
	// short to hold a name. So the low cards set a floor, as they set the
	// title's size in flow.js — the lower fifth rather than the very shortest,
	// or one sliver would blow the whole map up for its sake — and a large
	// project gets a map wider than a page rather than one nobody can read.
	scale := math.Min(1, mapWidth/(res.Width+2*pad))
	var heights []float64
	for _, z := range res.Zones {
		if !z.Empty {
			heights = append(heights, z.H)
		}
	}
	if len(heights) > 0 {
		sort.Float64s(heights)
		scale = math.Min(1, math.Max(scale, mapCardMin/heights[len(heights)/5]))
	}
	p.unit = 1 / scale
	box := p.bounds()
	p.open(box, box.w*scale)
	p.lanes()
	// The links go under the cards: a link crossing a card on its way to a
	// zone further on would otherwise run through that card's name.
	for _, l := range res.ZoneLinks {
		p.zoneLink(l)
	}
	for _, z := range res.Zones {
		// A zone of the map leads to its chapter, on a page that follows it.
		fmt.Fprintf(&p.b, `<g data-ref="%s"><title>%s</title>`, zoneAnchor(z.ID), esc(zoneName(z)))
		p.zoneCard(z, scale)
		p.b.WriteString("</g>")
	}
	return p.close()
}

// mapWidth is the width a map is drawn for: about a page, or a column of a
// wiki. The SVG still scales, but its type is chosen to be read at this size.
const mapWidth = 960.0

// mapCardMin is the height, as shown, below which a zone card cannot hold its
// name and what it holds.
const mapCardMin = 56.0

type rect struct{ x, y, w, h float64 }

func (r rect) union(o rect) rect {
	x0, y0 := math.Min(r.x, o.x), math.Min(r.y, o.y)
	x1, y1 := math.Max(r.x+r.w, o.x+o.w), math.Max(r.y+r.h, o.y+o.h)
	return rect{x0, y0, x1 - x0, y1 - y0}
}

func (r rect) grow(d float64) rect { return rect{r.x - d, r.y - d, r.w + 2*d, r.h + 2*d} }

type picture struct {
	g   *model.Graph
	res *layout.Result
	b   strings.Builder

	// unit is how many flow units a pixel of the picture as shown is, for
	// what is sized to be read rather than to fit the flow: the lane headers.
	unit float64
	// above is the room the zones' names take over their boxes.
	above float64
	// ground is the token the picture's background is painted with.
	ground string
}

func newPicture(g *model.Graph, res *layout.Result) *picture {
	return &picture{g: g, res: res, unit: 1}
}

// bounds is everything the picture draws, with its margin.
func (p *picture) bounds() rect {
	box := rect{0, 0, p.res.Width, p.res.Height}
	for _, z := range p.res.Zones {
		box = box.union(rect{z.X, z.Y - p.above, z.W, z.H + p.above})
	}
	for _, h := range p.laneHeads() {
		box = box.union(rect{h.x, h.y - laneFont*p.unit*1.2, 1, 1})
	}
	return box.grow(pad * p.unit)
}

// open starts the picture on box, shown width wide: a flow at its own size, so
// that its cards are as legible as on the canvas, and a map at the size its
// type was chosen for.
func (p *picture) open(box rect, width float64) {
	fmt.Fprintf(&p.b, `<svg xmlns="http://www.w3.org/2000/svg" class="g" viewBox="%s %s %s %s" width="%s" height="%s">`,
		num(box.x), num(box.y), num(box.w), num(box.h), num(width), num(box.h*width/box.w))
	p.b.WriteString("<style>")
	p.b.WriteString(style)
	p.b.WriteString("</style>")
	ground := "ground"
	if p.ground == "zone" {
		ground = "ground zg"
	}
	fmt.Fprintf(&p.b, `<rect class="%s" x="%s" y="%s" width="%s" height="%s"/>`, ground, num(box.x), num(box.y), num(box.w), num(box.h))
}

func (p *picture) close() []byte {
	p.b.WriteString("</svg>\n")
	return []byte(p.b.String())
}

type laneHead struct {
	x, y, w float64
	lane    layout.Lane
	index   int
}

// laneHeads places each lane's header above the highest box in it, which is
// where flow.js writes it when nothing is scrolled under the top bar.
func (p *picture) laneHeads() []laneHead {
	var heads []laneHead
	for i, l := range p.res.Lanes {
		top := math.Inf(1)
		for _, z := range p.res.Zones {
			if !z.Empty && z.X >= l.X-1 && z.X+z.W <= l.X+l.W+1 {
				top = math.Min(top, z.Y)
			}
		}
		if math.IsInf(top, 1) {
			top = l.Y
		}
		w := l.W
		if i+1 < len(p.res.Lanes) {
			w = p.res.Lanes[i+1].X - l.X - 16*p.unit
		}
		heads = append(heads, laneHead{x: l.X, y: top - p.above - laneFont*p.unit*1.4, w: w, lane: l, index: i})
	}
	return heads
}

func (p *picture) lanes() {
	for _, h := range p.laneHeads() {
		name := h.lane.Name
		if name == "" {
			name = fmt.Sprintf("Étape %d", h.lane.Index+1)
		}
		label := strings.ToUpper(name)
		count := strconv.Itoa(h.lane.Zones)
		u, size := p.unit, laneFont*p.unit
		room := h.w - 14*u
		fit := truncateEnd(label, room-textWidth(count, size)-12*u, func(s string) float64 { return textWidth(s, size) * 1.08 })
		fill := h.lane.Color
		if fill == "" {
			fill = "var(--text-faint)"
		}
		fmt.Fprintf(&p.b, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s"/>`,
			num(h.x), num(h.y-size*0.36-3*u), num(6*u), num(6*u), num(1.5*u), attr(fill))
		fmt.Fprintf(&p.b, `<text class="lane" x="%s" y="%s" style="font-size:%spx;letter-spacing:%spx">%s`,
			num(h.x+14*u), num(h.y), num(size), num(0.66*u), esc(fit))
		if fit == label {
			fmt.Fprintf(&p.b, `<tspan class="lc" dx="%s">%s</tspan>`, num(12*u), count)
		}
		p.b.WriteString("</text>")
	}
}

// zoneBox is a zone as the flow shows it: a box holding its cards, its name
// above it after a swatch of its colour.
func (p *picture) zoneBox(z layout.ZoneBox) {
	cls := "zone"
	if z.Empty {
		cls += " empty"
	}
	fmt.Fprintf(&p.b, `<rect class="%s" x="%s" y="%s" width="%s" height="%s" rx="%s"/>`,
		cls, num(z.X), num(z.Y), num(z.W), num(z.H), num(zoneRadius))
	name := zoneName(z)
	dot := zoneTitle * 0.42
	base := z.Y - zoneTitle*0.45
	x := z.X + math.Min(zoneTitle, z.W*0.1)
	fill := z.Color
	if fill == "" {
		fill = "var(--text-faint)"
	}
	fmt.Fprintf(&p.b, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s"/>`,
		num(x), num(base-dot), num(dot), num(dot), num(dot/3), attr(fill))
	tx := x + dot*1.8
	fit := truncateEnd(name, z.X+z.W-tx, func(s string) float64 { return textWidth(s, zoneTitle) * 1.04 })
	fmt.Fprintf(&p.b, `<text class="zt" x="%s" y="%s">%s</text>`, num(tx), num(base), esc(fit))
}

// zoneCard is a zone as the map shows it: its box, with its name and what it
// holds written inside.
func (p *picture) zoneCard(z layout.ZoneBox, scale float64) {
	cls := "zone map"
	if z.Empty {
		cls += " empty"
	}
	r := math.Max(zoneRadius, 7/scale)
	fmt.Fprintf(&p.b, `<rect class="%s" x="%s" y="%s" width="%s" height="%s" rx="%s"/>`,
		cls, num(z.X), num(z.Y), num(z.W), num(z.H), num(r))
	size := math.Min(13/scale, z.H*0.22)
	if size*scale < 4 {
		return
	}
	pad := math.Min(size, math.Min(z.W*0.1, z.H*0.2))
	dot := size * 0.42
	base := z.Y + pad + size*0.85
	x := z.X + pad
	fill := z.Color
	if fill == "" {
		fill = "var(--text-faint)"
	}
	fmt.Fprintf(&p.b, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s"/>`,
		num(x), num(base-dot), num(dot), num(dot), num(dot/3), attr(fill))
	tx := x + dot*1.8
	room := z.X + z.W - pad - tx
	fit := truncateEnd(zoneName(z), room, func(s string) float64 { return textWidth(s, size) * 1.04 })
	fmt.Fprintf(&p.b, `<text class="zc" x="%s" y="%s" style="font-size:%spx">%s</text>`, num(tx), num(base), num(size), esc(fit))
	if z.H*scale < 38 {
		return
	}
	sub := size * 0.85
	line := strings.Join(holdParts(z), " · ")
	fit = truncateEnd(line, room, func(s string) float64 { return monoWidth(s, sub) })
	fmt.Fprintf(&p.b, `<text class="zs" x="%s" y="%s" style="font-size:%spx">%s</text>`,
		num(tx), num(base+sub*1.6), num(sub), esc(fit))
}

// holdParts is what a zone holds, worded as the client's zone cards word it
// (zoneHoldParts in flow.js).
func holdParts(z layout.ZoneBox) []string {
	if z.Empty {
		return []string{"zone vide"}
	}
	var parts []string
	if z.Datasets > 0 {
		parts = append(parts, plural(z.Datasets, "dataset"))
	}
	if z.Recipes > 0 {
		parts = append(parts, plural(z.Recipes, "recipe"))
	}
	if z.Others > 0 {
		parts = append(parts, plural(z.Others, "objet"))
	}
	return parts
}

func plural(n int, word string) string {
	if n > 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}

func zoneName(z layout.ZoneBox) string {
	if z.Name != "" {
		return z.Name
	}
	if z.ID == "" {
		return "Zone par défaut"
	}
	return z.ID
}

// zoneLink is everything one zone sends another, as one S-curve between their
// boxes: vertical when the two are stacked in a column, horizontal otherwise
// (zoneLinkCurves in flow.js).
func (p *picture) zoneLink(l layout.ZoneLink) {
	pts := l.Points
	if len(pts) < 2 {
		return
	}
	vertical := math.Abs(pts[len(pts)-1].X-pts[0].X) < 1
	var d strings.Builder
	fmt.Fprintf(&d, "M%s %s", num(pts[0].X), num(pts[0].Y))
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if vertical {
			my := (a.Y + b.Y) / 2
			fmt.Fprintf(&d, "C%s %s %s %s %s %s", num(a.X), num(my), num(b.X), num(my), num(b.X), num(b.Y))
		} else {
			mx := (a.X + b.X) / 2
			fmt.Fprintf(&d, "C%s %s %s %s %s %s", num(mx), num(a.Y), num(mx), num(b.Y), num(b.X), num(b.Y))
		}
	}
	width := ""
	if p.unit != 1 {
		width = fmt.Sprintf(` style="stroke-width:%s"`, num(1.5*p.unit))
	}
	fmt.Fprintf(&p.b, `<path class="zl" d="%s"%s><title>%s</title></path>`, d.String(), width, esc(plural(l.Count, "dépendance")))
}

// edges draws the dependencies the filter keeps, and the proxies' own wiring
// in the zone given ("" with an empty filter zone means every proxy).
func (p *picture) edges(keep func(layout.Edge) bool, zone string) {
	var d strings.Builder
	trace := func(pts []layout.Point) {
		if len(pts) < 2 {
			return
		}
		fmt.Fprintf(&d, "M%s %s", num(pts[0].X), num(pts[0].Y))
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			mx := (a.X + b.X) / 2
			fmt.Fprintf(&d, "C%s %s %s %s %s %s", num(mx), num(a.Y), num(mx), num(b.Y), num(b.X), num(b.Y))
		}
	}
	for _, e := range p.res.Edges {
		if keep(e) {
			trace(e.Points)
		}
	}
	for _, px := range p.proxies(zone) {
		for _, e := range px.Edges {
			trace(e.Points)
		}
	}
	if d.Len() > 0 {
		fmt.Fprintf(&p.b, `<path class="e" d="%s"/>`, d.String())
	}
}

// proxies are the stand-ins drawn in a zone; every one when zone is "" and the
// picture is the whole flow — which is the only case an empty zone is asked
// for, since the default zone's own box is cropped by ID like any other.
func (p *picture) proxies(zone string) []layout.Proxy {
	var out []layout.Proxy
	for _, px := range p.res.Proxies {
		if zone == "" || px.Zone == zone {
			out = append(out, px)
		}
	}
	return out
}

func (p *picture) cards(keep func(layout.Node) bool, zone string) {
	for _, ln := range p.res.Nodes {
		if !keep(ln) {
			continue
		}
		n, _ := p.g.Node(ln.ID)
		if n.Kind == model.KindRecipe {
			p.chip(ln, n)
		} else {
			p.card(ln.X, ln.Y, ln.W, ln.H, n, false, "")
		}
	}
	for _, px := range p.proxies(zone) {
		n, ok := p.g.Node(px.Of)
		if !ok {
			n = model.Node{ID: px.Of, Name: px.Of}
		}
		where := "dans la zone par défaut"
		if zn, ok := p.g.Zone(n.Zone); ok && zn.Name != "" {
			where = "dans " + zn.Name
		} else if n.Zone != "" {
			where = "dans " + n.Zone
		}
		p.card(px.X, px.Y, px.W, px.H, n, true, where)
	}
}

// card is a dataset, a folder, a model: what the project holds, carrying its
// name and, under it, where it lives.
func (p *picture) card(x, y, w, h float64, n model.Node, proxy bool, sub string) {
	kind := n.Kind.String()
	if proxy {
		kind = "proxy"
	}
	name := n.Name
	if name == "" {
		name = n.ID
	}
	if !proxy {
		sub = n.SubType
	}
	fmt.Fprintf(&p.b, `<g class="%s"%s><title>%s</title>`, kind, refAttr(n), esc(title(n)))
	cls := "c"
	switch {
	case proxy:
		cls = "px"
	case n.Foreign():
		cls += " foreign"
	}
	fmt.Fprintf(&p.b, `<rect class="%s" x="%s" y="%s" width="%s" height="%s" rx="%s"/>`,
		cls, num(x), num(y), num(w), num(h), num(cardRadius))
	ix, iy := x+cardIconX, y+(h-cardIcon)/2
	fmt.Fprintf(&p.b, `<rect class="ib" x="%s" y="%s" width="%s" height="%s" rx="6"/>`, num(ix), num(iy), num(cardIcon), num(cardIcon))
	fmt.Fprintf(&p.b, `<path class="i" d="%s"/>`, kindIcon(kind, ix+cardIcon/2, iy+cardIcon/2))
	room := w - cardTextX - 14
	label := truncateMiddle(name, room)
	nameCls := "n"
	if proxy {
		nameCls += " pn"
	}
	tx := x + cardTextX
	if sub != "" {
		fmt.Fprintf(&p.b, `<text class="%s" x="%s" y="%s">%s</text>`, nameCls, num(tx), num(y+h/2-7), esc(label))
		fit := truncateEnd(sub, room, func(s string) float64 { return textWidth(s, 12) })
		fmt.Fprintf(&p.b, `<text class="s" x="%s" y="%s">%s</text>`, num(tx), num(y+h/2+8), esc(fit))
	} else {
		fmt.Fprintf(&p.b, `<text class="%s" x="%s" y="%s">%s</text>`, nameCls, num(tx), num(y+h/2), esc(label))
	}
	p.b.WriteString("</g>")
}

// chip is a recipe: something done between two datasets, which says what is
// done rather than repeating the name of what it writes.
func (p *picture) chip(ln layout.Node, n model.Node) {
	fmt.Fprintf(&p.b, `<g class="recipe"%s><title>%s</title>`, refAttr(n), esc(title(n)))
	fmt.Fprintf(&p.b, `<rect class="chip" x="%s" y="%s" width="%s" height="%s" rx="%s"/>`,
		num(ln.X), num(ln.Y), num(ln.W), num(ln.H), num(ln.H/2))
	fmt.Fprintf(&p.b, `<circle class="dot" cx="%s" cy="%s" r="3.2"/>`, num(ln.X+recipeDotX), num(ln.Y+ln.H/2))
	label := truncateEnd(layout.RecipeLabel(n), ln.W-recipeTextX-12, func(s string) float64 { return textWidth(s, 12) })
	fmt.Fprintf(&p.b, `<text class="op" x="%s" y="%s">%s</text>`, num(ln.X+recipeTextX), num(ln.Y+ln.H/2+0.5), esc(label))
	p.b.WriteString("</g>")
}

// refAttr names the document entry a card stands for, so that a page showing
// the picture can lead from the card to it. A standalone file has nothing to
// follow and ignores it.
func refAttr(n model.Node) string {
	if r := nodeRef(n); r != "" {
		return ` data-ref="` + r + `"`
	}
	return ""
}

// title is what a card says when hovered in a browser: its whole name, which
// the card may have had to cut, and what it is.
func title(n model.Node) string {
	name := n.Name
	if name == "" {
		name = n.ID
	}
	parts := []string{name}
	if n.SubType != "" {
		parts = append(parts, n.SubType)
	}
	if n.ForeignProject != "" {
		parts = append(parts, "projet "+n.ForeignProject)
	}
	return strings.Join(parts, " · ")
}

// kindIcon is flow.js's kindIcon as a path.
func kindIcon(kind string, cx, cy float64) string {
	f := func(format string, xs ...float64) string {
		args := make([]any, len(xs))
		for i, v := range xs {
			args[i] = num(v)
		}
		return fmt.Sprintf(format, args...)
	}
	switch kind {
	case "dataset":
		return f("M%s %sh8a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2v-6a2 2 0 0 1 2-2zM%s %sh12M%s %sv6.5",
			cx-4, cy-5, cx-6, cy-1.5, cx-2, cy-1.5)
	case "managed_folder":
		return f("M%s %sV%sH%sL%s %sH%sV%sZ", cx-6, cy+5, cy-5, cx-1.5, cx, cy-3, cx+6, cy+5)
	case "saved_model":
		return f("M%s %sL%s %sL%s %sL%s %sZ", cx, cy-6, cx+6, cy, cx, cy+6, cx-6, cy)
	case "model_evaluation_store":
		return f("M%s %sV%sM%s %sV%sM%s %sV%s", cx-5, cy+5, cy+1, cx, cy+5, cy-5, cx+5, cy+5, cy-2)
	case "streaming_endpoint":
		return f("M%s %sC%s %s %s %s %s %sH%s", cx-6, cy, cx-3, cy-6, cx, cy+6, cx+3, cy, cx+6)
	case "proxy":
		return f("M%s %sH%sM%s %sL%s %sL%s %sM%s %sV%s", cx-5, cy, cx+2, cx-1, cy-3, cx+2, cy, cx-1, cy+3, cx+5, cy-5, cy+5)
	}
	return f("M%s %sa5 5 0 1 0 10 0a5 5 0 1 0-10 0", cx-5, cy)
}

// textWidth is the interface face's width at a size, from the layout's table
// (measured at 12 px).
func textWidth(s string, size float64) float64 {
	return layout.LabelWidth(s, 1) * size / 12
}

func monoWidth(s string, size float64) float64 {
	return float64(utf8.RuneCountInString(s)) * size * monoAdvance
}

// truncateMiddle cuts a name in its middle, keeping both ends: the end of a
// dataset's name carries more than its start, which it shares with everything
// around it (truncateMiddle in flow.js).
func truncateMiddle(s string, room float64) string {
	r := []rune(s)
	fits := int(room/(12*monoAdvance) + 1e-9)
	if len(r) <= fits {
		return s
	}
	if fits < 2 {
		return "…"
	}
	head := (fits - 1) / 2
	tail := fits - 1 - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func truncateEnd(s string, room float64, width func(string) float64) string {
	if width(s) <= room {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		m := (lo + hi + 1) / 2
		if width(string(r[:m])+"…") <= room {
			lo = m
		} else {
			hi = m - 1
		}
	}
	if lo == 0 {
		return ""
	}
	return string(r[:lo]) + "…"
}

// num writes a coordinate at a tenth of a unit: finer is invisible, and on a
// project of a thousand objects it is a third of the file.
func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func esc(s string) string { return xmlEscaper.Replace(s) }

// attr is a colour from DSS or a token, checked before it goes into an
// attribute: a zone's colour is whatever its author typed.
func attr(s string) string {
	if strings.HasPrefix(s, "var(--") {
		return s
	}
	if len(s) == 7 && s[0] == '#' {
		if _, err := strconv.ParseUint(s[1:], 16, 32); err == nil {
			return s
		}
	}
	return "var(--text-faint)"
}
