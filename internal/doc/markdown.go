package doc

import (
	"fmt"
	"strings"
)

// Markdown writes the document as a README.md with its pictures in img/ —
// the shape a Git forge shows as a project's page without being asked, and
// that a wiki takes as it is. Keyed by path relative to the folder.
//
// The pictures are files rather than inline: forges strip an <svg> written
// into Markdown, and keep an image they can link to.
func (d *Document) Markdown() map[string][]byte {
	files := map[string][]byte{}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", mdText(d.Title))
	if d.Description != "" {
		fmt.Fprintf(&b, "%s\n\n", mdText(d.Description))
	} else {
		b.WriteString("*Le projet n'a pas de description dans DSS.*\n\n")
	}
	fmt.Fprintf(&b, "- **Projet** : %s\n- **Instance** : %s\n", mdCode(d.Key), mdText(d.Instance))
	if d.Owner != "" {
		fmt.Fprintf(&b, "- **Propriétaire** : %s\n", mdText(d.Owner))
	}
	if len(d.Tags) > 0 {
		fmt.Fprintf(&b, "- **Tags** : %s\n", mdText(strings.Join(d.Tags, ", ")))
	}
	fmt.Fprintf(&b, "- **Lu le** : %s\n\n", mdText(frenchDate(d.ReadAt)))
	for _, n := range d.Notes {
		fmt.Fprintf(&b, "> **À noter** : %s\n\n", mdText(n))
	}
	if len(d.Stats) > 0 {
		b.WriteString("|")
		for _, st := range d.Stats {
			fmt.Fprintf(&b, " %s |", mdCell(mdText(st.Label)))
		}
		b.WriteString("\n|")
		for range d.Stats {
			b.WriteString(" ---: |")
		}
		b.WriteString("\n|")
		for _, st := range d.Stats {
			v := "**" + mdText(st.Value) + "**"
			if st.Sub != "" {
				v += " (" + mdText(st.Sub) + ")"
			}
			fmt.Fprintf(&b, " %s |", v)
		}
		b.WriteString("\n\n")
	}
	b.WriteString("## Sommaire\n\n")
	for _, s := range d.Sections {
		fmt.Fprintf(&b, "- [%s](#%s)\n", mdText(s.Title), s.ID)
		if s.ID == "zones" {
			for _, sub := range s.Sections {
				fmt.Fprintf(&b, "  - [%s](#%s)\n", mdText(sub.Title), sub.ID)
			}
		}
	}
	b.WriteString("\n")
	for _, s := range d.Sections {
		writeMDSection(&b, s, 2, files)
	}
	fmt.Fprintf(&b, "---\n\n*Écrit par dku à partir de %s, le %s.*\n", mdText(d.Instance), mdText(frenchDate(d.ReadAt)))
	files["README.md"] = []byte(b.String())
	return files
}

func writeMDSection(b *strings.Builder, s Section, level int, files map[string][]byte) {
	// An explicit anchor: the one a forge derives from a heading changes with
	// its accents and its punctuation, and differs from one forge to another.
	fmt.Fprintf(b, "<a id=\"%s\"></a>\n\n%s %s\n\n", s.ID, strings.Repeat("#", level), mdText(s.Title))
	for _, blk := range s.Blocks {
		writeMDBlock(b, blk, files)
	}
	for _, sub := range s.Sections {
		writeMDSection(b, sub, min(level+1, 4), files)
	}
}

func writeMDBlock(b *strings.Builder, blk Block, files map[string][]byte) {
	switch v := blk.(type) {
	case Para:
		fmt.Fprintf(b, "%s\n\n", mdInlines(v))
	case Quiet:
		fmt.Fprintf(b, "*%s*\n\n", mdInlines(v))
	case Note:
		fmt.Fprintf(b, "> **À noter** : %s\n\n", mdInlines(v))
	case Shares:
		parts := make([]string, len(v))
		for i, sh := range v {
			parts[i] = fmt.Sprintf("%s (%d)", mdText(sh.Label), sh.Count)
		}
		fmt.Fprintf(b, "- **Stockage des datasets** : %s\n\n", strings.Join(parts, ", "))
	case Meter:
		fmt.Fprintf(b, "*%s*\n\n", mdText(meterText(v)))
	case Fields:
		for _, f := range v {
			fmt.Fprintf(b, "- **%s** : %s\n", mdText(f.Label), mdInlines(f.Value))
		}
		b.WriteString("\n")
	case Table:
		b.WriteString("|")
		for _, h := range v.Head {
			fmt.Fprintf(b, " %s |", mdCell(mdText(h)))
		}
		b.WriteString("\n|")
		for range v.Head {
			b.WriteString(" --- |")
		}
		b.WriteString("\n")
		for _, row := range v.Rows {
			b.WriteString("|")
			for i, cell := range row {
				if i < len(v.Cols) && v.Cols[i] == "type" && len(cell) > 0 {
					cell = []Inline{code(cell[0].Text)}
				}
				fmt.Fprintf(b, " %s |", mdCell(mdInlines(cell)))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	case Figure:
		path := "img/" + v.Name
		files[path] = v.SVG
		if v.Wide {
			fmt.Fprintf(b, "[%s](%s)\n\n", mdText(v.Caption), path)
			return
		}
		fmt.Fprintf(b, "![%s](%s)\n\n", mdText(v.Caption), path)
	}
}

func mdInlines(in []Inline) string {
	var b strings.Builder
	for i, r := range in {
		// Zones come as chips with nothing between them, which a page spaces
		// and plain text has to separate.
		if i > 0 && r.Swatch != "" && in[i-1].Swatch != "" {
			b.WriteString(", ")
		}
		t := mdText(r.Text)
		if r.Mono {
			t = mdCode(r.Text)
		}
		switch {
		case r.Anchor != "":
			fmt.Fprintf(&b, "<a id=\"%s\"></a>%s", r.Anchor, t)
		case r.Ref != "" && r.Count > 0:
			fmt.Fprintf(&b, "[%s](#%s) (%d)", t, r.Ref, r.Count)
		case r.Ref != "":
			fmt.Fprintf(&b, "[%s](#%s)", t, r.Ref)
		default:
			b.WriteString(t)
		}
	}
	return b.String()
}

var mdEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "#", `\#`)

// mdText is prose with the characters Markdown would read as markup escaped:
// a name with underscores is a name, not an emphasis.
func mdText(s string) string { return mdEscaper.Replace(s) }

// mdCode is a name in backticks, with enough of them that a backtick in the
// name does not end it.
func mdCode(s string) string {
	if s == "" {
		return ""
	}
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		return fence + " " + s + " " + fence
	}
	return fence + s + fence
}

// mdCell keeps a table cell on its row: a pipe would end it, a newline the row.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.Join(strings.Fields(s), " ")
}
