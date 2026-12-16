package richtext

import (
	"html"
	"strconv"
	"strings"
)

// LinkResolver maps an internal link's entry ID to its public URL. ok is false
// when the entry cannot be linked (missing or unpublished); the text then
// renders unlinked.
type LinkResolver func(entryID string) (url string, ok bool)

// HTMLOptions configures HTML rendering.
type HTMLOptions struct {
	// ResolveLink resolves links that carry an entryID. Nil leaves those links
	// on their href, or unlinked when they have none.
	ResolveLink LinkResolver
}

// HTML renders d as HTML. Output is escaped by construction: every text value
// is HTML-escaped, only allowlisted elements are emitted, node and mark types
// outside the allowlist are skipped, and a link renders only when its target
// passes SafeHref. It is therefore safe on any Doc, validated or not.
func HTML(d Doc, opts HTMLOptions) string {
	var b strings.Builder
	writeNodes(&b, d.Content, opts, 1)
	return b.String()
}

// RenderString is Parse followed by HTML, for a stored value. A value that does
// not parse as a valid document renders as escaped plain text, so a bad row
// never breaks a page.
func RenderString(raw string, opts HTMLOptions) string {
	d, err := Parse(raw)
	if err != nil {
		d = FromPlainText(raw)
	}
	return HTML(d, opts)
}

func writeNodes(b *strings.Builder, nodes []Node, opts HTMLOptions, depth int) {
	if depth > MaxDepth {
		return
	}
	for _, n := range nodes {
		writeNode(b, n, opts, depth)
	}
}

func writeNode(b *strings.Builder, n Node, opts HTMLOptions, depth int) {
	switch n.Type {
	case TypeParagraph:
		wrap(b, "p", n.Content, opts, depth)
	case TypeHeading:
		level, ok := intAttr(n.Attrs, "level")
		if !ok || level < MinHeadingLevel || level > MaxHeadingLevel {
			level = MinHeadingLevel
		}
		wrap(b, "h"+strconv.Itoa(level), n.Content, opts, depth)
	case TypeBulletList:
		wrap(b, "ul", n.Content, opts, depth)
	case TypeOrderedList:
		if start, ok := intAttr(n.Attrs, "start"); ok && start != 1 {
			b.WriteString(`<ol start="` + strconv.Itoa(start) + `">`)
			writeNodes(b, n.Content, opts, depth+1)
			b.WriteString("</ol>")
			return
		}
		wrap(b, "ol", n.Content, opts, depth)
	case TypeListItem:
		wrap(b, "li", n.Content, opts, depth)
	case TypeBlockquote:
		wrap(b, "blockquote", n.Content, opts, depth)
	case TypeHorizontalRule:
		b.WriteString("<hr>")
	case TypeHardBreak:
		b.WriteString("<br>")
	case TypeText:
		writeText(b, n, opts)
	}
}

func wrap(b *strings.Builder, tag string, content []Node, opts HTMLOptions, depth int) {
	b.WriteString("<" + tag + ">")
	writeNodes(b, content, opts, depth+1)
	b.WriteString("</" + tag + ">")
}

// writeText renders a text node with its marks in a fixed nesting order
// (link outermost, then bold, then italic) so output is deterministic.
func writeText(b *strings.Builder, n Node, opts HTMLOptions) {
	var bold, italic bool
	var href string
	for _, m := range n.Marks {
		switch m.Type {
		case MarkBold:
			bold = true
		case MarkItalic:
			italic = true
		case MarkLink:
			href = linkTarget(m.Attrs, opts)
		}
	}
	if href != "" {
		b.WriteString(`<a href="` + html.EscapeString(href) + `">`)
	}
	if bold {
		b.WriteString("<strong>")
	}
	if italic {
		b.WriteString("<em>")
	}
	b.WriteString(html.EscapeString(n.Text))
	if italic {
		b.WriteString("</em>")
	}
	if bold {
		b.WriteString("</strong>")
	}
	if href != "" {
		b.WriteString("</a>")
	}
}

// linkTarget picks a link's URL: the resolved entry URL when the link carries an
// entryID and the resolver knows it, otherwise its href. A target that fails
// SafeHref yields "" (render unlinked).
func linkTarget(attrs map[string]any, opts HTMLOptions) string {
	if entryID, _ := attrs["entryID"].(string); entryID != "" && opts.ResolveLink != nil {
		if url, ok := opts.ResolveLink(entryID); ok && SafeHref(url) {
			return url
		}
	}
	href, _ := attrs["href"].(string)
	if SafeHref(href) {
		return href
	}
	return ""
}

// PlainText returns the document's text: blocks separated by a blank line,
// hard breaks and list items on their own lines. It is the source for excerpts,
// meta descriptions, and the interim plain-text editor.
func PlainText(d Doc) string {
	var blocks []string
	for _, n := range d.Content {
		if s := strings.TrimSpace(blockText(n)); s != "" {
			blocks = append(blocks, s)
		}
	}
	return strings.Join(blocks, "\n\n")
}

func blockText(n Node) string {
	switch n.Type {
	case TypeParagraph, TypeHeading:
		return inlineText(n.Content)
	case TypeBulletList, TypeOrderedList:
		var lines []string
		for _, item := range n.Content {
			if s := strings.TrimSpace(blockText(item)); s != "" {
				lines = append(lines, s)
			}
		}
		return strings.Join(lines, "\n")
	case TypeListItem, TypeBlockquote:
		var parts []string
		for _, c := range n.Content {
			if s := strings.TrimSpace(blockText(c)); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func inlineText(nodes []Node) string {
	var b strings.Builder
	for _, n := range nodes {
		switch n.Type {
		case TypeText:
			b.WriteString(n.Text)
		case TypeHardBreak:
			b.WriteString("\n")
		}
	}
	return b.String()
}
