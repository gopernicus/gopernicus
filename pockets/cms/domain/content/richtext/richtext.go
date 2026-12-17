// Package richtext is the CMS rich-text document model: a closed, versioned
// subset of the ProseMirror/TipTap JSON schema, so a TipTap editor round-trips
// it natively, while the server validates every write and renders HTML that is
// escaped by construction. It is stdlib-only and owns no I/O.
//
// A document is stored as canonical JSON text (Canonical). Stored values that
// are not a document — legacy plain text written before rich text existed —
// are lifted to paragraphs on read by Parse, so no data migration is needed.
//
// The allowlist (nodes, marks, attributes) is the contract. Anything outside it
// is refused by Validate; attributes outside it are dropped by Normalize.
package richtext

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gopernicus/gopernicus/sdk"
)

// Node types in the allowlist. Names match TipTap's defaults so editor JSON
// needs no translation.
const (
	TypeDoc            = "doc"
	TypeParagraph      = "paragraph"
	TypeHeading        = "heading"
	TypeBulletList     = "bulletList"
	TypeOrderedList    = "orderedList"
	TypeListItem       = "listItem"
	TypeBlockquote     = "blockquote"
	TypeHorizontalRule = "horizontalRule"
	TypeHardBreak      = "hardBreak"
	TypeText           = "text"
)

// Mark types in the allowlist.
const (
	MarkBold   = "bold"
	MarkItalic = "italic"
	MarkLink   = "link"
)

// Limits that keep a hostile or runaway document bounded.
const (
	// MinHeadingLevel and MaxHeadingLevel bound heading levels. Level 1 is
	// reserved for the page title the theme renders.
	MinHeadingLevel = 2
	MaxHeadingLevel = 4
	// MaxDepth bounds node nesting (lists inside lists inside quotes).
	MaxDepth = 16
)

// Doc is a rich-text document: the root node, whose content is block nodes.
type Doc struct {
	Type    string `json:"type"`
	Content []Node `json:"content,omitempty"`
}

// Node is one document node. Text nodes carry Text and Marks; block nodes
// carry Content; Attrs holds the node's allowlisted attributes.
type Node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Content []Node         `json:"content,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []Mark         `json:"marks,omitempty"`
}

// Mark is an inline mark on a text node.
type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// IsEmpty reports whether the document has no content.
func (d Doc) IsEmpty() bool {
	return len(d.Content) == 0
}

// Parse reads a stored value. Empty input yields an empty document. Input that
// decodes as a JSON object with "type":"doc" is normalized and validated;
// anything else is legacy plain text and is lifted to paragraphs (blank lines
// separate paragraphs, a single newline becomes a hard break). An invalid
// document returns an error wrapping sdk.ErrInvalidInput.
func Parse(raw string) (Doc, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Doc{Type: TypeDoc}, nil
	}
	if d, ok := decodeDoc(trimmed); ok {
		return Normalize(d)
	}
	return FromPlainText(raw), nil
}

// ParseJSON reads a document from JSON, as nested inside a block field. Unlike
// Parse it never lifts plain text: the value must be a document object.
func ParseJSON(data []byte) (Doc, error) {
	d, ok := decodeDoc(strings.TrimSpace(string(data)))
	if !ok {
		return Doc{}, refuse("must be a rich-text document object")
	}
	return Normalize(d)
}

// decodeDoc decodes s as a document object; ok is false when s is not one.
func decodeDoc(s string) (Doc, bool) {
	if !strings.HasPrefix(s, "{") {
		return Doc{}, false
	}
	var d Doc
	if err := json.Unmarshal([]byte(s), &d); err != nil || d.Type != TypeDoc {
		return Doc{}, false
	}
	return d, true
}

// FromPlainText lifts plain text into a document: blank lines separate
// paragraphs and a single newline becomes a hard break.
func FromPlainText(s string) Doc {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	d := Doc{Type: TypeDoc}
	for _, para := range strings.Split(s, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		p := Node{Type: TypeParagraph}
		for i, line := range strings.Split(para, "\n") {
			if i > 0 {
				p.Content = append(p.Content, Node{Type: TypeHardBreak})
			}
			if line != "" {
				p.Content = append(p.Content, Node{Type: TypeText, Text: line})
			}
		}
		d.Content = append(d.Content, p)
	}
	return d
}

// Canonical returns the stored form of a document: compact JSON with a stable
// field order. An empty document is stored as "" so an unset body stays unset.
func Canonical(d Doc) string {
	if d.IsEmpty() {
		return ""
	}
	b, err := json.Marshal(d)
	if err != nil {
		// Doc holds only strings, numbers, bools, slices and maps of them.
		panic(fmt.Sprintf("richtext: marshal canonical doc: %v", err))
	}
	return string(b)
}

// NormalizeString parses raw (a document or legacy plain text), validates it,
// and returns its canonical stored form.
func NormalizeString(raw string) (string, error) {
	d, err := Parse(raw)
	if err != nil {
		return "", err
	}
	return Canonical(d), nil
}

// Normalize validates d against the allowlist and returns a cleaned copy:
// attributes outside the allowlist are dropped, attribute values are coerced
// to canonical types, and empty text nodes are removed. Unknown node or mark
// types, misplaced nodes, bad heading levels, unsafe link targets, and excess
// depth are refused with sdk.ErrInvalidInput.
func Normalize(d Doc) (Doc, error) {
	if d.Type != TypeDoc {
		return Doc{}, refuse(fmt.Sprintf("must have a %q root, got %q", TypeDoc, d.Type))
	}
	content, err := normalizeChildren(TypeDoc, d.Content, 1)
	if err != nil {
		return Doc{}, err
	}
	return Doc{Type: TypeDoc, Content: content}, nil
}

// allowedChildren lists the node types each container may hold.
var allowedChildren = map[string]map[string]bool{
	TypeDoc:         blockSet(),
	TypeBlockquote:  {TypeParagraph: true, TypeHeading: true, TypeBulletList: true, TypeOrderedList: true},
	TypeBulletList:  {TypeListItem: true},
	TypeOrderedList: {TypeListItem: true},
	TypeListItem:    {TypeParagraph: true, TypeBulletList: true, TypeOrderedList: true},
	TypeParagraph:   inlineSet(),
	TypeHeading:     inlineSet(),
}

func blockSet() map[string]bool {
	return map[string]bool{
		TypeParagraph: true, TypeHeading: true, TypeBulletList: true, TypeOrderedList: true,
		TypeBlockquote: true, TypeHorizontalRule: true,
	}
}

func inlineSet() map[string]bool {
	return map[string]bool{TypeText: true, TypeHardBreak: true}
}

func normalizeChildren(parent string, in []Node, depth int) ([]Node, error) {
	if depth > MaxDepth {
		return nil, refuse(fmt.Sprintf("nests deeper than %d levels", MaxDepth))
	}
	allowed := allowedChildren[parent]
	out := make([]Node, 0, len(in))
	for _, n := range in {
		if !allowed[n.Type] {
			return nil, refuse(fmt.Sprintf("%q is not allowed inside %q", n.Type, parent))
		}
		norm, keep, err := normalizeNode(n, depth)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, norm)
		}
	}
	return out, nil
}

// normalizeNode cleans one node; keep is false for nodes that carry nothing
// (an empty text node).
func normalizeNode(n Node, depth int) (Node, bool, error) {
	switch n.Type {
	case TypeText:
		if n.Text == "" {
			return Node{}, false, nil
		}
		marks, err := normalizeMarks(n.Marks)
		if err != nil {
			return Node{}, false, err
		}
		return Node{Type: TypeText, Text: n.Text, Marks: marks}, true, nil
	case TypeHardBreak, TypeHorizontalRule:
		return Node{Type: n.Type}, true, nil
	case TypeHeading:
		level, ok := intAttr(n.Attrs, "level")
		if !ok || level < MinHeadingLevel || level > MaxHeadingLevel {
			return Node{}, false, refuse(fmt.Sprintf("heading level must be %d–%d", MinHeadingLevel, MaxHeadingLevel))
		}
		content, err := normalizeChildren(n.Type, n.Content, depth+1)
		if err != nil {
			return Node{}, false, err
		}
		return Node{Type: TypeHeading, Attrs: map[string]any{"level": level}, Content: content}, true, nil
	case TypeOrderedList:
		content, err := normalizeChildren(n.Type, n.Content, depth+1)
		if err != nil {
			return Node{}, false, err
		}
		out := Node{Type: TypeOrderedList, Content: content}
		if start, ok := intAttr(n.Attrs, "start"); ok && start != 1 {
			out.Attrs = map[string]any{"start": start}
		}
		return out, true, nil
	default: // paragraph, bulletList, listItem, blockquote
		content, err := normalizeChildren(n.Type, n.Content, depth+1)
		if err != nil {
			return Node{}, false, err
		}
		return Node{Type: n.Type, Content: content}, true, nil
	}
}

func normalizeMarks(in []Mark) ([]Mark, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]Mark, 0, len(in))
	for _, m := range in {
		if seen[m.Type] {
			continue
		}
		seen[m.Type] = true
		switch m.Type {
		case MarkBold, MarkItalic:
			out = append(out, Mark{Type: m.Type})
		case MarkLink:
			attrs, err := normalizeLinkAttrs(m.Attrs)
			if err != nil {
				return nil, err
			}
			out = append(out, Mark{Type: MarkLink, Attrs: attrs})
		default:
			return nil, refuse(fmt.Sprintf("mark %q is not allowed", m.Type))
		}
	}
	return out, nil
}

// normalizeLinkAttrs keeps href and entryID. A link needs one of them; an href
// must pass SafeHref.
func normalizeLinkAttrs(attrs map[string]any) (map[string]any, error) {
	href, _ := attrs["href"].(string)
	entryID, _ := attrs["entryID"].(string)
	href = strings.TrimSpace(href)
	entryID = strings.TrimSpace(entryID)
	if href == "" && entryID == "" {
		return nil, refuse("a link needs an href or an entry")
	}
	out := map[string]any{}
	if href != "" {
		if !SafeHref(href) {
			return nil, refuse("has a link that is not an allowed URL")
		}
		out["href"] = href
	}
	if entryID != "" {
		out["entryID"] = entryID
	}
	return out, nil
}

// intAttr reads an integer attribute that JSON decoded as float64 (or that a
// caller set as an int).
func intAttr(attrs map[string]any, key string) (int, bool) {
	switch v := attrs[key].(type) {
	case float64:
		if v != float64(int(v)) {
			return 0, false
		}
		return int(v), true
	case int:
		return v, true
	default:
		return 0, false
	}
}

// SafeHref reports whether href is an allowed link target: an absolute http,
// https, mailto or tel URL, a root-relative path ("/about", never "//host"), or
// a fragment ("#section"). Control characters and whitespace are refused.
func SafeHref(href string) bool {
	if href == "" {
		return false
	}
	for _, r := range href {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\\' {
			return false
		}
	}
	if strings.HasPrefix(href, "#") {
		return true
	}
	if strings.HasPrefix(href, "/") {
		return !strings.HasPrefix(href, "//")
	}
	lower := strings.ToLower(href)
	for _, scheme := range []string{"https://", "http://", "mailto:", "tel:"} {
		if strings.HasPrefix(lower, scheme) && len(href) > len(scheme) {
			return true
		}
	}
	return false
}

// refuse builds a refusal of a rich-text value. It names no field: the caller
// knows which field holds the document and re-homes it there with RefuseAt.
func refuse(message string) error {
	return sdk.Refuse("", sdk.CodeInvalidFormat, message)
}

// RefuseAt re-homes a refusal from this package (Parse, ParseJSON, Normalize,
// NormalizeString) at field, keeping its message, so the caller's response
// names the field that holds the document. Any other error is wrapped with the
// field name and returned.
func RefuseAt(field string, err error) error {
	var ve *sdk.ValidationError
	if errors.As(err, &ve) && len(ve.Violations) > 0 {
		v := ve.Violations[0]
		return sdk.Refuse(field, v.Code, v.Message)
	}
	return fmt.Errorf("%s: %w", field, err)
}
