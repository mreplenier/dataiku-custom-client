package doc

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"dku/internal/dss"
	"dku/internal/layout"
	"dku/internal/model"
)

// Document is a project's documentation, independent of how it is written
// out. It is built once from what was read and rendered as many times as
// there are formats, so that the HTML page and the Markdown files cannot say
// different things about the same project.
type Document struct {
	Title string
	// Key and Instance say which project this is and where it was read; ReadAt
	// when, since a document outlives the flow it describes.
	Key      string
	Instance string
	ReadAt   time.Time
	Fields   []Field
	Intro    []Block
	Sections []Section
}

// Section is a chapter, or a part of one. ID is its anchor, unique in the
// document.
type Section struct {
	ID       string
	Title    string
	Blocks   []Block
	Sections []Section
}

// Block is one piece of a section's body.
type Block interface{ block() }

// Para is a paragraph of prose.
type Para []Inline

// Fields is a short list of labelled values — where a dataset lives, who owns
// the project.
type Fields []Field

// Field is one labelled value.
type Field struct {
	Label string
	Value []Inline
}

// Table is rows under a header. Mono marks the columns that hold identifiers,
// set in the face names are copied from.
type Table struct {
	Head []string
	Mono []bool
	Rows [][][]Inline
}

// Figure is a picture of the flow. Name is the file it is written to when the
// format keeps pictures beside the text; Wide is one too large for a page,
// which the HTML puts behind a disclosure rather than in the reading flow.
//
// Natural is a picture sized to be read at its own size — the map, whose type
// was chosen for it — which a page scrolls rather than shrinks. Any other is
// fitted to the column: a zone a little wider than the text loses a little
// size, not its last column of cards.
type Figure struct {
	Name    string
	SVG     []byte
	Caption string
	Wide    bool
	Natural bool
}

// Note is what the document could not say, said where it would have: a schema
// DSS does not know, a listing that could not be read. It is never folded away
// — a gap the reader does not see is a gap they will fill with a guess.
type Note []Inline

// Quiet is a remark that the expected thing is absent — no description, no
// recipe reads it — set apart from the text but not alarming.
type Quiet []Inline

func (Para) block()   {}
func (Fields) block() {}
func (Table) block()  {}
func (Figure) block() {}
func (Note) block()   {}
func (Quiet) block()  {}

// Inline is a run of text, a link to an anchor of the document when Ref is
// set, the target of such links when Anchor is, and in the mono when it names
// something.
type Inline struct {
	Text   string
	Ref    string
	Anchor string
	Mono   bool
}

func text(s string) Inline                  { return Inline{Text: s} }
func code(s string) Inline                  { return Inline{Text: s, Mono: true} }
func link(s, ref string) Inline             { return Inline{Text: s, Ref: ref, Mono: true} }
func plain(s string) []Inline               { return []Inline{text(s)} }
func para(parts ...Inline) Para             { return Para(parts) }
func field(label string, v ...Inline) Field { return Field{Label: label, Value: v} }

// Input is what a document is built from: everything the client read about
// the project.
type Input struct {
	Project  dss.Project
	Instance string
	ReadAt   time.Time
	Graph    *model.Graph
	Layout   *layout.Result
	// Schemas is the dataset listing's columns; nil when the listing could not
	// be read, which the dictionary then says instead of showing no columns.
	Schemas []dss.DatasetSchema
	// Notes are what the reading could not get, said at the top.
	Notes []string
}

// Build turns what was read into a document: an overview, one chapter per
// zone, the recipes, and the data dictionary.
func Build(in Input) *Document {
	g, res := in.Graph, in.Layout
	d := &Document{
		Title:    in.Project.Name,
		Key:      in.Project.Key,
		Instance: in.Instance,
		ReadAt:   in.ReadAt,
	}
	if d.Key == "" {
		d.Key = g.ProjectKey
	}
	if d.Title == "" {
		d.Title = d.Key
	}
	d.Fields = append(d.Fields, field("Projet", code(d.Key)), field("Instance", text(in.Instance)))
	if owner := in.Project.OwnerName; owner != "" {
		d.Fields = append(d.Fields, field("Propriétaire", text(owner)))
	} else if in.Project.OwnerLogin != "" {
		d.Fields = append(d.Fields, field("Propriétaire", code(in.Project.OwnerLogin)))
	}
	if len(in.Project.Tags) > 0 {
		d.Fields = append(d.Fields, field("Tags", text(strings.Join(in.Project.Tags, ", "))))
	}
	d.Fields = append(d.Fields, field("Lu le", text(frenchDate(in.ReadAt))))
	if desc := strings.TrimSpace(in.Project.Description); desc != "" {
		d.Intro = append(d.Intro, para(text(desc)))
	} else {
		d.Intro = append(d.Intro, Quiet(plain("Le projet n'a pas de description dans DSS.")))
	}
	for _, n := range in.Notes {
		d.Intro = append(d.Intro, Note(plain(n)))
	}

	b := builder{in: in, g: g, res: res, schemas: map[string]dss.DatasetSchema{}}
	for _, s := range in.Schemas {
		b.schemas[s.Name] = s
	}
	d.Sections = append(d.Sections, b.overview())
	if zones := b.zones(); len(zones.Sections) > 0 {
		d.Sections = append(d.Sections, zones)
	}
	d.Sections = append(d.Sections, b.recipes(), b.dictionary())
	return d
}

type builder struct {
	in      Input
	g       *model.Graph
	res     *layout.Result
	schemas map[string]dss.DatasetSchema
}

// overview is the project at a glance: what it holds and its picture — the map
// for a project with zones, the flow itself for one without.
func (b *builder) overview() Section {
	s := Section{ID: "vue-d-ensemble", Title: "Vue d'ensemble"}
	var datasets, recipes, others int
	conns := map[string]int{}
	for _, n := range b.g.Nodes {
		switch {
		case n.Kind == model.KindRecipe:
			recipes++
		case n.Kind == model.KindDataset:
			datasets++
			if !n.Foreign() && n.SubType != "" {
				conns[n.SubType]++
			}
		default:
			others++
		}
	}
	counts := []string{plural(datasets, "dataset"), plural(recipes, "recipe")}
	if others > 0 {
		counts = append(counts, plural(others, "autre objet"))
	}
	if z := namedZones(b.res); z > 0 {
		counts = append(counts, plural(z, "zone"))
	}
	fields := Fields{field("Contenu", text(strings.Join(counts, " · ")))}
	if len(conns) > 0 {
		fields = append(fields, field("Stockage", text(countedKeys(conns))))
	}
	s.Blocks = append(s.Blocks, fields)
	if m := MapSVG(b.res); m != nil {
		s.Blocks = append(s.Blocks,
			Figure{Name: "carte.svg", SVG: m, Caption: "Les zones du projet et ce qui circule entre elles.", Natural: true},
			Figure{Name: "flow.svg", SVG: FlowSVG(b.g, b.res), Caption: "Le flow complet.", Wide: true})
	} else {
		s.Blocks = append(s.Blocks, Figure{Name: "flow.svg", SVG: FlowSVG(b.g, b.res), Caption: "Le flow du projet."})
	}
	return s
}

// zones is one chapter per zone, in reading order: the lanes left to right,
// each from the top down — the order the map is read in.
func (b *builder) zones() Section {
	s := Section{ID: "zones", Title: "Zones"}
	if namedZones(b.res) == 0 {
		return s
	}
	boxes := append([]layout.ZoneBox(nil), b.res.Zones...)
	sort.SliceStable(boxes, func(i, j int) bool {
		if math.Abs(boxes[i].X-boxes[j].X) > 1 {
			return boxes[i].X < boxes[j].X
		}
		return boxes[i].Y < boxes[j].Y
	})
	names := map[string]string{}
	for _, z := range boxes {
		names[z.ID] = zoneName(z)
	}
	// Two zones may make one file name — "Ventes" and "ventes" — and the second
	// picture must not overwrite the first.
	files := map[string]int{}
	fileFor := func(z layout.ZoneBox) string {
		base := "zone-" + fileSlug(zoneName(z))
		files[base]++
		if files[base] > 1 {
			base += fmt.Sprintf("-%d", files[base])
		}
		return base + ".svg"
	}
	for _, z := range boxes {
		sec := Section{ID: zoneAnchor(z.ID), Title: zoneName(z)}
		var from, to []Inline
		for _, l := range b.res.ZoneLinks {
			if l.To == z.ID {
				from = appendList(from, Inline{Text: names[l.From], Ref: zoneAnchor(l.From)}, fmt.Sprintf(" (%d)", l.Count))
			}
			if l.From == z.ID {
				to = appendList(to, Inline{Text: names[l.To], Ref: zoneAnchor(l.To)}, fmt.Sprintf(" (%d)", l.Count))
			}
		}
		rel := Fields{field("Contenu", text(strings.Join(holdParts(z), " · ")))}
		if len(from) > 0 {
			rel = append(rel, Field{Label: "Reçoit de", Value: from})
		}
		if len(to) > 0 {
			rel = append(rel, Field{Label: "Alimente", Value: to})
		}
		sec.Blocks = append(sec.Blocks, rel)
		if z.Empty {
			sec.Blocks = append(sec.Blocks, Quiet(plain("La zone est vide.")))
			s.Sections = append(s.Sections, sec)
			continue
		}
		if svg := ZoneSVG(b.g, b.res, z.ID); svg != nil {
			sec.Blocks = append(sec.Blocks, Figure{Name: fileFor(z), SVG: svg})
		}
		t := Table{Head: []string{"Objet", "Type", "Description"}, Mono: []bool{true, false, false}}
		for _, n := range b.sortedNodes(func(n model.Node) bool { return n.Zone == z.ID && n.Kind != model.KindRecipe }) {
			t.Rows = append(t.Rows, [][]Inline{{b.ref(n)}, plain(b.kindLabel(n)), orDash(description(n))})
		}
		if len(t.Rows) > 0 {
			sec.Blocks = append(sec.Blocks, t)
		}
		s.Sections = append(s.Sections, sec)
	}
	return s
}

// recipes is every recipe with what it reads and what it writes: the flow's
// edges, as a list that can be searched and printed.
func (b *builder) recipes() Section {
	s := Section{ID: "recipes", Title: "Recipes"}
	head := []string{"Recipe", "Opération", "Lit", "Écrit"}
	mono := []bool{true, false, true, true}
	zoned := namedZones(b.res) > 0
	if zoned {
		head = append(head, "Zone")
		mono = append(mono, false)
	}
	t := Table{Head: head, Mono: mono}
	for _, n := range b.sortedNodes(func(n model.Node) bool { return n.Kind == model.KindRecipe }) {
		row := [][]Inline{{anchorText(n.Name, recipeAnchor(n.ID))}, plain(layout.RecipeLabel(n)), b.refs(b.inputs(n.ID)), b.refs(b.outputs(n.ID))}
		if zoned {
			row = append(row, []Inline{{Text: b.zoneLabel(n.Zone), Ref: zoneAnchor(n.Zone)}})
		}
		t.Rows = append(t.Rows, row)
	}
	if len(t.Rows) == 0 {
		s.Blocks = append(s.Blocks, Quiet(plain("Le projet n'a pas de recipe.")))
		return s
	}
	s.Blocks = append(s.Blocks, t)
	return s
}

// dictionary is every dataset of the project: where it lives, what it is for,
// what writes it and reads it, and its columns.
func (b *builder) dictionary() Section {
	s := Section{ID: "dictionnaire", Title: "Dictionnaire de données"}
	if b.in.Schemas == nil {
		s.Blocks = append(s.Blocks, Note(plain("La liste des datasets n'a pas pu être lue : les schémas manquent ci-dessous.")))
	}
	for _, n := range b.sortedNodes(func(n model.Node) bool { return n.Kind == model.KindDataset && !n.Foreign() }) {
		sec := Section{ID: datasetAnchor(n.ID), Title: n.Name}
		var fields Fields
		if n.SubType != "" {
			fields = append(fields, field("Type", text(n.SubType)))
		}
		desc := ""
		for _, d := range n.Details {
			if d.Kind == "prose" {
				desc = d.Value
				continue
			}
			fields = append(fields, field(d.Label, code(d.Value)))
		}
		if b.zoneLabel(n.Zone) != "" && namedZones(b.res) > 0 {
			fields = append(fields, field("Zone", Inline{Text: b.zoneLabel(n.Zone), Ref: zoneAnchor(n.Zone)}))
		}
		if in := b.inputs(n.ID); len(in) > 0 {
			fields = append(fields, Field{Label: "Écrit par", Value: b.refs(in)})
		}
		if out := b.outputs(n.ID); len(out) > 0 {
			fields = append(fields, Field{Label: "Lu par", Value: b.refs(out)})
		}
		if desc != "" {
			sec.Blocks = append(sec.Blocks, para(text(desc)))
		} else {
			sec.Blocks = append(sec.Blocks, Quiet(plain("Pas de description.")))
		}
		sec.Blocks = append(sec.Blocks, fields)
		schema, read := b.schemas[n.Name]
		switch {
		case b.in.Schemas == nil:
		case !read || len(schema.Columns) == 0:
			sec.Blocks = append(sec.Blocks, Note(plain("DSS ne connaît pas le schéma de ce dataset.")))
		default:
			t := Table{Head: []string{"Colonne", "Type", "Commentaire"}, Mono: []bool{true, true, false}}
			documented := 0
			for _, c := range schema.Columns {
				t.Rows = append(t.Rows, [][]Inline{{code(c.Name)}, {code(c.Type)}, orDash(c.Comment)})
				if strings.TrimSpace(c.Comment) != "" {
					documented++
				}
			}
			sec.Blocks = append(sec.Blocks, t)
			switch {
			case documented == 0:
				sec.Blocks = append(sec.Blocks, Quiet(plain("Aucune colonne n'a de commentaire.")))
			case documented < len(schema.Columns):
				verb := "ont"
				if documented == 1 {
					verb = "a"
				}
				sec.Blocks = append(sec.Blocks, Quiet(plain(fmt.Sprintf("%s sur %d %s un commentaire.", plural(documented, "colonne"), len(schema.Columns), verb))))
			}
		}
		s.Sections = append(s.Sections, sec)
	}
	if len(s.Sections) == 0 {
		s.Blocks = append(s.Blocks, Quiet(plain("Le projet n'a pas de dataset.")))
	}
	return s
}

func (b *builder) sortedNodes(keep func(model.Node) bool) []model.Node {
	var out []model.Node
	for _, n := range b.g.Nodes {
		if keep(n) {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(nameOf(out[i])) < strings.ToLower(nameOf(out[j])) })
	return out
}

func (b *builder) inputs(id string) []model.Node {
	var out []model.Node
	for _, e := range b.g.Edges {
		if e.To == id {
			if n, ok := b.g.Node(e.From); ok {
				out = append(out, n)
			}
		}
	}
	return out
}

func (b *builder) outputs(id string) []model.Node {
	var out []model.Node
	for _, e := range b.g.Edges {
		if e.From == id {
			if n, ok := b.g.Node(e.To); ok {
				out = append(out, n)
			}
		}
	}
	return out
}

// ref is a link to an object's entry in the document, or its name alone when
// it has none — an object of another project, a folder.
func (b *builder) ref(n model.Node) Inline {
	name := nameOf(n)
	switch {
	case n.Foreign():
		return code(n.ForeignProject + "." + name)
	case n.Kind == model.KindDataset:
		return link(name, datasetAnchor(n.ID))
	case n.Kind == model.KindRecipe:
		return link(name, recipeAnchor(n.ID))
	}
	return code(name)
}

func (b *builder) refs(ns []model.Node) []Inline {
	var out []Inline
	for _, n := range ns {
		out = appendList(out, b.ref(n), "")
	}
	if len(out) == 0 {
		return plain("—")
	}
	return out
}

func (b *builder) kindLabel(n model.Node) string {
	kind := map[model.NodeKind]string{
		model.KindDataset:              "Dataset",
		model.KindManagedFolder:        "Dossier",
		model.KindSavedModel:           "Modèle",
		model.KindModelEvaluationStore: "Évaluations",
		model.KindStreamingEndpoint:    "Flux",
	}[n.Kind]
	if kind == "" {
		kind = "Objet"
	}
	if n.SubType != "" {
		kind += " · " + n.SubType
	}
	if n.Foreign() {
		kind += " · projet " + n.ForeignProject
	}
	return kind
}

func (b *builder) zoneLabel(id string) string {
	for _, z := range b.res.Zones {
		if z.ID == id {
			return zoneName(z)
		}
	}
	return ""
}

// orDash is a cell that says it is empty rather than looking forgotten.
func orDash(s string) []Inline {
	if strings.TrimSpace(s) == "" {
		return plain("—")
	}
	return plain(s)
}

func description(n model.Node) string {
	for _, d := range n.Details {
		if d.Kind == "prose" {
			return d.Value
		}
	}
	return ""
}

// appendList adds an item to a comma-separated run of inlines, with what
// follows it.
func appendList(list []Inline, item Inline, after string) []Inline {
	if len(list) > 0 {
		list = append(list, text(", "))
	}
	list = append(list, item)
	if after != "" {
		list = append(list, text(after))
	}
	return list
}

// anchorText is a name that is itself the target of links, written as a name.
func anchorText(name, anchor string) Inline { return Inline{Text: name, Mono: true, Anchor: anchor} }

func nameOf(n model.Node) string {
	if n.Name != "" {
		return n.Name
	}
	return n.ID
}

func namedZones(res *layout.Result) int {
	n := 0
	for _, z := range res.Zones {
		if z.ID != "" {
			n++
		}
	}
	return n
}

func countedKeys(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s (%d)", k, m[k])
	}
	return strings.Join(parts, ", ")
}

// Anchors are prefixed by kind: a recipe and a dataset may share a name, and
// a zone may be called like either.
func datasetAnchor(id string) string { return "ds-" + anchorSlug(id) }
func recipeAnchor(id string) string  { return "rc-" + anchorSlug(id) }
func zoneAnchor(id string) string {
	if id == "" {
		return "zone-defaut"
	}
	return "zone-" + anchorSlug(id)
}

// anchorSlug keeps what an id attribute and a Markdown link both accept.
func anchorSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return b.String()
}

// fileSlug is a zone's name as a file name: readable, accents and all, and
// nothing a file system or a URL would choke on.
func fileSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || r == '#' || r == '%' || r <= ' ' {
			if !dash {
				b.WriteRune('-')
			}
			dash = true
			continue
		}
		b.WriteRune(r)
		dash = false
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "zone"
	}
	return out
}

var frenchMonths = []string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

func frenchDate(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return fmt.Sprintf("%d %s %d à %02d:%02d", t.Day(), frenchMonths[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}
