package content

import (
	"encoding/json"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
)

// Limits on structured field values, enforced on every write.
const (
	// MaxNestingDepth bounds how deep blocks and list fields may nest: every
	// descent into a blocks or list value counts one level, the top-level field
	// included. A two-column block (level 1) holding an accordion (level 2)
	// whose items (level 3) are rich text fits; deeper trees are refused.
	MaxNestingDepth = 4
	// MaxFieldValueBytes bounds one stored field value (and Entry.Body).
	MaxFieldValueBytes = 1 << 20
	// maxItemIDLen bounds a block or list item ID.
	maxItemIDLen = 64
)

// BlockDef declares one block type for flexible layouts (the ACF "layout"
// analog): its type name, editor label and help, and its fields. Fields reuse
// FieldDef and every field kind, so a block may itself hold a blocks slot (a
// two-column block) or a list (carousel slides). BlockDefs are code, registered
// on the Registry like content types.
type BlockDef struct {
	Type   string     // "hero", or "plugin/name" for a plugin's block
	Label  string     // editor label; "" → derived from Type
	Help   string     // optional editor help text
	Fields []FieldDef // the block's fields
}

// DisplayLabel returns Label, or Type when no label is set.
func (b BlockDef) DisplayLabel() string {
	if b.Label != "" {
		return b.Label
	}
	return b.Type
}

// Field returns the FieldDef with the given key and whether it was found.
func (b BlockDef) Field(key string) (FieldDef, bool) {
	return fieldByKey(b.Fields, key)
}

// Option is one choice of a select field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Data is the field data of a block or list item: each key's canonical JSON
// value. Typed accessors mirror Fields; a missing or mistyped key yields the
// zero value, so templates stay total.
type Data map[string]json.RawMessage

// Block is one block in a blocks field: a stable editor-minted ID (unique within
// the field's whole tree), its registered type, and its data.
type Block struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data Data   `json:"data,omitempty"`
}

// ListItem is one item of a list (repeater) field.
type ListItem struct {
	ID   string `json:"id"`
	Data Data   `json:"data,omitempty"`
}

// Link is the value of a link field: an href, an internal entry, or both (the
// entry wins when it resolves), with an optional label.
type Link struct {
	Href    string `json:"href,omitempty"`
	EntryID string `json:"entryID,omitempty"`
	Label   string `json:"label,omitempty"`
	NewTab  bool   `json:"newTab,omitempty"`
}

// IsZero reports whether the link points nowhere.
func (l Link) IsZero() bool {
	return l.Href == "" && l.EntryID == ""
}

// String returns key as a string (text, image, relation, select, date), or "".
func (d Data) String(key string) string {
	var s string
	_ = json.Unmarshal(d[key], &s)
	return s
}

// Float returns key as a number, or 0.
func (d Data) Float(key string) float64 {
	var f float64
	_ = json.Unmarshal(d[key], &f)
	return f
}

// Int returns key as an integer (truncated), or 0.
func (d Data) Int(key string) int {
	return int(d.Float(key))
}

// Bool returns key as a boolean, or false.
func (d Data) Bool(key string) bool {
	var b bool
	_ = json.Unmarshal(d[key], &b)
	return b
}

// Time returns key parsed as an RFC3339 timestamp (UTC), or the zero time.
func (d Data) Time(key string) time.Time {
	t, err := time.Parse(time.RFC3339, d.String(key))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// RichText returns key as a rich-text document, or the empty document.
func (d Data) RichText(key string) richtext.Doc {
	doc, err := richtext.ParseJSON(d[key])
	if err != nil {
		return richtext.Doc{Type: richtext.TypeDoc}
	}
	return doc
}

// Link returns key as a Link, or the zero Link.
func (d Data) Link(key string) Link {
	var l Link
	_ = json.Unmarshal(d[key], &l)
	return l
}

// List returns key as list items, or nil.
func (d Data) List(key string) []ListItem {
	var items []ListItem
	_ = json.Unmarshal(d[key], &items)
	return items
}

// Blocks returns key as blocks, or nil.
func (d Data) Blocks(key string) []Block {
	var blocks []Block
	_ = json.Unmarshal(d[key], &blocks)
	return blocks
}

// Raw returns key's canonical JSON, for a registered (plugin) kind to decode.
func (d Data) Raw(key string) json.RawMessage {
	return d[key]
}

// FieldKindDef registers a field kind beyond the core set (a plugin's kind).
// Its values are JSON: Validate receives the field's definition and a JSON
// value (never null) and returns the canonical JSON to store, or an error
// wrapping sdk.ErrInvalidInput. The same Validate runs for a top-level entry
// field and for the field nested inside a block or list item.
type FieldKindDef struct {
	Name     FieldKind // must contain "/", e.g. "map/location"
	Validate func(def FieldDef, value json.RawMessage) (json.RawMessage, error)
}

// Ref is a reference found inside an entry's field values, for the service to
// verify against the store.
type Ref struct {
	Path  string    // field path, e.g. "layout.b1.cta" (for error messages)
	Kind  FieldKind // KindRelation, KindImage, or KindLink (an internal link)
	ID    string    // the referenced entry or asset ID
	RelTo string    // KindRelation: the required target type
}
