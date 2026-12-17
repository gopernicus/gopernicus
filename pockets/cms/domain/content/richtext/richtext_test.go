package richtext

import (
	"errors"
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/sdk"
)

func TestParse_LegacyPlainTextIsLifted(t *testing.T) {
	d, err := Parse("Hello\nworld\n\nSecond <b>para</b>")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(d.Content) != 2 {
		t.Fatalf("paragraphs = %d, want 2", len(d.Content))
	}
	got := HTML(d, HTMLOptions{})
	want := "<p>Hello<br>world</p><p>Second &lt;b&gt;para&lt;/b&gt;</p>"
	if got != want {
		t.Fatalf("HTML = %q, want %q", got, want)
	}
}

func TestParse_EmptyAndCanonicalEmpty(t *testing.T) {
	for _, in := range []string{"", "   \n "} {
		d, err := Parse(in)
		if err != nil || !d.IsEmpty() {
			t.Fatalf("Parse(%q) = %+v, %v; want empty doc", in, d, err)
		}
		if c := Canonical(d); c != "" {
			t.Fatalf("Canonical(empty) = %q, want \"\"", c)
		}
	}
}

func TestNormalizeString_RoundTripIsStable(t *testing.T) {
	in := `{"type":"doc","content":[{"type":"heading","attrs":{"level":2,"textAlign":"left"},"content":[{"type":"text","text":"Title"}]},` +
		`{"type":"paragraph","content":[{"type":"text","marks":[{"type":"bold"},{"type":"link","attrs":{"href":"https://example.com","target":"_blank"}}],"text":"x"},{"type":"text","text":""}]}]}`
	first, err := NormalizeString(in)
	if err != nil {
		t.Fatalf("NormalizeString: %v", err)
	}
	if strings.Contains(first, "textAlign") || strings.Contains(first, "target") {
		t.Fatalf("unknown attrs survived: %s", first)
	}
	second, err := NormalizeString(first)
	if err != nil || second != first {
		t.Fatalf("second pass = %q, %v; want identical %q", second, err, first)
	}
}

func TestNormalize_Refusals(t *testing.T) {
	cases := map[string]string{
		"unknown node":     `{"type":"doc","content":[{"type":"image","attrs":{"src":"x"}}]}`,
		"unknown mark":     `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"code"}]}]}]}`,
		"heading level 1":  `{"type":"doc","content":[{"type":"heading","attrs":{"level":1}}]}`,
		"heading no level": `{"type":"doc","content":[{"type":"heading"}]}`,
		"text at root":     `{"type":"doc","content":[{"type":"text","text":"x"}]}`,
		"li outside list":  `{"type":"doc","content":[{"type":"listItem"}]}`,
		"js href":          `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]}]}`,
		"proto-rel href":   `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"//evil.example"}}]}]}]}`,
		"empty link":       `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{}}]}]}]}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NormalizeString(in); !errors.Is(err, sdk.ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestNormalize_DepthLimit(t *testing.T) {
	item := Node{Type: TypeListItem, Content: []Node{{Type: TypeParagraph}}}
	for i := 0; i < MaxDepth; i++ {
		item = Node{Type: TypeListItem, Content: []Node{{Type: TypeBulletList, Content: []Node{item}}}}
	}
	d := Doc{Type: TypeDoc, Content: []Node{{Type: TypeBulletList, Content: []Node{item}}}}
	if _, err := Normalize(d); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("deep doc err = %v, want ErrInvalidInput", err)
	}
}

func TestHTML_FullAllowlist(t *testing.T) {
	in := `{"type":"doc","content":[` +
		`{"type":"heading","attrs":{"level":3},"content":[{"type":"text","text":"H"}]},` +
		`{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]}]},` +
		`{"type":"orderedList","attrs":{"start":3},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]},` +
		`{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"q","marks":[{"type":"italic"},{"type":"bold"}]}]}]},` +
		`{"type":"horizontalRule"},` +
		`{"type":"paragraph","content":[{"type":"text","text":"in","marks":[{"type":"link","attrs":{"entryID":"e1","href":"/fallback"}}]}]}]}`
	d, err := Parse(in)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := HTML(d, HTMLOptions{ResolveLink: func(id string) (string, bool) { return "/pages/" + id, id == "e1" }})
	want := `<h3>H</h3><ul><li><p>a</p></li></ul><ol start="3"><li><p>b</p></li></ol>` +
		`<blockquote><p><strong><em>q</em></strong></p></blockquote><hr><p><a href="/pages/e1">in</a></p>`
	if got != want {
		t.Fatalf("HTML =\n%s\nwant\n%s", got, want)
	}
	if fallback := HTML(d, HTMLOptions{}); !strings.Contains(fallback, `<a href="/fallback">in</a>`) {
		t.Fatalf("unresolved link should fall back to href: %s", fallback)
	}
}

func TestHTML_UnvalidatedDocStaysSafe(t *testing.T) {
	d := Doc{Type: TypeDoc, Content: []Node{
		{Type: "script", Content: []Node{{Type: TypeText, Text: "alert(1)"}}},
		{Type: TypeParagraph, Content: []Node{{Type: TypeText, Text: "<img onerror=x>", Marks: []Mark{{Type: MarkLink, Attrs: map[string]any{"href": "javascript:x"}}}}}},
	}}
	got := HTML(d, HTMLOptions{})
	if got != "<p>&lt;img onerror=x&gt;</p>" {
		t.Fatalf("HTML = %q", got)
	}
}

func TestRenderString_BadDocFallsBackToText(t *testing.T) {
	got := RenderString(`{"type":"doc","content":[{"type":"image"}]}`, HTMLOptions{})
	if !strings.HasPrefix(got, "<p>{&#34;type&#34;") {
		t.Fatalf("RenderString = %q, want escaped text", got)
	}
}

func TestPlainText(t *testing.T) {
	d, _ := Parse(`{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"T"}]},` +
		`{"type":"paragraph","content":[{"type":"text","text":"a"},{"type":"hardBreak"},{"type":"text","text":"b"}]},` +
		`{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"y"}]}]}]}]}`)
	if got, want := PlainText(d), "T\n\na\nb\n\nx\ny"; got != want {
		t.Fatalf("PlainText = %q, want %q", got, want)
	}
	// Plain text round-trips through the lift for the interim editor.
	if got := PlainText(FromPlainText("a\nb\n\nc")); got != "a\nb\n\nc" {
		t.Fatalf("lift round-trip = %q", got)
	}
}

func TestSafeHref(t *testing.T) {
	ok := []string{"https://a.example/x?y=1", "http://a", "mailto:a@b.example", "tel:+15551234", "/about", "#top"}
	bad := []string{"", "javascript:x", "JAVASCRIPT:x", "data:text/html,x", "//evil", "https://", "/a b", "/a\\b", "vbscript:x", "about:blank"}
	for _, h := range ok {
		if !SafeHref(h) {
			t.Errorf("SafeHref(%q) = false, want true", h)
		}
	}
	for _, h := range bad {
		if SafeHref(h) {
			t.Errorf("SafeHref(%q) = true, want false", h)
		}
	}
}

// TestRefuseAtKeepsTheReason pins that a refused document's reason survives
// re-homing at the field that holds it, so the editor learns what is wrong.
func TestRefuseAtKeepsTheReason(t *testing.T) {
	_, err := NormalizeString(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:x"}}]}]}]}`)
	err = RefuseAt("intro", err)
	var ve *sdk.ValidationError
	if !errors.As(err, &ve) || len(ve.Violations) != 1 {
		t.Fatalf("err = %v, want one field refusal", err)
	}
	v := ve.Violations[0]
	if v.Field != "intro" || v.Code != sdk.CodeInvalidFormat || !strings.Contains(v.Message, "not an allowed URL") || strings.Contains(v.Message, "javascript") {
		t.Fatalf("violation = %+v, want intro / invalid_format / the URL reason without echoing the href", v)
	}
	if !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("err = %v, want it to unwrap to ErrInvalidInput", err)
	}
}
