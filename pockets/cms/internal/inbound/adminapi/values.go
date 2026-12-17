package adminapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/sdk"
)

// The field codec maps a custom field between its stored form (a raw string,
// see content.Value) and its JSON form in the admin API:
//
//	number          JSON number
//	bool            JSON true/false
//	text, date,     JSON string (date is RFC3339; image/relation are IDs;
//	image, relation, select is the option value)
//	select
//	richtext        a rich-text document object (legacy plain text lifted)
//	link, list,     the value's JSON
//	blocks, plugin
//	kinds ("ns/name")
//
// On write, null (or "" for a string kind) leaves the field unset. The
// registry still validates every value; the codec only translates.

// decodeFields converts a write's fields for ct. A key ct does not declare is
// refused.
func decodeFields(ct content.ContentType, in map[string]json.RawMessage) (content.Fields, error) {
	out := content.Fields{}
	for key, raw := range in {
		def, ok := fieldDef(ct, key)
		if !ok {
			return nil, sdk.Refuse(content.FieldPath(key), sdk.CodeUnknownField, fmt.Sprintf("is not a field of content type %q", ct.Slug))
		}
		if isNull(raw) {
			continue
		}
		s, err := decodeValue(def, raw)
		if err != nil {
			return nil, err
		}
		if s == "" {
			continue
		}
		out[key] = content.Value{Kind: def.Kind, Raw: s}
	}
	return out, nil
}

// decodeValue converts one non-null JSON value to its stored string.
func decodeValue(def content.FieldDef, raw json.RawMessage) (string, error) {
	switch def.Kind {
	case content.KindNumber:
		var n json.Number
		if !isNumberToken(raw) || json.Unmarshal(raw, &n) != nil {
			return "", sdk.Refuse(content.FieldPath(def.Key), sdk.CodeInvalidType, "must be a JSON number")
		}
		return n.String(), nil
	case content.KindBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return "", sdk.Refuse(content.FieldPath(def.Key), sdk.CodeInvalidType, "must be true or false")
		}
		if b {
			return "true", nil
		}
		return "false", nil
	case content.KindText, content.KindDate, content.KindImage, content.KindRelation, content.KindSelect:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", sdk.Refuse(content.FieldPath(def.Key), sdk.CodeInvalidType, "must be a JSON string")
		}
		return s, nil
	case content.KindRichText:
		if _, err := richtext.ParseJSON(raw); err != nil {
			return "", richtext.RefuseAt(content.FieldPath(def.Key), err)
		}
		return compact(def.Key, raw)
	default:
		// link, list, blocks and plugin kinds: the value's JSON.
		return compact(def.Key, raw)
	}
}

// encodeFields converts stored fields for the admin, never returning nil.
func encodeFields(f content.Fields) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(f))
	for key, v := range f {
		out[key] = encodeValue(v)
	}
	return out
}

// encodeValue converts one stored value to JSON, by its stored kind. A value
// that does not parse as its kind is returned as a JSON string rather than
// dropped, so the admin can show and fix it.
func encodeValue(v content.Value) json.RawMessage {
	switch v.Kind {
	case content.KindNumber:
		if isNumberToken([]byte(v.Raw)) && json.Valid([]byte(v.Raw)) {
			return json.RawMessage(v.Raw)
		}
	case content.KindBool:
		if v.Raw == "true" || v.Raw == "false" {
			return json.RawMessage(v.Raw)
		}
	case content.KindRichText:
		if d, err := richtext.Parse(v.Raw); err == nil {
			if b, err := json.Marshal(d); err == nil {
				return b
			}
		}
	case content.KindLink, content.KindList, content.KindBlocks:
		if json.Valid([]byte(v.Raw)) {
			return json.RawMessage(v.Raw)
		}
	default:
		if strings.Contains(string(v.Kind), "/") && json.Valid([]byte(v.Raw)) {
			return json.RawMessage(v.Raw)
		}
	}
	b, _ := json.Marshal(v.Raw) // a string always marshals
	return b
}

// fieldDef finds ct's field with key.
func fieldDef(ct content.ContentType, key string) (content.FieldDef, bool) {
	for _, d := range ct.Fields {
		if d.Key == key {
			return d, true
		}
	}
	return content.FieldDef{}, false
}

// isNumberToken reports whether raw starts like a JSON number (not a string).
func isNumberToken(raw []byte) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && (t[0] == '-' || (t[0] >= '0' && t[0] <= '9'))
}

// compact returns field key's raw value as compact JSON, refusing invalid JSON.
func compact(key string, raw json.RawMessage) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return "", sdk.Refuse(content.FieldPath(key), sdk.CodeInvalidFormat, "is not valid JSON")
	}
	return buf.String(), nil
}
