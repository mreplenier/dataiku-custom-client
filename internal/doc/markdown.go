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
	for _, f := range d.Fields {
		fmt.Fprintf(&b, "- **%s** : %s\n", mdText(f.Label), mdInlines(f.Value))
	}
	b.WriteString("\n")
	for _, blk := range d.Intro {
		writeMDBlock(&b, blk, files)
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
			for _, cell := range row {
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
	for _, r := range in {
		t := mdText(r.Text)
		if r.Mono {
			t = mdCode(r.Text)
		}
		switch {
		case r.Anchor != "":
			fmt.Fprintf(&b, "<a id=\"%s\"></a>%s", r.Anchor, t)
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
