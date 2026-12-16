package content

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
)

// FieldKind is the type tag of a custom field value. It governs how a raw
// stored string is validated and coerced and which input an editor renders.
// The core kinds below are always present; a plugin registers more with
// Registry.RegisterKind (a registered kind's name contains a "/", e.g.
// "map/location"). This opens the v1 closed set (locked decision 7), per the
// cms-ui-direction ruling.
type FieldKind string

// Core field kinds.
const (
	KindText     FieldKind = "text"
	KindRichText FieldKind = "richtext" // a rich-text document (package richtext), stored as canonical JSON
	KindNumber   FieldKind = "number"
	KindBool     FieldKind = "bool"
	KindDate     FieldKind = "date"
	KindImage    FieldKind = "image"    // media asset reference (asset ID)
	KindRelation FieldKind = "relation" // reference to another entry (entry ID)
	KindLink     FieldKind = "link"     // a Link object, stored as JSON
	KindSelect   FieldKind = "select"   // one of FieldDef.Options' values
	KindList     FieldKind = "list"     // a repeater: []ListItem over FieldDef.Fields, stored as JSON
	KindBlocks   FieldKind = "blocks"   // a block slot: []Block over registered BlockDefs, stored as JSON
)

// Valid reports whether k is a core field kind. Kinds registered by plugins are
// known to the Registry, not to this method.
func (k FieldKind) Valid() bool {
	switch k {
	case KindText, KindRichText, KindNumber, KindBool, KindDate, KindImage, KindRelation,
		KindLink, KindSelect, KindList, KindBlocks:
		return true
	default:
		return false
	}
}

// composite reports whether k's value is JSON (a document, object or array)
// rather than a scalar string.
func (k FieldKind) composite() bool {
	switch k {
	case KindRichText, KindLink, KindList, KindBlocks:
		return true
	default:
		return false
	}
}

// Value is a single custom-field value, stored as a (kind, raw string) pair in
// entry_fields. The kind is persisted alongside the raw text so reads can coerce
// without consulting the schema. Raw encodings: number → strconv int/float,
// bool → "true"/"false", date → RFC3339, relation → entry ID, image → asset ID,
// select → the option value, text → the text itself; richtext, link, list,
// blocks and registered kinds → canonical JSON. Legacy richtext values that
// are plain text are lifted to a document on read (RichText).
type Value struct {
	Kind FieldKind
	Raw  string
}

// Fields is the dynamic custom-field bag carried by an Entry. The typed
// accessors are the "typed edge": templates read e.Fields.String("subtitle")
// rather than reaching into raw strings. Missing keys return the zero value.
type Fields map[string]Value

// String returns the raw text of key (the underlying string of any kind; for a
// JSON-valued kind, its JSON), or "" when absent.
func (f Fields) String(key string) string {
	return f[key].Raw
}

// Int returns key parsed as an integer, or 0 when absent or unparseable.
func (f Fields) Int(key string) int {
	n, err := strconv.Atoi(f[key].Raw)
	if err != nil {
		return 0
	}
	return n
}

// Float returns key parsed as a float, or 0 when absent or unparseable.
func (f Fields) Float(key string) float64 {
	v, err := strconv.ParseFloat(f[key].Raw, 64)
	if err != nil {
		return 0
	}
	return v
}

// Bool returns key parsed as a boolean ("true" → true), or false otherwise.
func (f Fields) Bool(key string) bool {
	return f[key].Raw == "true"
}

// Time returns key parsed as an RFC3339 timestamp (UTC), or the zero time when
// absent or unparseable.
func (f Fields) Time(key string) time.Time {
	t, err := time.Parse(time.RFC3339, f[key].Raw)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// Relation returns the target entry ID stored under key, or "" when absent.
func (f Fields) Relation(key string) string {
	return f[key].Raw
}

// Image returns the media asset ID stored under key, or "" when absent.
func (f Fields) Image(key string) string {
	return f[key].Raw
}

// RichText returns key parsed as a rich-text document. An absent key, or a
// stored value that is not a valid document, yields the empty document or the
// value lifted as plain text (never an error), so templates stay total.
func (f Fields) RichText(key string) richtext.Doc {
	d, err := richtext.Parse(f[key].Raw)
	if err != nil {
		return richtext.FromPlainText(f[key].Raw)
	}
	return d
}

// Link returns key decoded as a Link, or the zero Link.
func (f Fields) Link(key string) Link {
	var l Link
	_ = json.Unmarshal([]byte(f[key].Raw), &l)
	return l
}

// List returns key decoded as list items, or nil.
func (f Fields) List(key string) []ListItem {
	var items []ListItem
	_ = json.Unmarshal([]byte(f[key].Raw), &items)
	return items
}

// Blocks returns key decoded as blocks, or nil.
func (f Fields) Blocks(key string) []Block {
	var blocks []Block
	_ = json.Unmarshal([]byte(f[key].Raw), &blocks)
	return blocks
}
