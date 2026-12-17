package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/sdk"
)

// ValidateFields checks a custom-field bag against the type's FieldDefs and
// returns a normalized copy: every value tagged with its declared kind and
// coerced to canonical form. It enforces required fields, per-kind validity
// (scalars, rich-text documents, links, lists and block trees, recursively),
// the nesting depth and the per-value size limit. Relation existence is NOT
// checked here — that needs the store; ValidateEntryFields returns the
// references for the service to verify. An unknown key or invalid value is an
// *sdk.ValidationError (it unwraps to sdk.ErrInvalidInput) whose one violation
// names the dotted, ID-based field path under FieldPath, e.g.
// "fields.layout.<blockId>.title".
func (r *Registry) ValidateFields(typeSlug string, in Fields) (Fields, error) {
	out, _, err := r.ValidateEntryFields(typeSlug, in)
	return out, err
}

// ValidateEntryFields is ValidateFields that also returns every relation
// reference found in the values, top-level and nested, for the service to
// verify against the store. A Ref's Path is the bare data path
// ("layout.<blockId>.entry"); pass it through FieldPath to name it in a
// refusal.
func (r *Registry) ValidateEntryFields(typeSlug string, in Fields) (Fields, []Ref, error) {
	out, refs, err := r.validateEntryFields(typeSlug, in)
	var ve *sdk.ValidationError
	if errors.As(err, &ve) && len(ve.Violations) > 0 {
		v := ve.Violations[0]
		return nil, nil, sdk.Refuse(FieldPath(v.Field), v.Code, v.Message)
	}
	return out, refs, err
}

// FieldPath names a custom field's data path (a key, or a dotted, ID-based
// path inside it) as a refusal's field: custom fields sit under "fields", as
// in an entry write's body, so they never collide with spine fields such as
// "title".
func FieldPath(path string) string {
	return "fields." + path
}

// validateEntryFields is ValidateEntryFields with bare data paths in its
// refusals.
func (r *Registry) validateEntryFields(typeSlug string, in Fields) (Fields, []Ref, error) {
	ct, ok := r.types[typeSlug]
	if !ok {
		return nil, nil, fmt.Errorf("content type %q not registered: %w", typeSlug, sdk.ErrNotFound)
	}
	for key := range in {
		if _, declared := ct.Field(key); !declared {
			return nil, nil, sdk.Refuse(key, sdk.CodeUnknownField, fmt.Sprintf("is not a field of content type %q", typeSlug))
		}
	}
	v := &validator{r: r, ids: map[string]bool{}}
	out := make(Fields, len(ct.Fields))
	for _, def := range ct.Fields {
		raw := strings.TrimSpace(in[def.Key].Raw)
		if len(raw) > MaxFieldValueBytes {
			return nil, nil, sdk.Refuse(def.Key, sdk.CodeInvalidFormat, fmt.Sprintf("is larger than %d bytes", MaxFieldValueBytes))
		}
		norm := ""
		if raw != "" {
			var err error
			if norm, err = v.top(def, raw); err != nil {
				return nil, nil, err
			}
		}
		if norm == "" {
			if def.Required {
				return nil, nil, sdk.Refuse(def.Key, sdk.CodeRequired, "is required")
			}
			continue
		}
		out[def.Key] = Value{Kind: def.Kind, Raw: norm}
	}
	return out, v.refs, nil
}

// validator carries the state of one entry's validation: the item IDs seen so
// far (unique across each field's tree) and the references collected.
type validator struct {
	r    *Registry
	ids  map[string]bool
	refs []Ref
}

// top validates a top-level entry field's raw stored string. Scalar kinds keep
// their historical string encodings; richtext accepts a document or legacy
// plain text; every other kind is JSON. An empty result means "absent".
func (v *validator) top(def FieldDef, raw string) (string, error) {
	switch def.Kind {
	case KindNumber:
		if _, err := strconv.ParseFloat(raw, 64); err != nil {
			return "", sdk.Refuse(def.Key, sdk.CodeInvalidFormat, "must be a number")
		}
		return raw, nil
	case KindBool:
		if raw != "true" && raw != "false" {
			return "", sdk.Refuse(def.Key, sdk.CodeInvalidFormat, "must be true or false")
		}
		return raw, nil
	case KindDate:
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return "", sdk.Refuse(def.Key, sdk.CodeInvalidFormat, "must be an RFC3339 date")
		}
		return t.UTC().Format(time.RFC3339), nil
	case KindText, KindImage:
		return raw, nil
	case KindRelation:
		v.refs = append(v.refs, Ref{Path: def.Key, Kind: KindRelation, ID: raw, RelTo: def.RelTo})
		return raw, nil
	case KindSelect:
		if !hasOption(def, raw) {
			return "", sdk.Refuse(def.Key, sdk.CodeInvalidFormat, "must be one of "+optionValues(def))
		}
		return raw, nil
	case KindRichText:
		norm, err := richtext.NormalizeString(raw)
		if err != nil {
			return "", richtext.RefuseAt(def.Key, err)
		}
		return norm, nil
	}
	if !json.Valid([]byte(raw)) {
		return "", sdk.Refuse(def.Key, sdk.CodeInvalidFormat, "must be JSON")
	}
	out, err := v.value(def, json.RawMessage(raw), def.Key, 1)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// value validates one JSON value against def and returns its canonical JSON, or
// nil when the value is absent (null, an empty list, an empty document, a link
// to nowhere). depth counts blocks/list levels, starting at 1.
func (v *validator) value(def FieldDef, data json.RawMessage, path string, depth int) (json.RawMessage, error) {
	if isNull(data) {
		return nil, nil
	}
	switch def.Kind {
	case KindText, KindImage, KindRelation, KindSelect, KindDate:
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a string")
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		switch def.Kind {
		case KindSelect:
			if !hasOption(def, s) {
				return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, "must be one of "+optionValues(def))
			}
		case KindDate:
			t, err := time.Parse(time.RFC3339, s)
			if err != nil {
				return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, "must be an RFC3339 date")
			}
			s = t.UTC().Format(time.RFC3339)
		case KindRelation:
			v.refs = append(v.refs, Ref{Path: path, Kind: KindRelation, ID: s, RelTo: def.RelTo})
		}
		return json.Marshal(s)
	case KindNumber:
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var n json.Number
		if err := dec.Decode(&n); err != nil {
			return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a number")
		}
		if _, err := n.Float64(); err != nil {
			return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a number")
		}
		return json.RawMessage(n.String()), nil
	case KindBool:
		var b bool
		if err := json.Unmarshal(data, &b); err != nil {
			return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be true or false")
		}
		return json.Marshal(b)
	case KindRichText:
		d, err := richtext.ParseJSON(data)
		if err != nil {
			return nil, richtext.RefuseAt(path, err)
		}
		if c := richtext.Canonical(d); c != "" {
			return json.RawMessage(c), nil
		}
		return nil, nil
	case KindLink:
		return v.link(data, path)
	case KindList:
		return v.list(def, data, path, depth)
	case KindBlocks:
		return v.blocks(def, data, path, depth)
	}
	kd, ok := v.r.kinds[def.Kind]
	if !ok {
		return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("has unknown kind %q", def.Kind))
	}
	out, err := kd.Validate(def, data)
	if err != nil {
		return nil, refuseAt(path, err, fmt.Sprintf("is not a valid %s value", def.Kind))
	}
	if !json.Valid(out) {
		return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("kind %q returned invalid JSON", def.Kind))
	}
	return out, nil
}

func (v *validator) link(data json.RawMessage, path string) (json.RawMessage, error) {
	var l Link
	if err := strictUnmarshal(data, &l); err != nil {
		return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a link object (href, entryID, label, newTab)")
	}
	l.Href = strings.TrimSpace(l.Href)
	l.EntryID = strings.TrimSpace(l.EntryID)
	l.Label = strings.TrimSpace(l.Label)
	if l.IsZero() {
		return nil, nil
	}
	if l.Href != "" && !richtext.SafeHref(l.Href) {
		return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, "is not an allowed URL")
	}
	return json.Marshal(l)
}

func (v *validator) list(def FieldDef, data json.RawMessage, path string, depth int) (json.RawMessage, error) {
	if depth > MaxNestingDepth {
		return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("nests deeper than %d levels", MaxNestingDepth))
	}
	var items []ListItem
	if err := strictUnmarshal(data, &items); err != nil {
		return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a list of {id, data} items")
	}
	if len(items) == 0 {
		return nil, nil
	}
	for i := range items {
		if err := v.claimID(items[i].ID, path); err != nil {
			return nil, err
		}
		itemPath := path + "." + items[i].ID
		clean, err := v.data(def.Fields, items[i].Data, itemPath, depth+1)
		if err != nil {
			return nil, err
		}
		items[i].Data = clean
	}
	return json.Marshal(items)
}

func (v *validator) blocks(def FieldDef, data json.RawMessage, path string, depth int) (json.RawMessage, error) {
	if depth > MaxNestingDepth {
		return nil, sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("nests deeper than %d levels", MaxNestingDepth))
	}
	var blocks []Block
	if err := strictUnmarshal(data, &blocks); err != nil {
		return nil, sdk.Refuse(path, sdk.CodeInvalidType, "must be a list of {id, type, data} blocks")
	}
	if len(blocks) == 0 {
		return nil, nil
	}
	for i := range blocks {
		b := &blocks[i]
		if err := v.claimID(b.ID, path); err != nil {
			return nil, err
		}
		bd, ok := v.r.blocks[b.Type]
		if !ok {
			return nil, sdk.Refuse(path+"."+b.ID, sdk.CodeInvalidFormat, fmt.Sprintf("has unregistered block type %q", b.Type))
		}
		if len(def.Blocks) > 0 && !slices.Contains(def.Blocks, b.Type) {
			return nil, sdk.Refuse(path+"."+b.ID, sdk.CodeInvalidFormat, fmt.Sprintf("block type %q is not allowed here", b.Type))
		}
		clean, err := v.data(bd.Fields, b.Data, path+"."+b.ID, depth+1)
		if err != nil {
			return nil, err
		}
		b.Data = clean
	}
	return json.Marshal(blocks)
}

// data validates a block's or list item's field data against defs.
func (v *validator) data(defs []FieldDef, in Data, path string, depth int) (Data, error) {
	for key := range in {
		if _, ok := fieldByKey(defs, key); !ok {
			return nil, sdk.Refuse(path+"."+key, sdk.CodeUnknownField, "is not a field of this block or item")
		}
	}
	out := make(Data, len(defs))
	for _, def := range defs {
		val, err := v.value(def, in[def.Key], path+"."+def.Key, depth)
		if err != nil {
			return nil, err
		}
		if val == nil {
			if def.Required {
				return nil, sdk.Refuse(path+"."+def.Key, sdk.CodeRequired, "is required")
			}
			continue
		}
		out[def.Key] = val
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// claimID checks an item/block ID's shape and that it is unique in the tree.
func (v *validator) claimID(id, path string) error {
	if id == "" || len(id) > maxItemIDLen {
		return sdk.Refuse(path, sdk.CodeInvalidFormat, "has an item with a missing or over-long id")
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("item id %q may hold only letters, digits, - and _", id))
		}
	}
	if v.ids[id] {
		return sdk.Refuse(path, sdk.CodeInvalidFormat, fmt.Sprintf("repeats item id %q", id))
	}
	v.ids[id] = true
	return nil
}

// refuseAt re-homes a nested validator's refusal (rich text, a plugin kind) at
// path. A ValidationError keeps its code and message. A plain error wrapping
// sdk.ErrInvalidInput gets msg: its text is never copied into a violation
// (guard G23). Any other error is not a refusal and passes through.
func refuseAt(path string, err error, msg string) error {
	var ve *sdk.ValidationError
	if errors.As(err, &ve) && len(ve.Violations) > 0 {
		v := ve.Violations[0]
		if v.Field != "" {
			path += "." + v.Field
		}
		return sdk.Refuse(path, v.Code, v.Message)
	}
	if errors.Is(err, sdk.ErrInvalidInput) {
		return sdk.Refuse(path, sdk.CodeInvalidFormat, msg)
	}
	return fmt.Errorf("%s: %w", path, err)
}

func isNull(data json.RawMessage) bool {
	t := bytes.TrimSpace(data)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

func strictUnmarshal(data json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data")
	}
	return nil
}

func hasOption(def FieldDef, value string) bool {
	for _, o := range def.Options {
		if o.Value == value {
			return true
		}
	}
	return false
}

func optionValues(def FieldDef) string {
	vals := make([]string, 0, len(def.Options))
	for _, o := range def.Options {
		vals = append(vals, strconv.Quote(o.Value))
	}
	return strings.Join(vals, ", ")
}
