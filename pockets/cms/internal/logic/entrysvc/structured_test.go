package entrysvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/sdk"
)

// structuredRegistry adds a block-built landing type and a settings singleton
// to the article fixture type.
func structuredRegistry(t *testing.T) *content.Registry {
	t.Helper()
	reg := testRegistry(t)
	steps := []error{
		reg.RegisterBlock(content.BlockDef{Type: "featured", Fields: []content.FieldDef{{Key: "entry", Kind: content.KindRelation, RelTo: "article", Required: true}}}),
		reg.RegisterBlock(content.BlockDef{Type: "columns", Fields: []content.FieldDef{{Key: "left", Kind: content.KindBlocks}}}),
		reg.Register(content.ContentType{Slug: "landing", Singular: "Landing", Plural: "Landings", Fields: []content.FieldDef{{Key: "layout", Kind: content.KindBlocks}}}),
		reg.Register(content.ContentType{Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true, Fields: []content.FieldDef{{Key: "footer", Kind: content.KindRichText}}}),
		reg.Check(),
	}
	for _, err := range steps {
		if err != nil {
			t.Fatal(err)
		}
	}
	return reg
}

func TestService_BodyIsStoredAsDocument(t *testing.T) {
	svc := NewService(newFakeRepo(), structuredRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	e, err := svc.Create(ctx, "landing", Input{Title: "About", Body: "First line\n\nSecond"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(e.Body, `{"type":"doc"`) {
		t.Fatalf("Body = %q, want document JSON", e.Body)
	}
	d, _ := richtext.Parse(e.Body)
	if got := richtext.PlainText(d); got != "First line\n\nSecond" {
		t.Fatalf("PlainText(Body) = %q", got)
	}

	edited, err := svc.Edit(ctx, e.ID, Input{Title: "About", Body: `{"type":"doc","content":[{"type":"image"}]}`})
	if !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("Edit with invalid doc = %+v, %v; want ErrInvalidInput", edited, err)
	}

	empty, err := svc.Create(ctx, "landing", Input{Title: "Blank"})
	if err != nil || empty.Body != "" {
		t.Fatalf("empty body = %q, %v; want \"\"", empty.Body, err)
	}
}

func TestService_SingletonHasOneEntry(t *testing.T) {
	svc := NewService(newFakeRepo(), structuredRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	if _, err := svc.GetSingleton(ctx, "settings"); !errors.Is(err, sdk.ErrNotFound) {
		t.Fatalf("GetSingleton before create err = %v, want ErrNotFound", err)
	}
	s, err := svc.Create(ctx, "settings", Input{Title: "Site settings", Fields: content.Fields{"footer": {Raw: "© Example Co"}}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if s.Slug != "settings" {
		t.Fatalf("singleton slug = %q, want the type slug", s.Slug)
	}
	if _, err := svc.Create(ctx, "settings", Input{Title: "Another"}); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Fatalf("second singleton err = %v, want ErrAlreadyExists", err)
	}
	renamed, err := svc.Edit(ctx, s.ID, Input{Title: "Renamed settings"})
	if err != nil || renamed.Slug != "settings" {
		t.Fatalf("edit kept slug %q (%v), want settings", renamed.Slug, err)
	}
	got, err := svc.GetSingleton(ctx, "settings")
	if err != nil || got.ID != s.ID {
		t.Fatalf("GetSingleton = %+v, %v", got, err)
	}
	if _, err := svc.GetSingleton(ctx, "article"); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("GetSingleton(non-singleton) err = %v, want ErrInvalidInput", err)
	}
}

func TestService_NestedRelationsAreVerified(t *testing.T) {
	svc := NewService(newFakeRepo(), structuredRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	article, err := svc.Create(ctx, "article", Input{Title: "Target", Fields: content.Fields{"rating": {Raw: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Create(ctx, "landing", Input{Title: "Not an article"})
	if err != nil {
		t.Fatal(err)
	}
	layout := func(id string) content.Fields {
		return content.Fields{"layout": {Raw: `[{"id":"c","type":"columns","data":{"left":[{"id":"f","type":"featured","data":{"entry":"` + id + `"}}]}}]`}}
	}

	if _, err := svc.Create(ctx, "landing", Input{Title: "Good", Fields: layout(article.ID)}); err != nil {
		t.Fatalf("valid nested relation refused: %v", err)
	}
	_, err = svc.Create(ctx, "landing", Input{Title: "Missing", Fields: layout("nope")})
	if !errors.Is(err, sdk.ErrInvalidInput) || !strings.Contains(err.Error(), "layout.c.left.f.entry") {
		t.Fatalf("missing nested relation err = %v, want ErrInvalidInput naming the path", err)
	}
	if _, err := svc.Create(ctx, "landing", Input{Title: "Wrong type", Fields: layout(other.ID)}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("wrong-type nested relation err = %v, want ErrInvalidInput", err)
	}
}
