package adminapi

import (
	"net/http"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// coreKinds are the built-in field kinds, in the order an editor lists them.
var coreKinds = []content.FieldKind{
	content.KindText, content.KindRichText, content.KindNumber, content.KindBool,
	content.KindDate, content.KindImage, content.KindRelation, content.KindLink,
	content.KindSelect, content.KindList, content.KindBlocks,
}

// schemaJSON is the GET schema response: everything an admin needs to build
// its editors.
type schemaJSON struct {
	Contract     string           `json:"contract"`
	Capabilities capabilitiesJSON `json:"capabilities"`
	Types        []typeJSON       `json:"types"`
	Blocks       []blockJSON      `json:"blocks"`
	Kinds        []kindJSON       `json:"kinds"`
}

// capabilitiesJSON reports the optional server features this host wired:
// WorkingCopy (drafts, autosave, revisions) and Preview (the theme-rendered
// preview route).
type capabilitiesJSON struct {
	WorkingCopy bool `json:"working_copy"`
	Preview     bool `json:"preview"`
}

// typeJSON is one content type.
type typeJSON struct {
	Slug         string      `json:"slug"`
	Singular     string      `json:"singular"`
	Plural       string      `json:"plural"`
	Hierarchical bool        `json:"hierarchical"`
	Routable     bool        `json:"routable"`
	Singleton    bool        `json:"singleton"`
	Templates    []string    `json:"templates"`
	Fields       []fieldJSON `json:"fields"`
}

// blockJSON is one registered block definition.
type blockJSON struct {
	Type   string      `json:"type"`
	Label  string      `json:"label"`
	Help   string      `json:"help,omitempty"`
	Fields []fieldJSON `json:"fields"`
}

// fieldJSON is one field definition.
type fieldJSON struct {
	Key      string           `json:"key"`
	Label    string           `json:"label"`
	Kind     string           `json:"kind"`
	Required bool             `json:"required"`
	RelTo    string           `json:"rel_to,omitempty"`
	Help     string           `json:"help,omitempty"`
	Fields   []fieldJSON      `json:"fields,omitempty"`
	Blocks   []string         `json:"blocks,omitempty"`
	Options  []content.Option `json:"options,omitempty"`
}

// kindJSON is one field kind; Plugin marks a registered (namespaced) kind.
type kindJSON struct {
	Name   string `json:"name"`
	Plugin bool   `json:"plugin"`
}

// schema answers GET schema.
func (h *handlers) schema(w http.ResponseWriter, _ *http.Request) {
	out := schemaJSON{
		Contract:     ContractVersion,
		Capabilities: capabilitiesJSON{WorkingCopy: h.entries.HasWorkingCopy(), Preview: h.preview},
		Types:        []typeJSON{},
		Blocks:       []blockJSON{},
	}
	for _, t := range h.registry.Types() {
		out.Types = append(out.Types, typeJSON{
			Slug:         t.Slug,
			Singular:     t.Singular,
			Plural:       t.Plural,
			Hierarchical: t.Hierarchical,
			Routable:     t.Routable,
			Singleton:    t.Singleton,
			Templates:    nonNil(t.Templates),
			Fields:       fieldsJSON(t.Fields),
		})
	}
	for _, b := range h.registry.Blocks() {
		out.Blocks = append(out.Blocks, blockJSON{Type: b.Type, Label: b.DisplayLabel(), Help: b.Help, Fields: fieldsJSON(b.Fields)})
	}
	for _, k := range coreKinds {
		out.Kinds = append(out.Kinds, kindJSON{Name: string(k)})
	}
	for _, k := range h.registry.Kinds() {
		out.Kinds = append(out.Kinds, kindJSON{Name: string(k.Name), Plugin: true})
	}
	_ = web.RespondJSONOK(w, out)
}

// fieldsJSON maps field definitions, never returning nil.
func fieldsJSON(defs []content.FieldDef) []fieldJSON {
	out := make([]fieldJSON, 0, len(defs))
	for _, d := range defs {
		out = append(out, fieldJSON{
			Key:      d.Key,
			Label:    d.DisplayLabel(),
			Kind:     string(d.Kind),
			Required: d.Required,
			RelTo:    d.RelTo,
			Help:     d.Help,
			Fields:   nilIfEmpty(fieldsJSON(d.Fields)),
			Blocks:   d.Blocks,
			Options:  d.Options,
		})
	}
	return out
}

// nilIfEmpty drops an empty nested field list so it is omitted.
func nilIfEmpty(f []fieldJSON) []fieldJSON {
	if len(f) == 0 {
		return nil
	}
	return f
}

// nonNil returns s, or an empty slice for nil, so it marshals as [].
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
