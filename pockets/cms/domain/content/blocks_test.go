package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/sdk"
)

// layoutRegistry is a registry shaped like the first CMS host's marketing
// pages: a page type with a blocks slot, and blocks that nest (two-column),
// repeat (accordion items), link (cta) and choose (hero alignment).
func layoutRegistry(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// A type may reference blocks registered after it; Check resolves them.
	must(r.Register(ContentType{
		Slug: "landing", Singular: "Landing", Plural: "Landings", Routable: true,
		Fields: []FieldDef{{Key: "layout", Kind: KindBlocks}},
	}))
	must(r.Register(ContentType{
		Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true,
		Fields: []FieldDef{{Key: "donate", Kind: KindLink}, {Key: "footer", Kind: KindRichText}},
	}))
	must(r.RegisterBlock(BlockDef{Type: "hero", Fields: []FieldDef{
		{Key: "heading", Kind: KindText, Required: true},
		{Key: "align", Kind: KindSelect, Options: []Option{{Value: "left", Label: "Left"}, {Value: "center", Label: "Center"}}},
		{Key: "image", Kind: KindImage},
		{Key: "cta", Kind: KindLink},
	}}))
	must(r.RegisterBlock(BlockDef{Type: "richtext", Fields: []FieldDef{{Key: "body", Kind: KindRichText}}}))
	must(r.RegisterBlock(BlockDef{Type: "accordion", Fields: []FieldDef{
		{Key: "items", Kind: KindList, Fields: []FieldDef{
			{Key: "title", Kind: KindText, Required: true},
			{Key: "body", Kind: KindRichText},
		}},
	}}))
	must(r.RegisterBlock(BlockDef{Type: "two-column", Fields: []FieldDef{
		{Key: "left", Kind: KindBlocks, Blocks: []string{"richtext", "accordion", "two-column"}},
		{Key: "right", Kind: KindBlocks, Blocks: []string{"richtext", "accordion", "two-column"}},
	}}))
	must(r.RegisterBlock(BlockDef{Type: "featured", Fields: []FieldDef{{Key: "entry", Kind: KindRelation, RelTo: "landing"}}}))
	must(r.Check())
	return r
}

const doc = `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hi"}]}]}`

func TestBlocks_ValidTreeCanonicalizesAndCollectsRefs(t *testing.T) {
	r := layoutRegistry(t)
	layout := `[
	  {"id":"b1","type":"hero","data":{"heading":"  Welcome  ","align":"center","cta":{"href":"/donate","label":"Give"}}},
	  {"id":"b2","type":"two-column","data":{
	    "left":[{"id":"b3","type":"richtext","data":{"body":` + doc + `}}],
	    "right":[{"id":"b4","type":"accordion","data":{"items":[{"id":"i1","data":{"title":"Q","body":` + doc + `}}]}}]}},
	  {"id":"b5","type":"featured","data":{"entry":"e-42"}}
	]`
	out, refs, err := r.ValidateEntryFields("landing", Fields{"layout": {Raw: layout}})
	if err != nil {
		t.Fatalf("ValidateEntryFields: %v", err)
	}
	got := out["layout"]
	if got.Kind != KindBlocks {
		t.Fatalf("kind = %q", got.Kind)
	}
	blocks := out.Blocks("layout")
	if len(blocks) != 3 || blocks[0].Data.String("heading") != "Welcome" {
		t.Fatalf("blocks = %+v", blocks)
	}
	if l := blocks[0].Data.Link("cta"); l.Href != "/donate" || l.Label != "Give" {
		t.Fatalf("cta = %+v", l)
	}
	right := blocks[1].Data.Blocks("right")
	if items := right[0].Data.List("items"); len(items) != 1 || items[0].Data.RichText("body").IsEmpty() {
		t.Fatalf("accordion items = %+v", items)
	}
	if len(refs) != 1 || refs[0].ID != "e-42" || refs[0].RelTo != "landing" || refs[0].Path != "layout.b5.entry" {
		t.Fatalf("refs = %+v", refs)
	}
	// Canonical is a fixed point.
	again, _, err := r.ValidateEntryFields("landing", Fields{"layout": {Raw: got.Raw}})
	if err != nil || again["layout"].Raw != got.Raw {
		t.Fatalf("second pass changed the value:\n%s\n%s (%v)", got.Raw, again["layout"].Raw, err)
	}
}

func TestBlocks_Refusals(t *testing.T) {
	r := layoutRegistry(t)
	cases := map[string]string{
		"not json":            `[{`,
		"unknown block":       `[{"id":"a","type":"ghost"}]`,
		"block not allowed":   `[{"id":"a","type":"two-column","data":{"left":[{"id":"b","type":"hero","data":{"heading":"x"}}]}}]`,
		"missing required":    `[{"id":"a","type":"hero","data":{}}]`,
		"unknown data key":    `[{"id":"a","type":"hero","data":{"heading":"x","ghost":1}}]`,
		"unknown block key":   `[{"id":"a","type":"hero","extra":1,"data":{"heading":"x"}}]`,
		"bad select":          `[{"id":"a","type":"hero","data":{"heading":"x","align":"right"}}]`,
		"js link":             `[{"id":"a","type":"hero","data":{"heading":"x","cta":{"href":"javascript:x"}}}]`,
		"text as number":      `[{"id":"a","type":"hero","data":{"heading":5}}]`,
		"bad rich text":       `[{"id":"a","type":"richtext","data":{"body":{"type":"doc","content":[{"type":"image"}]}}}]`,
		"plain text richtext": `[{"id":"a","type":"richtext","data":{"body":"just text"}}]`,
		"duplicate id":        `[{"id":"a","type":"hero","data":{"heading":"x"}},{"id":"a","type":"hero","data":{"heading":"y"}}]`,
		"duplicate nested id": `[{"id":"a","type":"two-column","data":{"left":[{"id":"a","type":"richtext"}]}}]`,
		"bad id":              `[{"id":"a b","type":"hero","data":{"heading":"x"}}]`,
		"missing id":          `[{"type":"hero","data":{"heading":"x"}}]`,
		"list item no title":  `[{"id":"a","type":"accordion","data":{"items":[{"id":"i","data":{}}]}}]`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := r.ValidateFields("landing", Fields{"layout": {Raw: raw}}); !errors.Is(err, sdk.ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestValidate_ViolationNamesThePath(t *testing.T) {
	r := layoutRegistry(t)
	cases := []struct {
		name, typ, key, raw string
		field, code         string
	}{
		{"unknown top-level key", "landing", "ghost", `"x"`, "fields.ghost", sdk.CodeUnknownField},
		{"top-level field", "settings", "donate", `{"href":"javascript:x"}`, "fields.donate", sdk.CodeInvalidFormat},
		{"block field", "landing", "layout", `[{"id":"a","type":"hero","data":{}}]`, "fields.layout.a.heading", sdk.CodeRequired},
		{"list item", "landing", "layout", `[{"id":"a","type":"accordion","data":{"items":[{"id":"i","data":{}}]}}]`, "fields.layout.a.items.i.title", sdk.CodeRequired},
		{"nested block", "landing", "layout", `[{"id":"a","type":"two-column","data":{"left":[{"id":"b","type":"accordion","data":{"items":[{"id":"i","data":{"title":5}}]}}]}}]`, "fields.layout.a.left.b.items.i.title", sdk.CodeInvalidType},
		{"block not allowed", "landing", "layout", `[{"id":"a","type":"two-column","data":{"left":[{"id":"b","type":"hero","data":{"heading":"x"}}]}}]`, "fields.layout.a.left.b", sdk.CodeInvalidFormat},
		{"rich text", "landing", "layout", `[{"id":"a","type":"richtext","data":{"body":"just text"}}]`, "fields.layout.a.body", sdk.CodeInvalidFormat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.ValidateFields(tc.typ, Fields{tc.key: {Raw: tc.raw}})
			var ve *sdk.ValidationError
			if !errors.As(err, &ve) || len(ve.Violations) != 1 {
				t.Fatalf("err = %v, want one *sdk.ValidationError violation", err)
			}
			v := ve.Violations[0]
			if v.Field != tc.field || v.Code != tc.code {
				t.Fatalf("violation = %+v, want field %q code %q", v, tc.field, tc.code)
			}
			if strings.Contains(v.Message, tc.field) || strings.HasSuffix(v.Message, sdk.ErrInvalidInput.Error()) {
				t.Errorf("message %q repeats the path or the sentinel", v.Message)
			}
		})
	}
}

func TestBlocks_DepthLimit(t *testing.T) {
	r := layoutRegistry(t)
	nest := func(levels int) string {
		inner := `[{"id":"leaf","type":"richtext"}]`
		for i := 0; i < levels; i++ {
			inner = fmt.Sprintf(`[{"id":"n%d","type":"two-column","data":{"left":%s}}]`, i, inner)
		}
		return inner
	}
	// The top-level field is level 1, each two-column adds one.
	if _, err := r.ValidateFields("landing", Fields{"layout": {Raw: nest(MaxNestingDepth - 1)}}); err != nil {
		t.Fatalf("depth %d refused: %v", MaxNestingDepth, err)
	}
	if _, err := r.ValidateFields("landing", Fields{"layout": {Raw: nest(MaxNestingDepth)}}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("depth %d err = %v, want ErrInvalidInput", MaxNestingDepth+1, err)
	}
}

func TestFields_EmptyStructuredValuesAreAbsent(t *testing.T) {
	r := NewRegistry()
	_ = r.RegisterBlock(BlockDef{Type: "x"})
	if err := r.Register(ContentType{Slug: "p", Singular: "P", Plural: "Ps", Fields: []FieldDef{
		{Key: "layout", Kind: KindBlocks, Required: true},
		{Key: "link", Kind: KindLink},
		{Key: "doc", Kind: KindRichText},
	}}); err != nil {
		t.Fatal(err)
	}
	out, err := r.ValidateFields("p", Fields{"layout": {Raw: `[{"id":"a","type":"x"}]`}, "link": {Raw: `{"label":"only"}`}, "doc": {Raw: `{"type":"doc"}`}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out["link"]; ok {
		t.Fatalf("link to nowhere stored: %+v", out["link"])
	}
	if _, ok := out["doc"]; ok {
		t.Fatalf("empty doc stored: %+v", out["doc"])
	}
	if _, err := r.ValidateFields("p", Fields{"layout": {Raw: `[]`}}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("empty required blocks err = %v, want ErrInvalidInput", err)
	}
}

func TestFields_RichTextTopLevelLiftsPlainText(t *testing.T) {
	r := layoutRegistry(t)
	out, err := r.ValidateFields("settings", Fields{"footer": {Raw: "© Example Co\nAll rights"}})
	if err != nil {
		t.Fatal(err)
	}
	if raw := out["footer"].Raw; !strings.HasPrefix(raw, `{"type":"doc"`) || !strings.Contains(raw, "hardBreak") {
		t.Fatalf("footer = %s, want a lifted doc", raw)
	}
}

func TestFields_SizeLimit(t *testing.T) {
	r := layoutRegistry(t)
	big := strings.Repeat("a", MaxFieldValueBytes+1)
	if _, err := r.ValidateFields("settings", Fields{"footer": {Raw: big}}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestRegistry_CheckRefusesUnknownAllowedBlock(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(ContentType{Slug: "p", Singular: "P", Plural: "Ps", Fields: []FieldDef{{Key: "layout", Kind: KindBlocks, Blocks: []string{"ghost"}}}})
	if err := r.Check(); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("Check err = %v, want ErrInvalidInput", err)
	}
	r2 := NewRegistry()
	_ = r2.Register(ContentType{Slug: "p", Singular: "P", Plural: "Ps", Fields: []FieldDef{{Key: "layout", Kind: KindBlocks}}})
	if err := r2.Check(); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("Check with no blocks err = %v, want ErrInvalidInput", err)
	}
}

func TestRegistry_DefinitionRefusals(t *testing.T) {
	r := NewRegistry()
	bad := map[string]error{
		"select without options": r.Register(ContentType{Slug: "a", Singular: "A", Plural: "As", Fields: []FieldDef{{Key: "s", Kind: KindSelect}}}),
		"list without fields":    r.Register(ContentType{Slug: "b", Singular: "B", Plural: "Bs", Fields: []FieldDef{{Key: "l", Kind: KindList}}}),
		"singleton routable":     r.Register(ContentType{Slug: "c", Singular: "C", Plural: "Cs", Singleton: true, Routable: true}),
		"singleton hierarchical": r.Register(ContentType{Slug: "d", Singular: "D", Plural: "Ds", Singleton: true, Hierarchical: true}),
		"block bad name":         r.RegisterBlock(BlockDef{Type: "Hero Block"}),
		"block bad field kind":   r.RegisterBlock(BlockDef{Type: "e", Fields: []FieldDef{{Key: "x", Kind: "nope"}}}),
		"kind not namespaced":    r.RegisterKind(FieldKindDef{Name: "geo", Validate: func(FieldDef, json.RawMessage) (json.RawMessage, error) { return nil, nil }}),
		"kind without validate":  r.RegisterKind(FieldKindDef{Name: "map/geo"}),
	}
	for name, err := range bad {
		if !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
	if err := r.RegisterBlock(BlockDef{Type: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterBlock(BlockDef{Type: "ok"}); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Fatalf("duplicate block err = %v, want ErrAlreadyExists", err)
	}
}

func TestRegistry_PluginKind(t *testing.T) {
	r := NewRegistry()
	type location struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	}
	if err := r.RegisterKind(FieldKindDef{Name: "map/location", Validate: func(_ FieldDef, v json.RawMessage) (json.RawMessage, error) {
		var loc location
		if err := json.Unmarshal(v, &loc); err != nil || loc.Lat < -90 || loc.Lat > 90 {
			return nil, fmt.Errorf("bad location: %w", sdk.ErrInvalidInput)
		}
		return json.Marshal(loc)
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterBlock(BlockDef{Type: "map/section", Fields: []FieldDef{{Key: "center", Kind: "map/location"}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ContentType{Slug: "place", Singular: "Place", Plural: "Places", Fields: []FieldDef{
		{Key: "where", Kind: "map/location"},
		{Key: "layout", Kind: KindBlocks},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	out, err := r.ValidateFields("place", Fields{
		"where":  {Raw: `{"lng": 2, "lat": 1}`},
		"layout": {Raw: `[{"id":"m","type":"map/section","data":{"center":{"lat":3,"lng":4}}}]`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["where"].Raw != `{"lat":1,"lng":2}` {
		t.Fatalf("where = %s", out["where"].Raw)
	}
	if _, err := r.ValidateFields("place", Fields{"where": {Raw: `{"lat":100,"lng":0}`}}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("bad location err = %v", err)
	}
	if len(r.Kinds()) != 1 || len(r.Blocks()) != 1 {
		t.Fatalf("Kinds/Blocks = %d/%d", len(r.Kinds()), len(r.Blocks()))
	}
}

func TestRegistry_PluginKindRefusalIsRehomed(t *testing.T) {
	r := NewRegistry()
	if err := r.RegisterKind(FieldKindDef{Name: "map/pin", Validate: func(_ FieldDef, v json.RawMessage) (json.RawMessage, error) {
		if string(v) == `"typed"` {
			return nil, sdk.Refuse("lat", sdk.CodeInvalidFormat, "must be within ±90")
		}
		return nil, fmt.Errorf("bad pin %s: %w", v, sdk.ErrInvalidInput)
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ContentType{Slug: "place", Singular: "Place", Plural: "Places", Fields: []FieldDef{{Key: "where", Kind: "map/pin"}}}); err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]sdk.Violation{
		`"typed"`: {Field: "fields.where.lat", Code: sdk.CodeInvalidFormat, Message: "must be within ±90"},
		`"plain"`: {Field: "fields.where", Code: sdk.CodeInvalidFormat, Message: `is not a valid map/pin value`},
	} {
		_, err := r.ValidateFields("place", Fields{"where": {Raw: raw}})
		var ve *sdk.ValidationError
		if !errors.As(err, &ve) || len(ve.Violations) != 1 || ve.Violations[0] != want {
			t.Errorf("%s: err = %v, want %+v", raw, err, want)
		}
	}
}
