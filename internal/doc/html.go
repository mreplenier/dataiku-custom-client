package doc

import (
	"encoding/base64"
	"fmt"
	"html"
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
// pictures inline, the styles and the faces embedded. It is what gets mailed,
// attached to a ticket or archived, and a page that loads a stylesheet or a
// font from somewhere stops looking like itself the day that somewhere moves.
//
// The faces are the client's own, passed in by the caller, because the cards
// in the pictures were sized for them: drawn in a fallback, the longest names
// run past their cards.
func (d *Document) HTML(fonts []Font) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"fr\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1">` + "\n")
	fmt.Fprintf(&b, "<title>%s</title>\n", esc(d.Title))
	fmt.Fprintf(&b, `<meta name="generator" content="dku">`+"\n")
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
	b.WriteString("</style>\n</head>\n<body>\n")

	b.WriteString(`<nav class="toc"><div class="toc-head">`)
	fmt.Fprintf(&b, `<a href="#top">%s</a><span>%s</span></div><ol>`, esc(d.Title), esc(d.Key))
	for _, s := range d.Sections {
		fmt.Fprintf(&b, `<li><a href="#%s">%s</a>`, s.ID, esc(s.Title))
		if len(s.Sections) > 0 {
			b.WriteString("<ol>")
			for _, sub := range s.Sections {
				fmt.Fprintf(&b, `<li><a href="#%s">%s</a></li>`, sub.ID, esc(sub.Title))
			}
			b.WriteString("</ol>")
		}
		b.WriteString("</li>")
	}
	b.WriteString("</ol></nav>\n<main>\n")

	b.WriteString(`<header id="top">`)
	fmt.Fprintf(&b, `<p class="eyebrow">Documentation du projet</p><h1>%s</h1>`, esc(d.Title))
	writeFields(&b, d.Fields)
	for _, blk := range d.Intro {
		writeBlock(&b, blk)
	}
	b.WriteString("</header>\n")
	for _, s := range d.Sections {
		writeSection(&b, s, 2)
	}
	fmt.Fprintf(&b, `<footer>Écrit par dku à partir de %s, le %s.</footer>`, esc(d.Instance), esc(frenchDate(d.ReadAt)))
	b.WriteString("\n</main>\n</body>\n</html>\n")
	return []byte(b.String())
}

func writeSection(b *strings.Builder, s Section, level int) {
	fmt.Fprintf(b, `<section id="%s" class="l%d">`, s.ID, level)
	fmt.Fprintf(b, `<h%d><a class="self" href="#%s">%s</a></h%d>`, level, s.ID, esc(s.Title), level)
	for _, blk := range s.Blocks {
		writeBlock(b, blk)
	}
	for _, sub := range s.Sections {
		writeSection(b, sub, min(level+1, 4))
	}
	b.WriteString("</section>\n")
}

func writeBlock(b *strings.Builder, blk Block) {
	switch v := blk.(type) {
	case Para:
		b.WriteString("<p>")
		writeInlines(b, v)
		b.WriteString("</p>")
	case Quiet:
		b.WriteString(`<p class="quiet">`)
		writeInlines(b, v)
		b.WriteString("</p>")
	case Note:
		b.WriteString(`<p class="note">`)
		writeInlines(b, v)
		b.WriteString("</p>")
	case Fields:
		writeFields(b, v)
	case Table:
		b.WriteString(`<div class="tw"><table><thead><tr>`)
		for _, h := range v.Head {
			fmt.Fprintf(b, "<th>%s</th>", esc(h))
		}
		b.WriteString("</tr></thead><tbody>")
		for _, row := range v.Rows {
			b.WriteString("<tr>")
			for i, cell := range row {
				if i < len(v.Mono) && v.Mono[i] {
					b.WriteString(`<td class="m">`)
				} else {
					b.WriteString("<td>")
				}
				writeInlines(b, cell)
				b.WriteString("</td>")
			}
			b.WriteString("</tr>")
		}
		b.WriteString("</tbody></table></div>")
	case Figure:
		if v.Wide {
			fmt.Fprintf(b, `<details class="wide"><summary>%s</summary>`, esc(v.Caption))
			fmt.Fprintf(b, `<div class="fig">%s</div></details>`, v.SVG)
			return
		}
		svg := v.SVG
		if !v.Natural {
			svg = fitted(svg)
		}
		fmt.Fprintf(b, `<figure><div class="fig">%s</div>`, svg)
		if v.Caption != "" {
			fmt.Fprintf(b, "<figcaption>%s</figcaption>", esc(v.Caption))
		}
		b.WriteString("</figure>")
	}
	b.WriteString("\n")
}

func writeFields(b *strings.Builder, fs Fields) {
	if len(fs) == 0 {
		return
	}
	b.WriteString(`<dl class="fields">`)
	for _, f := range fs {
		fmt.Fprintf(b, "<dt>%s</dt><dd>", esc(f.Label))
		writeInlines(b, f.Value)
		b.WriteString("</dd>")
	}
	b.WriteString("</dl>\n")
}

func writeInlines(b *strings.Builder, in []Inline) {
	for _, r := range in {
		t := softBreak(html.EscapeString(r.Text))
		switch {
		case r.Anchor != "":
			fmt.Fprintf(b, `<code id="%s">%s</code>`, r.Anchor, t)
		case r.Ref != "" && r.Mono:
			fmt.Fprintf(b, `<a href="#%s"><code>%s</code></a>`, r.Ref, t)
		case r.Ref != "":
			fmt.Fprintf(b, `<a href="#%s">%s</a>`, r.Ref, t)
		case r.Mono:
			fmt.Fprintf(b, "<code>%s</code>", t)
		default:
			b.WriteString(t)
		}
	}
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

// pageStyle is app.css's tokens and type, for a page that is read rather
// than worked in: a column of text, a table of contents beside it, and paper
// for print.
const pageStyle = `
:root{--bg:#fafafa;--bg-panel:#ffffff;--bg-elevated:#ffffff;--bg-hover:#f0f1f4;--border:rgba(0,0,0,.09);--border-strong:rgba(0,0,0,.17);--text:#16181d;--text-dim:#5f636b;--text-faint:#70757e;--accent:#5c49c9;--accent-soft:rgba(92,73,201,.10);--warn:#9a6a10;--warn-soft:rgba(154,106,16,.08);
--font:"Inter",-apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;--mono:"JetBrains Mono","SF Mono","Cascadia Mono",Consolas,monospace;color-scheme:light}
@media screen and (prefers-color-scheme:dark){:root{--bg:#0e0f11;--bg-panel:#1a1b1f;--bg-elevated:#232429;--bg-hover:#2b2c32;--border:rgba(255,255,255,.09);--border-strong:rgba(255,255,255,.16);--text:#ececef;--text-dim:#9b9fa8;--text-faint:#71757e;--accent:#8476ee;--accent-soft:rgba(114,98,230,.16);--warn:#ecb24f;--warn-soft:rgba(236,178,79,.08);color-scheme:dark}}
*{box-sizing:border-box}
html{scroll-behavior:smooth;scroll-padding-top:24px}
body{margin:0;background:var(--bg);color:var(--text);font:400 14px/1.6 var(--font);-webkit-font-smoothing:antialiased;display:grid;grid-template-columns:260px minmax(0,1fr)}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
code{font:500 12.5px/1.5 var(--mono);overflow-wrap:break-word}
a code{color:var(--accent)}
.toc{position:sticky;top:0;height:100vh;overflow:auto;padding:28px 18px 40px 22px;border-right:1px solid var(--border);background:var(--bg-panel);font-size:13px}
.toc-head{display:flex;flex-direction:column;margin-bottom:18px}
.toc-head a{color:var(--text);font-weight:600;font-size:14px}
.toc-head span{font:500 11.5px var(--mono);color:var(--text-faint)}
.toc ol{list-style:none;margin:0;padding:0}
.toc li{margin:2px 0}
.toc>ol>li>a{color:var(--text);font-weight:500}
.toc ol ol{margin:2px 0 10px 10px;padding-left:10px;border-left:1px solid var(--border)}
.toc ol ol a{color:var(--text-dim);display:block;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
main{padding:40px 48px 80px;max-width:1080px;min-width:0}
header{margin-bottom:40px}
.eyebrow{margin:0;color:var(--text-faint);font-size:12px;font-weight:500;letter-spacing:.04em;text-transform:uppercase}
h1{margin:4px 0 18px;font-size:28px;line-height:1.2;font-weight:600;letter-spacing:-.01em}
h2{margin:0 0 14px;font-size:20px;font-weight:600;padding-bottom:8px;border-bottom:1px solid var(--border)}
h3{margin:0 0 10px;font-size:16px;font-weight:600}
h4{margin:0 0 8px;font:600 14px var(--mono)}
h2 a.self,h3 a.self,h4 a.self{color:inherit}
section.l2{margin:0 0 48px}
section.l3,section.l4{margin:28px 0 0}
section.l4{padding-top:20px;border-top:1px solid var(--border)}
p{margin:0 0 12px;max-width:72ch}
.quiet{color:var(--text-faint);font-style:italic}
.note{padding:8px 12px;border-left:2px solid var(--warn);background:var(--warn-soft);color:var(--text);border-radius:0 6px 6px 0}
.fields{display:grid;grid-template-columns:max-content minmax(0,1fr);gap:4px 18px;margin:0 0 14px}
.fields dt{color:var(--text-faint)}
.fields dd{margin:0;min-width:0}
figure{margin:0 0 18px}
.fig{overflow:auto;border:1px solid var(--border);border-radius:10px;background:var(--bg)}
.fig svg{display:block}
figcaption{margin-top:6px;color:var(--text-faint);font-size:12.5px}
details.wide{margin:0 0 18px}
details.wide summary{cursor:pointer;color:var(--text-dim);margin-bottom:8px}
details.wide .fig{max-height:80vh}
.tw{overflow:auto;margin:0 0 14px;border:1px solid var(--border);border-radius:8px;background:var(--bg-elevated)}
table{border-collapse:collapse;width:100%;font-size:13px}
th{text-align:left;font-weight:500;color:var(--text-faint);padding:7px 12px;border-bottom:1px solid var(--border);white-space:nowrap}
td{padding:6px 12px;border-top:1px solid var(--border);vertical-align:top}
tbody tr:first-child td{border-top:0}
td.m{font:500 12.5px/1.5 var(--mono)}
td.m code{font-size:inherit}
footer{margin-top:64px;color:var(--text-faint);font-size:12px}
@media (max-width:860px){body{display:block}.toc{position:static;height:auto;border-right:0;border-bottom:1px solid var(--border)}main{padding:24px 16px 60px}}
@media print{body{display:block;background:#fff}.toc{display:none}main{max-width:none;padding:0}
section.l2{break-before:page}section.l4{break-inside:avoid}.fig{overflow:visible;border:0}.fig svg{max-width:100%;height:auto}
details.wide{display:none}.tw{overflow:visible;border:0}a{color:inherit}}
`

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
