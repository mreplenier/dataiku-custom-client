package doc

import (
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
)

// Font is a face the HTML page carries inside itself.
type Font struct {
	Family string
	Weight string // "400", or a range such as "100 900" for a variable face
	// Range is the face's unicode-range, for a family split into subsets;
	// empty for one that covers everything.
	Range string
	WOFF2 []byte
}

// HTML writes the document as one page that needs nothing beside it: the
// pictures inline, the styles, the faces and its few lines of script
// embedded. It is what gets mailed, attached to a ticket or archived, and a
// page that loads anything from somewhere stops looking like itself the day
// that somewhere moves.
//
// The faces are the client's own, passed in by the caller, because the cards
// in the pictures were sized for them: drawn in a fallback, the longest names
// run past their cards.
func (d *Document) HTML(fonts []Font) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"fr\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1">` + "\n")
	b.WriteString(`<meta name="generator" content="dku">` + "\n")
	fmt.Fprintf(&b, "<title>%s · documentation</title>\n", esc(d.Title))
	// The theme is set before anything paints, so that a reader who chose dark
	// does not get a flash of white on every visit.
	b.WriteString("<script>try{var t=localStorage.getItem(\"dku-doc-theme\");if(t)document.documentElement.dataset.theme=t}catch(e){}</script>\n")
	b.WriteString("<style>\n")
	for _, f := range fonts {
		fmt.Fprintf(&b, "@font-face{font-family:%q;font-weight:%s;font-style:normal;font-display:swap;src:url(data:font/woff2;base64,%s) format(\"woff2\")",
			f.Family, f.Weight, base64.StdEncoding.EncodeToString(f.WOFF2))
		if f.Range != "" {
			fmt.Fprintf(&b, ";unicode-range:%s", f.Range)
		}
		b.WriteString("}\n")
	}
	b.WriteString(pageStyle)
	// A theme chosen on the page outranks the pictures' own media query.
	fmt.Fprintf(&b, ":root[data-theme=light] .g{%s}\n:root[data-theme=dark] .g{%s}\n", svgLight, svgDark)
	b.WriteString("@media print{:root .g{" + svgLight + "}}\n")
	b.WriteString("</style>\n</head>\n<body>\n")

	d.writeTOC(&b)
	b.WriteString("<main>\n")
	d.writeHero(&b)
	for i, s := range d.Sections {
		writeChapter(&b, s, i+1)
	}
	fmt.Fprintf(&b, `<footer><span>Écrit par <b>dku</b> à partir de %s, le %s.</span><a href="#top">Haut de page ↑</a></footer>`,
		esc(d.Instance), esc(frenchDate(d.ReadAt)))
	b.WriteString("\n</main>\n")
	b.WriteString(themeButton)
	b.WriteString(viewer)
	b.WriteString("<script>\n" + pageScript + "</script>\n</body>\n</html>\n")
	return []byte(b.String())
}

func (d *Document) writeTOC(b *strings.Builder) {
	b.WriteString(`<nav class="toc" aria-label="Sommaire">`)
	fmt.Fprintf(b, `<a class="toc-project" href="#top"><span class="mark">%s</span><span><b>%s</b><small>%s</small></span></a>`,
		markGlyph, esc(d.Title), esc(d.Key))
	b.WriteString(`<label class="toc-filter"><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M10.5 10.5 14 14" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg>`)
	b.WriteString(`<input id="toc-q" type="search" placeholder="Dataset, colonne, recipe…" autocomplete="off" spellcheck="false" aria-label="Rechercher dans la documentation"><kbd>/</kbd></label>`)
	b.WriteString(`<ol class="toc-list">`)
	for i, s := range d.Sections {
		fmt.Fprintf(b, `<li><a href="#%s"><span class="n">%02d</span><span class="t">%s</span>`, s.ID, i+1, esc(s.Title))
		if s.Count > 0 {
			fmt.Fprintf(b, `<span class="c">%d</span>`, s.Count)
		}
		b.WriteString("</a>")
		if len(s.Sections) > 0 {
			b.WriteString(`<ol>`)
			for _, sub := range s.Sections {
				fmt.Fprintf(b, `<li><a href="#%s" data-q="%s">`, sub.ID, esc(strings.ToLower(sub.Title)))
				if sub.Kind == "zone" {
					fmt.Fprintf(b, `<i class="sw" style="%s"></i>`, swatchStyle(sub.Swatch))
				}
				fmt.Fprintf(b, `<span class="t">%s</span></a></li>`, esc(sub.Title))
			}
			b.WriteString("</ol>")
		}
		b.WriteString("</li>")
	}
	// The hits are filled by the script as the reader types: the recipes and
	// the columns, which the contents do not list.
	b.WriteString(`</ol><div class="toc-hits" hidden></div><p class="toc-none" hidden>Rien ne correspond.</p></nav>` + "\n")
}

func (d *Document) writeHero(b *strings.Builder) {
	b.WriteString(`<header id="top" class="hero">`)
	fmt.Fprintf(b, `<p class="eyebrow"><span>Documentation du projet</span><code>%s</code></p>`, esc(d.Key))
	fmt.Fprintf(b, `<h1>%s</h1>`, esc(d.Title))
	if d.Description != "" {
		fmt.Fprintf(b, `<p class="lede">%s</p>`, esc(d.Description))
	} else {
		b.WriteString(`<p class="lede quiet">Le projet n'a pas de description dans DSS.</p>`)
	}
	b.WriteString(`<div class="meta">`)
	meta := []string{"Instance <b>" + esc(d.Instance) + "</b>"}
	if d.Owner != "" {
		meta = append(meta, "Propriétaire <b>"+esc(d.Owner)+"</b>")
	}
	meta = append(meta, "Lu le <b>"+esc(frenchDate(d.ReadAt))+"</b>")
	b.WriteString(`<span>` + strings.Join(meta, `</span><span>`) + `</span>`)
	for _, t := range d.Tags {
		fmt.Fprintf(b, `<span class="tag">%s</span>`, esc(t))
	}
	b.WriteString("</div>")
	for _, n := range d.Notes {
		writeBlock(b, Note(plain(n)))
	}
	if len(d.Stats) > 0 {
		b.WriteString(`<div class="stats">`)
		for _, s := range d.Stats {
			cls := "stat"
			if s.HasRatio {
				cls += " ratio"
			}
			tag := "div"
			if s.Ref != "" {
				tag = "a"
				fmt.Fprintf(b, `<a class="%s" href="#%s"`, cls, s.Ref)
				if s.Gap != "" {
					fmt.Fprintf(b, ` data-gap="%s" title="Voir ce qui reste à documenter"`, s.Gap)
				}
				b.WriteString(">")
			} else {
				fmt.Fprintf(b, `<div class="%s">`, cls)
			}
			fmt.Fprintf(b, `<span class="v">%s</span><span class="l">%s</span>`, esc(s.Value), esc(s.Label))
			if s.HasRatio {
				fmt.Fprintf(b, `<span class="bar" style="--p:%s%%"><span></span></span><span class="s">%s</span>`, num(s.Ratio*100), esc(s.Sub))
			}
			fmt.Fprintf(b, "</%s>", tag)
		}
		b.WriteString("</div>")
	}
	b.WriteString("</header>\n")
}

func writeChapter(b *strings.Builder, s Section, n int) {
	fmt.Fprintf(b, `<section id="%s" class="chapter">`, s.ID)
	fmt.Fprintf(b, `<h2><span class="n">%02d</span><a class="self" href="#%s">%s</a>`, n, s.ID, esc(s.Title))
	if s.Count > 0 {
		fmt.Fprintf(b, `<span class="c">%d</span>`, s.Count)
	}
	b.WriteString("</h2>")
	for _, blk := range s.Blocks {
		writeBlock(b, blk)
	}
	writeGapFilter(b, s.Sections)
	for _, sub := range s.Sections {
		writeCard(b, sub)
	}
	b.WriteString("</section>\n")
}

// writeGapFilter narrows a chapter's entries to those still to document: the
// question a reader of "14 % des datasets décrits" asks next is which ones.
// It is hidden until the script shows it, since without the script it would
// filter nothing.
func writeGapFilter(b *strings.Builder, subs []Section) {
	counts := map[string]int{}
	for _, sub := range subs {
		for _, g := range sub.Gaps {
			counts[g]++
		}
	}
	if len(counts) == 0 {
		return
	}
	b.WriteString(`<div class="gapf" hidden><span class="gapf-l">Afficher</span><div class="seg" role="group" aria-label="Filtrer les fiches">`)
	fmt.Fprintf(b, `<button type="button" class="seg-btn" data-gap="" aria-pressed="true">Toutes<b>%d</b></button>`, len(subs))
	for _, g := range []struct{ key, label string }{{GapDescription, "Sans description"}, {GapComments, "Colonnes à commenter"}} {
		if counts[g.key] > 0 {
			fmt.Fprintf(b, `<button type="button" class="seg-btn" data-gap="%s" aria-pressed="false">%s<b>%d</b></button>`, g.key, g.label, counts[g.key])
		}
	}
	b.WriteString("</div></div>\n")
}

// writeCard is a zone or a dataset: a card with its own head, so that a
// dictionary of three hundred entries reads as three hundred things rather
// than as one long page of tables.
func writeCard(b *strings.Builder, s Section) {
	fmt.Fprintf(b, `<section id="%s" class="card %s"`, s.ID, s.Kind)
	if len(s.Gaps) > 0 {
		fmt.Fprintf(b, ` data-gaps="%s"`, strings.Join(s.Gaps, " "))
	}
	b.WriteString(">")
	b.WriteString(`<header class="card-head">`)
	switch s.Kind {
	case "zone":
		fmt.Fprintf(b, `<i class="sw big" style="%s"></i>`, swatchStyle(s.Swatch))
	case "dataset":
		fmt.Fprintf(b, `<span class="ico %s"><svg width="26" height="26" viewBox="0 0 26 26" aria-hidden="true"><path d="%s"/></svg></span>`,
			s.Icon, kindIcon(s.Icon, 13, 13))
	}
	fmt.Fprintf(b, `<h3><a class="self" href="#%s">%s</a></h3>`, s.ID, softBreak(html.EscapeString(s.Title)))
	if s.Badge != "" {
		fmt.Fprintf(b, `<span class="badge">%s</span>`, esc(s.Badge))
	}
	if s.Count > 0 {
		unit := "objet"
		if s.Kind == "dataset" {
			unit = "colonne"
		}
		fmt.Fprintf(b, `<span class="c">%s</span>`, esc(plural(s.Count, unit)))
	}
	b.WriteString(`</header><div class="card-body">`)
	for _, blk := range s.Blocks {
		writeBlock(b, blk)
	}
	b.WriteString("</div></section>\n")
}

func writeBlock(b *strings.Builder, blk Block) {
	switch v := blk.(type) {
	case Para:
		b.WriteString(`<p class="prose">`)
		writeInlines(b, v)
		b.WriteString("</p>")
	case Quiet:
		b.WriteString(`<p class="quiet">`)
		writeInlines(b, v)
		b.WriteString("</p>")
	case Note:
		b.WriteString(`<p class="note"><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.8 15 14H1z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/><path d="M8 6.2v3.4M8 11.7v.1" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg><span>`)
		writeInlines(b, v)
		b.WriteString("</span></p>")
	case Fields:
		writeFields(b, v)
	case Shares:
		writeShares(b, v)
	case Meter:
		p := 0.0
		if v.Total > 0 {
			p = float64(v.Done) / float64(v.Total) * 100
		}
		cls := "meter"
		switch {
		case v.Done == v.Total:
			cls += " full"
		case v.Done == 0:
			cls += " none"
		}
		fmt.Fprintf(b, `<div class="%s"><span class="bar" style="--p:%s%%"><span></span></span><span>%s</span></div>`,
			cls, num(p), esc(meterText(v)))
	case Table:
		writeTable(b, v)
	case Figure:
		svg := v.SVG
		if !v.Natural {
			svg = fitted(svg)
		}
		if v.Wide {
			fmt.Fprintf(b, `<details class="frame wide"><summary><span>%s</span><span class="hint">Afficher</span></summary><div class="fig">%s</div></details>`,
				esc(v.Caption), v.SVG)
			return
		}
		b.WriteString(`<figure class="frame">`)
		if v.Caption != "" {
			fmt.Fprintf(b, `<figcaption>%s</figcaption>`, esc(v.Caption))
		}
		fmt.Fprintf(b, `<div class="fig">%s</div></figure>`, svg)
	}
	b.WriteString("\n")
}

func writeFields(b *strings.Builder, fs Fields) {
	if len(fs) == 0 {
		return
	}
	b.WriteString(`<dl class="fields">`)
	for _, f := range fs {
		fmt.Fprintf(b, "<div><dt>%s</dt><dd>", esc(f.Label))
		writeInlines(b, f.Value)
		b.WriteString("</dd></div>")
	}
	b.WriteString("</dl>\n")
}

// shareColours are the kinds' colours, given to the storage types in order of
// size: a bar of six greys says nothing about which part is which.
var shareColours = []string{"--k-dataset", "--k-model", "--k-folder", "--k-streaming", "--k-recipe", "--k-unknown"}

func writeShares(b *strings.Builder, shares Shares) {
	total := 0
	for _, s := range shares {
		total += s.Count
	}
	if total == 0 {
		return
	}
	b.WriteString(`<div class="shares"><div class="shares-head">Stockage des datasets</div><div class="stack">`)
	for i, s := range shares {
		fmt.Fprintf(b, `<span style="flex:%d;background:var(%s)" title="%s · %d"></span>`, s.Count, shareColours[min(i, len(shareColours)-1)], esc(s.Label), s.Count)
	}
	b.WriteString(`</div><ul class="legend">`)
	for i, s := range shares {
		pct := int(math.Round(float64(s.Count) / float64(total) * 100))
		fmt.Fprintf(b, `<li><i style="background:var(%s)"></i>%s<b>%d</b><span>%d %%</span></li>`,
			shareColours[min(i, len(shareColours)-1)], esc(s.Label), s.Count, pct)
	}
	b.WriteString("</ul></div>\n")
}

func writeTable(b *strings.Builder, t Table) {
	b.WriteString(`<div class="tw"><table><thead><tr>`)
	for _, h := range t.Head {
		fmt.Fprintf(b, "<th>%s</th>", esc(h))
	}
	b.WriteString("</tr></thead><tbody>")
	for r, row := range t.Rows {
		if r < len(t.IDs) && t.IDs[r] != "" {
			fmt.Fprintf(b, `<tr id="%s">`, t.IDs[r])
		} else {
			b.WriteString("<tr>")
		}
		for i, cell := range row {
			col := "text"
			if i < len(t.Cols) {
				col = t.Cols[i]
			}
			first := ""
			if len(cell) > 0 {
				first = cell[0].Text
			}
			switch col {
			case "name":
				b.WriteString(`<td class="m">`)
				writeInlines(b, cell)
			case "type":
				fmt.Fprintf(b, `<td><span class="ty %s">%s</span>`, typeFamily(first), esc(first))
			case "op":
				fmt.Fprintf(b, `<td><span class="op"><i></i>%s</span>`, esc(first))
			default:
				b.WriteString("<td>")
				writeInlines(b, cell)
			}
			b.WriteString("</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table></div>")
}

// typeFamily is the kind of value a column type holds, which is what its pill
// is coloured by: a reader scanning a schema looks for the dates and the
// amounts, not for the difference between int and bigint.
func typeFamily(t string) string {
	t = strings.ToLower(t)
	switch {
	case strings.Contains(t, "date"), strings.Contains(t, "time"):
		return "date"
	case strings.Contains(t, "int"), strings.Contains(t, "double"), strings.Contains(t, "float"),
		strings.Contains(t, "decimal"), strings.Contains(t, "number"), strings.Contains(t, "numeric"):
		return "num"
	case strings.Contains(t, "bool"):
		return "bool"
	case strings.Contains(t, "string"), strings.Contains(t, "char"), strings.Contains(t, "text"):
		return "str"
	}
	return "other"
}

func writeInlines(b *strings.Builder, in []Inline) {
	for _, r := range in {
		t := softBreak(html.EscapeString(r.Text))
		switch {
		case r.Swatch != "" || strings.HasPrefix(r.Ref, "zone-"):
			fmt.Fprintf(b, `<a class="chip" href="#%s"><i class="sw" style="%s"></i>%s`, r.Ref, swatchStyle(r.Swatch), t)
			if r.Count > 0 {
				fmt.Fprintf(b, `<b>%d</b>`, r.Count)
			}
			b.WriteString("</a>")
		case r.Anchor != "":
			fmt.Fprintf(b, `<code id="%s" class="anchor">%s</code>`, r.Anchor, t)
		case r.Ref != "" && r.Mono:
			fmt.Fprintf(b, `<a class="ref" href="#%s"><code>%s</code></a>`, r.Ref, t)
		case r.Ref != "":
			fmt.Fprintf(b, `<a href="#%s">%s</a>`, r.Ref, t)
		case r.Mono:
			fmt.Fprintf(b, "<code>%s</code>", t)
		default:
			b.WriteString(t)
		}
	}
}

// swatchStyle is a zone's colour as a style, or the faint token for a zone
// that has none.
func swatchStyle(c string) string {
	if c == "" {
		return "background:var(--text-faint)"
	}
	return "background:" + c
}

// softBreak lets a long identifier wrap after its separators rather than in
// the middle of a word (softBreak in api.js): NUMERO_DOSSIER_ETABLISSEMENT_
// REFERENT breaks between its parts, never as …REFEREN and a lone T.
func softBreak(s string) string {
	if len(s) < 24 {
		return s
	}
	r := strings.NewReplacer("_", "_<wbr>", ".", ".<wbr>", "/", "/<wbr>")
	return r.Replace(s)
}

// minFit is how far a picture is shrunk to fit the column before it scrolls
// instead: below it the names on the cards are smaller than anything else on
// the page, and a picture nobody can read is not worth seeing whole.
const minFit = 0.7

// fitted lets a picture shrink with the column down to minFit of its size —
// min-width outranks max-width, so past that it keeps its width and the frame
// scrolls. The width is the one open wrote on the root element.
func fitted(svg []byte) []byte {
	s := string(svg)
	i := strings.Index(s, ` width="`)
	if i < 0 || i > strings.Index(s, ">") {
		return svg
	}
	rest := s[i+len(` width="`):]
	w, err := strconv.ParseFloat(rest[:strings.IndexByte(rest, '"')], 64)
	if err != nil {
		return svg
	}
	style := fmt.Sprintf(` style="max-width:100%%;min-width:%spx;height:auto"`, num(w*minFit))
	return []byte(s[:i] + style + s[i:])
}

// markGlyph is a flow in three dots, so that a page passed along says where
// it came from.
const markGlyph = `<svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><circle cx="4" cy="4.5" r="1.8" fill="currentColor"/><circle cx="4" cy="11.5" r="1.8" fill="currentColor"/><circle cx="12" cy="8" r="1.8" fill="currentColor"/><path d="M5.6 4.9 10.4 7.6M5.6 11.1l4.8-2.7" stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round"/></svg>`

const themeButton = `<button id="theme" class="theme" type="button" aria-label="Thème clair ou sombre" title="Thème clair ou sombre"><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M13.5 9.6A5.6 5.6 0 0 1 6.4 2.5a5.6 5.6 0 1 0 7.1 7.1z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/></svg></button>
`

// viewer is where a picture opens at the size of the window: a zone wider than
// the column, the whole flow of a large project, are read by moving around in
// them, not by squinting at them fitted.
const viewer = `<dialog id="viewer" class="viewer" aria-label="Image du flow"><header class="v-head"><span class="v-title"></span><div class="v-tools">` +
	`<button type="button" data-z="out" aria-label="Dézoomer" title="Dézoomer (−)"><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8h9" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg></button>` +
	`<button type="button" data-z="fit" class="v-pct" title="Ajuster à la fenêtre (0)">100 %</button>` +
	`<button type="button" data-z="in" aria-label="Zoomer" title="Zoomer (+)"><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8h9M8 3.5v9" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg></button></div>` +
	`<button type="button" class="v-close" aria-label="Fermer" title="Fermer (Échap)"><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><path d="m4 4 8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg></button></header>` +
	`<div class="v-stage" tabindex="-1" autofocus><div class="v-pane"></div></div><p class="v-hint">Glisser pour se déplacer · molette pour zoomer · un clic sur un objet ouvre sa fiche</p></dialog>
<a class="totop" href="#top" aria-label="Haut de page" title="Haut de page" hidden><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 13V3.5M3.8 7.6 8 3.4l4.2 4.2" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg></a>
`

// pageScript is all the page does: say in the contents where the reader is —
// the last section whose top has passed the top of the window, found by
// halving since the sections come in the order they are drawn —; search the
// contents, the recipes and the columns; narrow the dictionary to what is
// still to document; lead from a card in a picture to its entry, and open a
// picture in the viewer; copy a name; keep a theme chosen by hand. None of it
// is needed to read the page — without it, the page is the same page.
//
// The search folds accents away, for a reader who types "ecart" for "écart".
// Folding keeps the length of a name written precomposed, so a match found in
// the folded name marks the same letters in the real one.
const pageScript = `(function(){
var links={};document.querySelectorAll(".toc a[href^='#']").forEach(function(a){links[a.getAttribute("href").slice(1)]=a});
var cur=null;function mark(id){var a=links[id];if(!a||a===cur)return;if(cur)cur.removeAttribute("aria-current");a.setAttribute("aria-current","true");cur=a;
var n=a.closest(".toc");if(!n||n.scrollHeight<=n.clientHeight)return;var r=a.getBoundingClientRect(),nr=n.getBoundingClientRect();if(r.top<nr.top+80||r.bottom>nr.bottom-20)n.scrollTop+=r.top-nr.top-nr.height/2}
var secs=[].slice.call(document.querySelectorAll("main section[id]")).filter(function(s){return links[s.id]});
function here(){var lo=0,hi=secs.length-1,at=-1;while(lo<=hi){var m=(lo+hi)>>1;if(secs[m].getBoundingClientRect().top<=120){at=m;lo=m+1}else hi=m-1}if(at>=0)mark(secs[at].id)}
var top=document.querySelector(".totop");function scrolled(){here();top.hidden=scrollY<innerHeight*1.5}
var queued=false;addEventListener("scroll",function(){if(!queued){queued=true;requestAnimationFrame(function(){queued=false;scrolled()})}},{passive:true});scrolled();

function fold(s){return s.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g,"")}
var index=[];
document.querySelectorAll("code.anchor[id^='rc-']").forEach(function(c){var tr=c.closest("tr");index.push({g:"Recipes",n:c.textContent,id:c.id,sub:tr?[].slice.call(tr.cells,1).filter(function(td,i){return i===0||i===3}).map(function(td){return td.textContent.trim()}).join(" · "):""})});
document.querySelectorAll(".card.dataset tr[id]").forEach(function(tr){index.push({g:"Colonnes",n:tr.cells[0].textContent,id:tr.id,sub:tr.closest(".card").querySelector("h3").textContent,c:tr.cells[2]?fold(tr.cells[2].textContent):""})});
index.forEach(function(e){e.f=fold(e.n)});
var q=document.getElementById("toc-q"),none=document.querySelector(".toc-none"),hits=document.querySelector(".toc-hits"),LIMIT=40;
function hit(e,v){var a=document.createElement("a");a.href="#"+e.id;var c=document.createElement("code"),i=e.f.indexOf(v);
if(i>=0){c.append(e.n.slice(0,i));var m=document.createElement("mark");m.textContent=e.n.slice(i,i+v.length);c.append(m,e.n.slice(i+v.length))}else c.textContent=e.n;
var s=document.createElement("small");s.textContent=e.sub;a.append(c,s);return a}
function search(){var v=fold(q.value.trim()),any=false;
document.querySelectorAll(".toc-list>li").forEach(function(li){var n=0;li.querySelectorAll("li").forEach(function(s){var ok=!v||fold(s.firstChild.dataset.q).indexOf(v)>=0;s.hidden=!ok;if(ok)n++});
var own=!v||fold(li.firstChild.textContent).indexOf(v)>=0;li.hidden=!(own||n);if(!li.hidden)any=true});
hits.replaceChildren();if(v){var groups={};index.forEach(function(e){var r=e.f.indexOf(v)===0?0:e.f.indexOf(v)>0?1:e.c&&e.c.indexOf(v)>=0?2:-1;if(r<0)return;(groups[e.g]=groups[e.g]||[]).push({e:e,r:r})});
["Recipes","Colonnes"].forEach(function(g){var l=groups[g];if(!l)return;l.sort(function(a,b){return a.r-b.r||a.e.n.length-b.e.n.length});
var box=document.createElement("div");box.className="hits-g";var h=document.createElement("div");h.className="hits-h";h.textContent=g;var c=document.createElement("span");c.textContent=l.length;h.append(c);box.append(h);
l.slice(0,LIMIT).forEach(function(x){box.append(hit(x.e,v))});if(l.length>LIMIT){var m=document.createElement("p");m.className="more";m.textContent="et "+(l.length-LIMIT)+" autres : précisez la recherche.";box.append(m)}
hits.append(box);any=true})}
hits.hidden=!hits.firstChild;none.hidden=any}
q.addEventListener("input",search);
q.addEventListener("keydown",function(e){if(e.key==="Escape"){q.value="";search();q.blur()}else if(e.key==="Enter"){var a=document.querySelector(".toc-list li li:not([hidden])>a")||hits.querySelector("a")||document.querySelector(".toc-list>li:not([hidden])>a");if(a){e.preventDefault();go(a.getAttribute("href").slice(1))}}});
addEventListener("keydown",function(e){var t=e.target;if(t.closest&&t.closest("input,textarea,select,dialog"))return;
if((e.key==="/"&&!e.ctrlKey&&!e.metaKey&&!e.altKey)||(e.key==="k"&&(e.ctrlKey||e.metaKey))){e.preventDefault();q.focus();q.select()}});

var gapf=document.querySelector(".gapf");
function setGap(g){if(!gapf)return;gapf.querySelectorAll(".seg-btn").forEach(function(b){b.setAttribute("aria-pressed",b.dataset.gap===g)});
gapf.parentNode.querySelectorAll(":scope>.card").forEach(function(c){c.hidden=!!g&&(" "+(c.dataset.gaps||"")+" ").indexOf(" "+g+" ")<0})}
if(gapf){gapf.hidden=false;gapf.addEventListener("click",function(e){var b=e.target.closest(".seg-btn");if(b)setGap(b.dataset.gap)});
document.querySelectorAll("a.stat").forEach(function(a){var t=document.getElementById(a.getAttribute("href").slice(1));if(t&&t.contains(gapf))a.addEventListener("click",function(){setGap(a.dataset.gap||"")})})}
function reveal(el){var moved=false;if(el.closest(".card[hidden]")){setGap("");moved=true}var d=el.closest("details:not([open])");if(d){d.open=true;moved=true}return moved}
function go(id){var el=document.getElementById(id);if(!el)return;reveal(el);if(location.hash==="#"+id)el.scrollIntoView();else location.hash=id}
function arrived(){var el=location.hash&&document.getElementById(decodeURIComponent(location.hash.slice(1)));if(el&&reveal(el))el.scrollIntoView()}
addEventListener("hashchange",arrived);arrived();

document.addEventListener("click",function(e){var g=e.target.closest&&e.target.closest(".fig [data-ref]");if(g)go(g.dataset.ref)});
var dlg=document.getElementById("viewer"),stage=dlg.querySelector(".v-stage"),pane=dlg.querySelector(".v-pane"),pct=dlg.querySelector(".v-pct"),k=1,x=0,y=0,W=1,H=1,drag=null;
function apply(){pane.style.transform="translate("+x+"px,"+y+"px) scale("+k+")";pct.textContent=Math.round(k*100)+" %"}
function fit(){var w=stage.clientWidth,h=stage.clientHeight;k=Math.min(1,(w-48)/W,(h-48)/H);x=(w-W*k)/2;y=(h-H*k)/2;apply()}
function zoom(f,cx,cy){var nk=Math.max(.05,Math.min(4,k*f));if(cx==null){cx=stage.clientWidth/2;cy=stage.clientHeight/2}x=cx-(cx-x)*nk/k;y=cy-(cy-y)*nk/k;k=nk;apply()}
function view(svg,title){var c=svg.cloneNode(true);c.removeAttribute("style");W=parseFloat(c.getAttribute("width"))||1;H=parseFloat(c.getAttribute("height"))||1;
pane.replaceChildren(c);dlg.querySelector(".v-title").textContent=title;dlg.showModal();fit()}
dlg.querySelector(".v-close").addEventListener("click",function(){dlg.close()});
dlg.addEventListener("click",function(e){if(e.target===dlg)dlg.close()});
dlg.querySelector(".v-tools").addEventListener("click",function(e){var b=e.target.closest("button");if(!b)return;if(b.dataset.z==="fit")fit();else zoom(b.dataset.z==="in"?1.25:.8)});
dlg.addEventListener("keydown",function(e){if(e.key==="+"||e.key==="=")zoom(1.25);else if(e.key==="-")zoom(.8);else if(e.key==="0")fit()});
stage.addEventListener("wheel",function(e){e.preventDefault();var r=stage.getBoundingClientRect(),d=e.deltaY*(e.deltaMode===1?16:1);zoom(Math.exp(-d*(e.ctrlKey?.01:.0015)),e.clientX-r.left,e.clientY-r.top)},{passive:false});
stage.addEventListener("pointerdown",function(e){if(e.button)return;drag={x:e.clientX,y:e.clientY,ox:x,oy:y,moved:false,ref:e.target.closest("[data-ref]")};try{stage.setPointerCapture(e.pointerId)}catch(_){}});
stage.addEventListener("pointermove",function(e){if(!drag)return;var dx=e.clientX-drag.x,dy=e.clientY-drag.y;if(!drag.moved&&Math.abs(dx)+Math.abs(dy)<5)return;drag.moved=true;stage.classList.add("dragging");x=drag.ox+dx;y=drag.oy+dy;apply()});
stage.addEventListener("pointerup",function(){var d=drag;drag=null;stage.classList.remove("dragging");if(d&&!d.moved&&d.ref){dlg.close();go(d.ref.dataset.ref)}});
stage.addEventListener("pointercancel",function(){drag=null;stage.classList.remove("dragging")});
var FULL='<svg width="13" height="13" viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 6V2.5H6M10 2.5h3.5V6M13.5 10v3.5H10M6 13.5H2.5V10" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>';
document.querySelectorAll(".frame").forEach(function(f){var svg=f.querySelector(".fig svg");if(!svg)return;
var cap=f.querySelector("figcaption,summary>span"),card=f.closest(".card"),title=cap?cap.textContent:card?card.querySelector("h3").textContent:document.title;
var b=document.createElement("button");b.type="button";b.className="full";b.innerHTML=FULL+"<span>Plein écran</span>";b.title="Ouvrir l'image en plein écran";
b.addEventListener("click",function(e){e.preventDefault();e.stopPropagation();view(svg,title)});
var head=f.querySelector("figcaption,summary");if(head)head.insertBefore(b,head.querySelector(".hint"));else{b.classList.add("float");f.append(b)}});

function copy(t){if(navigator.clipboard&&isSecureContext)return navigator.clipboard.writeText(t);
return new Promise(function(ok,ko){var a=document.createElement("textarea");a.value=t;a.style.position="fixed";a.style.opacity="0";document.body.append(a);a.select();var done=document.execCommand("copy");a.remove();done?ok():ko()})}
var COPY='<svg width="13" height="13" viewBox="0 0 16 16" aria-hidden="true"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6" fill="none" stroke="currentColor" stroke-width="1.3"/><path d="M10.5 3.5v-.4A1.6 1.6 0 0 0 8.9 1.5H3.1a1.6 1.6 0 0 0-1.6 1.6v5.8a1.6 1.6 0 0 0 1.6 1.6h.4" fill="none" stroke="currentColor" stroke-width="1.3"/></svg>',
DONE='<svg width="13" height="13" viewBox="0 0 16 16" aria-hidden="true"><path d="m3 8.4 3.2 3.1L13 4.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>';
function copier(t){var b=document.createElement("button");b.type="button";b.className="copy";b.innerHTML=COPY;b.title="Copier « "+t+" »";b.setAttribute("aria-label",b.title);
b.addEventListener("click",function(e){e.preventDefault();e.stopPropagation();copy(t).then(function(){b.innerHTML=DONE;b.classList.add("done");setTimeout(function(){b.innerHTML=COPY;b.classList.remove("done")},1400)},function(){})});return b}
document.querySelectorAll(".card.dataset .card-head h3").forEach(function(h){h.append(copier(h.textContent))});
document.querySelectorAll(".fields dd>code:only-child").forEach(function(c){c.after(copier(c.textContent))});

var root=document.documentElement;document.getElementById("theme").addEventListener("click",function(){var dark=root.dataset.theme?root.dataset.theme==="dark":matchMedia("(prefers-color-scheme: dark)").matches;
root.dataset.theme=dark?"light":"dark";try{localStorage.setItem("dku-doc-theme",root.dataset.theme)}catch(e){}});
})();
`

// pageStyle is app.css's tokens and type, for a page that is read rather
// than worked in: a column of text, a table of contents beside it, cards for
// what there are many of, and paper for print.
const pageStyle = `
:root{--bg:#fafafa;--bg-panel:#ffffff;--bg-elevated:#ffffff;--bg-sunk:#f4f4f6;--bg-hover:#f0f1f4;--border:rgba(0,0,0,.09);--border-strong:rgba(0,0,0,.17);--text:#16181d;--text-dim:#5f636b;--text-faint:#70757e;--accent:#5c49c9;--accent-soft:rgba(92,73,201,.10);--warn:#9a6a10;--warn-soft:rgba(154,106,16,.07);--ok:#157560;
--k-dataset:#2563c9;--k-recipe:#b3730f;--k-folder:#6f48c4;--k-model:#157560;--k-streaming:#c23a62;--k-unknown:#6b7078;--shadow:0 1px 2px rgba(16,18,24,.04),0 2px 8px rgba(16,18,24,.04);
--font:"Inter",-apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;--mono:"JetBrains Mono","SF Mono","Cascadia Mono",Consolas,monospace;--r:10px;color-scheme:light}
@media screen and (prefers-color-scheme:dark){:root:not([data-theme=light]){--bg:#0e0f11;--bg-panel:#141518;--bg-elevated:#1a1b1f;--bg-sunk:#16171a;--bg-hover:#232429;--border:rgba(255,255,255,.08);--border-strong:rgba(255,255,255,.16);--text:#ececef;--text-dim:#9b9fa8;--text-faint:#71757e;--accent:#8476ee;--accent-soft:rgba(114,98,230,.16);--warn:#ecb24f;--warn-soft:rgba(236,178,79,.07);--ok:#4cc9a6;
--k-dataset:#5b9bff;--k-recipe:#ecb24f;--k-folder:#a48bf0;--k-model:#4cc9a6;--k-streaming:#ef7a9a;--k-unknown:#9b9fa8;--shadow:none;color-scheme:dark}}
:root[data-theme=dark]{--bg:#0e0f11;--bg-panel:#141518;--bg-elevated:#1a1b1f;--bg-sunk:#16171a;--bg-hover:#232429;--border:rgba(255,255,255,.08);--border-strong:rgba(255,255,255,.16);--text:#ececef;--text-dim:#9b9fa8;--text-faint:#71757e;--accent:#8476ee;--accent-soft:rgba(114,98,230,.16);--warn:#ecb24f;--warn-soft:rgba(236,178,79,.07);--ok:#4cc9a6;
--k-dataset:#5b9bff;--k-recipe:#ecb24f;--k-folder:#a48bf0;--k-model:#4cc9a6;--k-streaming:#ef7a9a;--k-unknown:#9b9fa8;--shadow:none;color-scheme:dark}
*{box-sizing:border-box}
html{scroll-behavior:smooth;scroll-padding-top:28px}
body{margin:0;background:var(--bg);color:var(--text);font:400 14px/1.6 var(--font);-webkit-font-smoothing:antialiased;display:grid;grid-template-columns:272px minmax(0,1fr)}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline;text-underline-offset:2px}
code{font:500 12.5px/1.5 var(--mono);overflow-wrap:break-word}
b{font-weight:600}

.toc{position:sticky;top:0;height:100vh;overflow:auto;padding:22px 14px 40px;border-right:1px solid var(--border);background:var(--bg-panel);font-size:13px;scrollbar-width:thin}
.toc-project{display:flex;gap:10px;align-items:center;padding:4px 8px 16px;color:var(--text)}
.toc-project:hover{text-decoration:none}
.toc-project .mark{display:grid;place-items:center;flex:0 0 auto;width:30px;height:30px;border-radius:8px;background:var(--accent);color:#fff}
.toc-project b{display:block;font-size:14px;line-height:1.25}
.toc-project small{display:block;font:500 11px var(--mono);color:var(--text-faint)}
.toc-filter{display:flex;align-items:center;gap:8px;margin:0 4px 14px;padding:0 10px;height:32px;border:1px solid var(--border);border-radius:8px;background:var(--bg);color:var(--text-faint)}
.toc-filter:focus-within{border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}
.toc-filter input{flex:1;min-width:0;border:0;outline:0;background:none;color:var(--text);font:inherit}
.toc ol{list-style:none;margin:0;padding:0}
.toc-list>li{margin:0 0 2px}
.toc a{display:flex;align-items:center;gap:8px;padding:5px 8px;border-radius:6px;color:var(--text-dim)}
.toc a:hover{background:var(--bg-hover);color:var(--text);text-decoration:none}
.toc a[aria-current]{background:var(--accent-soft);color:var(--accent)}
.toc-list>li>a{color:var(--text);font-weight:500}
.toc .n{font:500 11px var(--mono);color:var(--text-faint);width:18px}
.toc .t{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.toc .c{font:500 11px var(--mono);color:var(--text-faint)}
.toc ol ol{margin:2px 0 10px 17px;padding-left:9px;border-left:1px solid var(--border)}
.toc ol ol a{padding:3px 8px;font-size:12.5px}
.toc-none{margin:8px 12px;color:var(--text-faint)}
.sw{display:inline-block;flex:0 0 auto;width:8px;height:8px;border-radius:2.5px}
.sw.big{width:12px;height:12px;border-radius:3.5px}

main{padding:56px clamp(20px,5vw,72px) 96px;max-width:1160px;min-width:0}
.hero{margin-bottom:64px}
.eyebrow{display:flex;gap:10px;align-items:center;margin:0 0 10px;color:var(--text-faint);font-size:12px;font-weight:500;letter-spacing:.06em;text-transform:uppercase}
.eyebrow code{letter-spacing:0;text-transform:none;padding:1px 7px;border:1px solid var(--border);border-radius:5px;color:var(--text-dim);font-size:11.5px}
h1{margin:0 0 14px;font-size:clamp(28px,4vw,40px);line-height:1.1;font-weight:650;letter-spacing:-.025em}
.lede{margin:0 0 18px;max-width:64ch;font-size:16.5px;line-height:1.55;color:var(--text-dim)}
.meta{display:flex;flex-wrap:wrap;gap:6px 18px;align-items:center;color:var(--text-faint);font-size:13px}
.meta b{color:var(--text);font-weight:500}
.tag{padding:1px 9px;border-radius:999px;background:var(--accent-soft);color:var(--accent);font-size:12px;font-weight:500}
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:12px;margin-top:28px}
.stat{display:flex;flex-direction:column;padding:16px 18px;border:1px solid var(--border);border-radius:var(--r);background:var(--bg-elevated);box-shadow:var(--shadow)}
.stat .v{font-size:28px;line-height:1.1;font-weight:600;letter-spacing:-.02em;font-variant-numeric:tabular-nums}
.stat .l{margin-top:2px;color:var(--text-dim);font-size:13px}
.stat .s{margin-top:6px;color:var(--text-faint);font:500 11.5px var(--mono)}
.bar{display:block;height:5px;border-radius:999px;background:var(--bg-hover);overflow:hidden}
.bar>span{display:block;height:100%;width:var(--p);border-radius:inherit;background:var(--accent)}
.stat .bar{margin-top:12px}

.chapter{margin:0 0 72px}
h2{display:flex;align-items:baseline;gap:12px;margin:0 0 20px;padding-bottom:12px;border-bottom:1px solid var(--border);font-size:22px;font-weight:600;letter-spacing:-.015em}
h2 .n{font:500 13px var(--mono);color:var(--accent)}
h2 .c{margin-left:auto;font:500 12px var(--mono);color:var(--text-faint)}
a.self{color:inherit}a.self:hover{text-decoration:none}
h2 a.self:hover::after,h3 a.self:hover::after{content:" #";color:var(--text-faint)}
p{margin:0 0 12px}
.prose{max-width:72ch;font-size:14.5px}
.quiet{color:var(--text-faint);font-style:italic}
.note{display:flex;gap:10px;align-items:flex-start;max-width:80ch;padding:10px 14px;border:1px solid color-mix(in srgb,var(--warn) 30%,transparent);border-radius:8px;background:var(--warn-soft);color:var(--text)}
.note svg{flex:0 0 auto;margin-top:4px;color:var(--warn)}

.fields{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:14px 24px;margin:4px 0 18px}
.fields div{min-width:0}
.fields dt{margin-bottom:4px;color:var(--text-faint);font-size:11.5px;font-weight:500;letter-spacing:.04em;text-transform:uppercase}
.fields dd{margin:0;min-width:0;overflow-wrap:break-word}

.chip{display:inline-flex;align-items:center;gap:7px;margin:0 6px 6px 0;padding:2px 10px 2px 8px;border:1px solid var(--border);border-radius:999px;background:var(--bg-elevated);color:var(--text);font-size:13px;line-height:20px}
.chip:hover{border-color:var(--border-strong);text-decoration:none;background:var(--bg-hover)}
.chip b{color:var(--text-faint);font:500 11px var(--mono)}
td .chip{margin:0}
a.ref code{color:var(--accent)}
code.anchor{color:var(--text);font-weight:600}

.card{margin:0 0 16px;border:1px solid var(--border);border-radius:var(--r);background:var(--bg-elevated);box-shadow:var(--shadow);scroll-margin-top:24px}
.card:target{border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}
.card-head{display:flex;align-items:center;gap:12px;padding:14px 18px;border-bottom:1px solid var(--border)}
.card-head h3{flex:1;min-width:0;margin:0;font-size:16px;font-weight:600;letter-spacing:-.01em;overflow-wrap:break-word}
.card.dataset h3{font:600 14.5px/1.4 var(--mono);letter-spacing:0}
.card-head .c{font:500 11.5px var(--mono);color:var(--text-faint);white-space:nowrap}
.card-body{padding:16px 18px 18px}
.card-body>:last-child{margin-bottom:0}
.badge{padding:1px 8px;border:1px solid var(--border);border-radius:6px;color:var(--text-dim);font-size:12px;white-space:nowrap}
.ico{display:grid;place-items:center;flex:0 0 auto;width:28px;height:28px;border-radius:7px;background:color-mix(in srgb,var(--k-dataset) 13%,transparent)}
.ico path{fill:none;stroke:var(--k-dataset);stroke-width:1.2;stroke-linejoin:round;stroke-linecap:round}

.meter{display:flex;align-items:center;gap:12px;margin:0 0 12px;color:var(--text-dim);font-size:12.5px}
.meter .bar{flex:0 0 120px}
.meter.full .bar>span{background:var(--ok)}
.meter.none{color:var(--text-faint)}

.tw{overflow:auto;margin:0 0 16px;border:1px solid var(--border);border-radius:8px;background:var(--bg-elevated)}
.card .tw{margin-bottom:0}
table{border-collapse:collapse;width:100%;font-size:13px}
th{text-align:left;font-weight:500;font-size:11.5px;letter-spacing:.04em;text-transform:uppercase;color:var(--text-faint);padding:9px 14px;background:var(--bg-sunk);border-bottom:1px solid var(--border);white-space:nowrap}
td{padding:8px 14px;border-top:1px solid var(--border);vertical-align:middle}
tbody tr:first-child td{border-top:0}
tbody tr:hover td{background:var(--bg-hover)}
td.m{font:500 12.5px/1.5 var(--mono)}
td.m code{font-size:inherit}
.ty{display:inline-block;padding:0 7px;border-radius:5px;font:500 11.5px/20px var(--mono);--c:var(--k-unknown);color:var(--c);background:color-mix(in srgb,var(--c) 11%,transparent)}
.ty.str{--c:var(--k-dataset)}.ty.num{--c:var(--k-model)}.ty.date{--c:var(--k-folder)}.ty.bool{--c:var(--k-streaming)}
.op{display:inline-flex;align-items:center;gap:7px;padding:0 9px 0 7px;border:1px solid var(--border-strong);border-radius:999px;font-size:12px;line-height:20px;color:var(--text-dim);white-space:nowrap}
.op i{width:6px;height:6px;border-radius:50%;background:var(--k-recipe)}

.shares{margin:0 0 24px;padding:16px 18px;border:1px solid var(--border);border-radius:var(--r);background:var(--bg-elevated);box-shadow:var(--shadow)}
.shares-head{margin-bottom:10px;color:var(--text-faint);font-size:11.5px;font-weight:500;letter-spacing:.04em;text-transform:uppercase}
.stack{display:flex;gap:2px;height:10px;border-radius:999px;overflow:hidden}
.legend{display:flex;flex-wrap:wrap;gap:6px 22px;margin:12px 0 0;padding:0;list-style:none;font-size:13px}
.legend li{display:flex;align-items:center;gap:7px}
.legend i{width:8px;height:8px;border-radius:2.5px}
.legend b{font-weight:600;font-variant-numeric:tabular-nums}
.legend span{color:var(--text-faint);font:500 11.5px var(--mono)}

.frame{margin:0 0 18px;border:1px solid var(--border);border-radius:var(--r);background:var(--bg-elevated);overflow:hidden;box-shadow:var(--shadow)}
.frame figcaption,.frame summary{display:flex;align-items:center;justify-content:space-between;padding:10px 16px;border-bottom:1px solid var(--border);color:var(--text-dim);font-size:12.5px;font-weight:500}
.frame summary{cursor:pointer;list-style:none;border-bottom:0}
.frame summary::-webkit-details-marker{display:none}
.frame summary .hint{color:var(--accent)}
.frame[open] summary{border-bottom:1px solid var(--border)}
.frame[open] summary .hint{font-size:0}.frame[open] summary .hint::after{content:"Masquer";font-size:12.5px}
.card .frame{box-shadow:none}
.fig{overflow:auto;background:var(--bg)}
.fig svg{display:block}
.wide .fig{max-height:80vh}

footer{display:flex;justify-content:space-between;gap:16px;flex-wrap:wrap;margin-top:80px;padding-top:20px;border-top:1px solid var(--border);color:var(--text-faint);font-size:12.5px}
footer b{color:var(--text-dim)}

.theme{position:fixed;top:16px;right:16px;display:grid;place-items:center;width:34px;height:34px;border:1px solid var(--border);border-radius:9px;background:var(--bg-elevated);color:var(--text-dim);cursor:pointer;box-shadow:var(--shadow)}
.theme:hover{color:var(--text);border-color:var(--border-strong)}

[hidden]{display:none!important}
.toc-filter kbd{display:grid;place-items:center;flex:0 0 auto;min-width:18px;height:18px;padding:0 4px;border:1px solid var(--border);border-radius:4px;color:var(--text-faint);font:500 11px var(--font)}
.toc-filter:focus-within kbd{display:none}
.toc-hits{margin:12px 0 0}
.hits-g+.hits-g{margin-top:12px}
.hits-h{display:flex;justify-content:space-between;padding:4px 8px;color:var(--text-faint);font-size:11px;font-weight:500;letter-spacing:.04em;text-transform:uppercase}
.hits-h span{font:500 11px var(--mono);letter-spacing:0}
.toc-hits a{flex-direction:column;align-items:stretch;gap:0;padding:4px 8px}
.toc-hits code,.toc-hits small{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.toc-hits code{font-size:12px;color:var(--text)}
.toc-hits small{font-size:11.5px;color:var(--text-faint)}
.toc-hits mark{border-radius:2px;background:var(--accent-soft);color:var(--accent)}
.toc-hits .more{margin:4px 8px 0;color:var(--text-faint);font-size:12px}

a.stat{color:inherit;transition:border-color .15s,background .15s}
a.stat:hover{border-color:var(--border-strong);background:var(--bg-hover);text-decoration:none}
a.stat .l::after{content:" →";opacity:0;transition:opacity .15s}
a.stat:hover .l::after{opacity:1}

.gapf{display:flex;flex-wrap:wrap;align-items:center;gap:8px 12px;margin:0 0 16px}
.gapf-l{color:var(--text-faint);font-size:11.5px;font-weight:500;letter-spacing:.04em;text-transform:uppercase}
.seg{display:inline-grid;grid-auto-flow:column;gap:2px;padding:2px;border:1px solid var(--border);border-radius:8px;background:var(--bg-elevated)}
.seg-btn{display:inline-flex;align-items:center;gap:7px;height:28px;padding:0 11px;border:0;border-radius:6px;background:transparent;color:var(--text-dim);font:500 13px var(--font);cursor:pointer}
.seg-btn b{font:500 11px var(--mono);color:var(--text-faint)}
.seg-btn:hover{background:var(--bg-hover);color:var(--text)}
.seg-btn[aria-pressed=true]{background:var(--accent-soft);color:var(--accent)}.seg-btn[aria-pressed=true] b{color:inherit}

.card.dataset table,.card.zone table{table-layout:fixed}
.card.dataset th:nth-child(1){width:34%}.card.dataset th:nth-child(2){width:16%}
.card.zone th:nth-child(1){width:32%}.card.zone th:nth-child(2){width:24%}
td{overflow-wrap:break-word}
tr:target>td,tr:has(code:target)>td{background:var(--accent-soft)}

.copy{display:inline-grid;place-items:center;flex:0 0 auto;width:24px;height:24px;margin:-4px 0 -4px 2px;padding:0;border:0;border-radius:6px;background:none;color:var(--text-faint);vertical-align:middle;cursor:pointer;opacity:0;transition:opacity .15s}
.card-head:hover .copy,.fields dd:hover .copy,.copy:focus-visible,.copy.done{opacity:1}
.copy:hover{background:var(--bg-hover);color:var(--text)}
.copy.done{color:var(--ok)}
@media (hover:none){.copy{opacity:1}}

.frame{position:relative}
.fig [data-ref],.v-pane [data-ref]{cursor:pointer}
.fig [data-ref]:hover>rect:first-of-type,.v-pane [data-ref]:hover>rect:first-of-type{stroke:var(--accent);stroke-width:1.5}
.full{display:inline-flex;align-items:center;gap:6px;flex:0 0 auto;height:26px;padding:0 9px;border:1px solid var(--border);border-radius:7px;background:var(--bg-elevated);color:var(--text-dim);font:500 12px var(--font);cursor:pointer}
.full:hover{border-color:var(--border-strong);color:var(--text)}
.frame figcaption .full{margin:-4px -6px -4px 12px}
.frame summary .full{margin:-4px 12px -4px auto}
.full.float{position:absolute;top:10px;right:10px;z-index:1;box-shadow:var(--shadow)}

.viewer{flex-direction:column;width:calc(100vw - 48px);height:calc(100vh - 48px);max-width:none;max-height:none;padding:0;border:1px solid var(--border-strong);border-radius:12px;background:var(--bg);color:var(--text);overflow:hidden}
.viewer[open]{display:flex}
.viewer::backdrop{background:rgba(8,9,12,.5)}
.v-head{display:flex;align-items:center;gap:12px;padding:8px 10px 8px 18px;border-bottom:1px solid var(--border);background:var(--bg-panel)}
.v-title{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:14px;font-weight:600}
.v-tools{display:flex;gap:2px;padding:2px;border:1px solid var(--border);border-radius:8px;background:var(--bg-elevated)}
.v-tools button,.v-close{display:grid;place-items:center;min-width:28px;height:28px;padding:0 6px;border:0;border-radius:6px;background:none;color:var(--text-dim);font:500 12px var(--mono);cursor:pointer}
.v-tools .v-pct{min-width:58px}
.v-tools button:hover,.v-close:hover{background:var(--bg-hover);color:var(--text)}
.v-stage{position:relative;flex:1;overflow:hidden;outline:0;cursor:grab;touch-action:none;user-select:none}
.v-stage.dragging{cursor:grabbing}
.v-pane{position:absolute;top:0;left:0;transform-origin:0 0}
.v-pane svg{display:block}
.v-hint{margin:0;padding:8px 18px;border-top:1px solid var(--border);background:var(--bg-panel);color:var(--text-faint);font-size:12px}

.totop{position:fixed;right:16px;bottom:16px;display:grid;place-items:center;width:34px;height:34px;border:1px solid var(--border);border-radius:9px;background:var(--bg-elevated);color:var(--text-dim);box-shadow:var(--shadow)}
.totop:hover{border-color:var(--border-strong);color:var(--text);text-decoration:none}

@media (max-width:900px){body{display:block}.toc{position:static;height:auto;max-height:50vh;border-right:0;border-bottom:1px solid var(--border)}main{padding:28px 16px 64px}.theme{top:10px;right:10px}
.viewer{width:100vw;height:100vh;border:0;border-radius:0}.v-hint,.toc-filter kbd{display:none}.card table{table-layout:auto}}
@media print{:root,:root[data-theme]{color-scheme:light;--bg:#fff;--bg-elevated:#fff;--bg-sunk:#f6f6f7;--bg-hover:#f0f1f4;--border:rgba(0,0,0,.12);--text:#16181d;--text-dim:#5f636b;--text-faint:#70757e;--accent:#5c49c9;--shadow:none}
body{display:block;background:#fff}.toc,.theme,details.wide,.gapf,.copy,.full,.totop,.viewer{display:none}main{max-width:none;padding:0}
.chapter{break-before:page}.hero+.chapter{break-before:auto}.card,.stat,.shares,.frame{break-inside:avoid}.fig{overflow:visible}.fig svg{max-width:100%!important;min-width:0!important;height:auto}
.tw{overflow:visible}a{color:inherit}}
`
