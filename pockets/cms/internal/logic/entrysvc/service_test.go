package entrysvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	sdkevents "github.com/gopernicus/gopernicus/sdk/capabilities/events"

	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// fakeRepo is an in-memory content.EntryRepository for service tests.
type fakeRepo struct {
	entries map[string]content.Entry
	terms   map[string][]string
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{entries: map[string]content.Entry{}, terms: map[string][]string{}}
}

func (r *fakeRepo) Create(_ context.Context, e content.Entry) (content.Entry, error) {
	for _, ex := range r.entries {
		if ex.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	r.entries[e.ID] = e
	return e, nil
}

func (r *fakeRepo) Update(_ context.Context, id string, e content.Entry) (content.Entry, error) {
	if _, ok := r.entries[id]; !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	for xid, ex := range r.entries {
		if xid != id && ex.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	r.entries[id] = e
	return e, nil
}

func (r *fakeRepo) Get(_ context.Context, id string) (content.Entry, error) {
	e, ok := r.entries[id]
	if !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	return e, nil
}

func (r *fakeRepo) GetMany(_ context.Context, ids []string) (map[string]content.Entry, error) {
	out := map[string]content.Entry{}
	for _, id := range ids {
		if e, ok := r.entries[id]; ok {
			out[id] = e
		}
	}
	return out, nil
}

func (r *fakeRepo) GetBySlug(_ context.Context, slug string) (content.Entry, error) {
	for _, e := range r.entries {
		if e.Slug == slug {
			return e, nil
		}
	}
	return content.Entry{}, sdk.ErrNotFound
}

func (r *fakeRepo) Delete(_ context.Context, id string) error {
	if _, ok := r.entries[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(r.entries, id)
	return nil
}

func (r *fakeRepo) List(_ context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
	var items []content.Entry
	for _, e := range r.entries {
		if e.Type == q.Type && (q.Status == "" || e.Status == q.Status) {
			items = append(items, e)
		}
	}
	return list.Page[content.Entry]{Items: items}, nil
}

func (r *fakeRepo) ListByTerm(_ context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
	return list.Page[content.Entry]{}, nil
}

func (r *fakeRepo) SetTerms(_ context.Context, entryID string, termIDs []string) error {
	r.terms[entryID] = termIDs
	return nil
}

func testRegistry(t *testing.T) *content.Registry {
	t.Helper()
	reg := content.NewRegistry()
	if err := reg.Register(content.ContentType{
		Slug: "article", Singular: "Article", Plural: "Articles", Routable: true,
		Fields: []content.FieldDef{
			{Key: "subtitle", Kind: content.KindText},
			{Key: "rating", Kind: content.KindNumber, Required: true},
			{Key: "related", Kind: content.KindRelation, RelTo: "article"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

func fixedClock() Clock {
	now := time.Date(2026, 6, 22, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return now }
}

func TestService_CreateAndGet(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	e, err := svc.Create(ctx, "article", Input{
		Title:  "Hello World",
		Status: content.StatusPublished,
		Fields: content.Fields{
			"subtitle": {Raw: "a subtitle"},
			"rating":   {Raw: "4"},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if e.Slug != "hello-world" || e.Type != "article" {
		t.Fatalf("entry = %+v", e)
	}
	got, err := svc.Get(ctx, e.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Fields.Int("rating") != 4 || got.Fields.String("subtitle") != "a subtitle" {
		t.Fatalf("fields = %+v", got.Fields)
	}
}

func TestService_Create_UnknownType(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock())
	if _, err := svc.Create(context.Background(), "ghost", Input{Title: "x"}); !errors.Is(err, sdk.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestService_Create_MissingRequiredField(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock())
	_, err := svc.Create(context.Background(), "article", Input{Title: "x", Fields: content.Fields{"subtitle": {Raw: "y"}}})
	if !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestService_Create_RelationMustExist(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock())
	_, err := svc.Create(context.Background(), "article", Input{
		Title:  "x",
		Fields: content.Fields{"rating": {Raw: "1"}, "related": {Raw: "no-such-entry"}},
	})
	if !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestService_Create_RelationResolves(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	target, err := svc.Create(ctx, "article", Input{Title: "Target", Fields: content.Fields{"rating": {Raw: "1"}}})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	if _, err := svc.Create(ctx, "article", Input{
		Title:  "Source",
		Fields: content.Fields{"rating": {Raw: "1"}, "related": {Raw: target.ID}},
	}); err != nil {
		t.Fatalf("create source with relation: %v", err)
	}
}

func TestService_RefusalsNameTheField(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock())
	rating := content.Fields{"rating": {Raw: "1"}}
	for _, tc := range []struct {
		name        string
		in          Input
		field, code string
	}{
		{"title", Input{Fields: rating}, "title", sdk.CodeRequired},
		{"slug", Input{Title: "x", Slug: "!!!", Fields: rating}, "slug", sdk.CodeInvalidFormat},
		{"template", Input{Title: "x", Template: "ghost", Fields: rating}, "template", sdk.CodeInvalidFormat},
		{"top-level field", Input{Title: "x", Fields: content.Fields{"rating": {Raw: "abc"}}}, "fields.rating", sdk.CodeInvalidFormat},
		{"relation ref", Input{Title: "x", Fields: content.Fields{"rating": {Raw: "1"}, "related": {Raw: "no-such-entry"}}}, "fields.related", sdk.CodeUnknownReference},
		{"body size", Input{Title: "x", Body: strings.Repeat("a", content.MaxFieldValueBytes+1), Fields: rating}, "body", sdk.CodeInvalidFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(context.Background(), "article", tc.in)
			var ve *sdk.ValidationError
			if !errors.As(err, &ve) || len(ve.Violations) != 1 || !errors.Is(err, sdk.ErrInvalidInput) {
				t.Fatalf("err = %v, want one *sdk.ValidationError violation", err)
			}
			if v := ve.Violations[0]; v.Field != tc.field || v.Code != tc.code {
				t.Fatalf("violation = %+v, want field %q code %q", v, tc.field, tc.code)
			}
		})
	}
}

func TestService_CustomFieldNamedTitleStaysUnderFields(t *testing.T) {
	reg := content.NewRegistry()
	if err := reg.Register(content.ContentType{
		Slug: "book", Singular: "Book", Plural: "Books",
		Fields: []content.FieldDef{{Key: "title", Kind: content.KindNumber, Required: true}},
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(newFakeRepo(), reg, sdk.IDGenerator{}, fixedClock())
	for _, tc := range []struct {
		name  string
		in    Input
		field string
	}{
		{"custom field", Input{Title: "x", Fields: content.Fields{"title": {Raw: "abc"}}}, "fields.title"},
		{"spine title", Input{Fields: content.Fields{"title": {Raw: "1"}}}, "title"},
	} {
		_, err := svc.Create(context.Background(), "book", tc.in)
		var ve *sdk.ValidationError
		if !errors.As(err, &ve) || len(ve.Violations) != 1 || ve.Violations[0].Field != tc.field {
			t.Errorf("%s: err = %v, want a refusal of %q", tc.name, err, tc.field)
		}
	}
}

func TestService_PublishUnpublish(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	e, err := svc.Create(ctx, "article", Input{Title: "Draft", Status: content.StatusDraft, Fields: content.Fields{"rating": {Raw: "1"}}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	pub, err := publishPending(ctx, svc, e.ID)
	if err != nil || pub.Status != content.StatusPublished || pub.PublishedAt == nil {
		t.Fatalf("publish: %v %+v", err, pub)
	}
	unp, err := svc.Unpublish(ctx, e.ID)
	if err != nil || unp.Status != content.StatusDraft {
		t.Fatalf("unpublish: %v %+v", err, unp)
	}
	if unp.PublishedAt == nil {
		t.Fatal("PublishedAt should be preserved as history after unpublish")
	}
}

func TestService_EditReplacesFields(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()

	e, err := svc.Create(ctx, "article", Input{Title: "Orig", Fields: content.Fields{"rating": {Raw: "1"}, "subtitle": {Raw: "old"}}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	edited, err := svc.Edit(ctx, e.ID, Input{Title: "Orig", Fields: content.Fields{"rating": {Raw: "2"}}})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if edited.Fields.Int("rating") != 2 {
		t.Fatalf("rating = %d, want 2", edited.Fields.Int("rating"))
	}
	if _, ok := edited.Fields["subtitle"]; ok {
		t.Fatal("edit should have dropped the omitted optional subtitle")
	}
}

func TestService_SlugIsStableAndExplicit(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	ctx := context.Background()
	f := content.Fields{"rating": {Raw: "1"}}

	e, err := svc.Create(ctx, "article", Input{Title: "Spring Drive", Fields: f})
	if err != nil || e.Slug != "spring-drive" {
		t.Fatalf("create: slug=%q err=%v", e.Slug, err)
	}
	// A title edit keeps the slug, so a published URL never moves.
	e, err = svc.Edit(ctx, e.ID, Input{Title: "Spring Drive 2027", Fields: f})
	if err != nil || e.Slug != "spring-drive" || e.Title != "Spring Drive 2027" {
		t.Fatalf("retitle: slug=%q title=%q err=%v, want slug kept", e.Slug, e.Title, err)
	}
	// An explicit slug changes it, slugified.
	e, err = svc.Edit(ctx, e.ID, Input{Title: "Spring Drive 2027", Slug: "Spring Drive 2027!", Fields: f})
	if err != nil || e.Slug != "spring-drive-2027" {
		t.Fatalf("explicit slug: slug=%q err=%v", e.Slug, err)
	}
	if _, err := svc.Edit(ctx, e.ID, Input{Title: "x", Slug: "!!!", Fields: f}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("unsluggable slug: err=%v, want ErrInvalidInput", err)
	}
	// Create takes an explicit slug too; a taken one collides.
	c, err := svc.Create(ctx, "article", Input{Title: "Anything", Slug: "chosen", Fields: f})
	if err != nil || c.Slug != "chosen" {
		t.Fatalf("create with slug: slug=%q err=%v", c.Slug, err)
	}
	if _, err := svc.Edit(ctx, c.ID, Input{Title: "Anything", Slug: "spring-drive-2027", Fields: f}); !isSlugRefusal(err, content.CodeSlugInUse) {
		t.Fatalf("edit onto a taken slug: err=%v, want a slug %s refusal", err, content.CodeSlugInUse)
	}
}

// isSlugRefusal reports whether err is a field refusal on slug with code.
func isSlugRefusal(err error, code string) bool {
	var ve *sdk.ValidationError
	if !errors.As(err, &ve) || len(ve.Violations) != 1 {
		return false
	}
	return ve.Violations[0].Field == "slug" && ve.Violations[0].Code == code
}

// recordingBus wraps a Memory bus and forces synchronous delivery so a test can
// assert on the content events entrysvc emits deterministically (Dispatch).
type recordingBus struct {
	bus  *sdkevents.Memory
	seen []sdkevents.Event
}

func newRecordingBus(t *testing.T) *recordingBus {
	t.Helper()
	rb := &recordingBus{bus: sdkevents.NewMemory()}
	sub, err := rb.bus.Subscribe("*", func(_ context.Context, e sdkevents.Event) error {
		rb.seen = append(rb.seen, e)
		return nil
	})
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	t.Cleanup(func() {
		_ = sub.Unsubscribe()
		_ = rb.bus.Close(context.Background())
	})
	return rb
}

// Emit uses Dispatch so the recording handler has run before Emit returns.
func (rb *recordingBus) Emit(ctx context.Context, e sdkevents.Event) error {
	return rb.bus.Dispatch(ctx, e)
}

func (rb *recordingBus) last() sdkevents.Event { return rb.seen[len(rb.seen)-1] }

// assertContentEvent checks the type and the aggregate metadata (aggregate_type
// "entry", aggregate_id = entryID) an entrysvc content event must carry.
func assertContentEvent(t *testing.T, e sdkevents.Event, wantType, wantID string) {
	t.Helper()
	if e.Type() != wantType {
		t.Fatalf("event type = %q, want %q", e.Type(), wantType)
	}
	md, ok := e.(sdkevents.Metadata)
	if !ok {
		t.Fatalf("event %q does not carry Metadata", e.Type())
	}
	if md.AggregateType() == nil || *md.AggregateType() != "entry" {
		t.Fatalf("aggregate_type = %v, want \"entry\"", md.AggregateType())
	}
	if md.AggregateID() == nil || *md.AggregateID() != wantID {
		t.Fatalf("aggregate_id = %v, want %q", md.AggregateID(), wantID)
	}
}

func TestService_Emits(t *testing.T) {
	rb := newRecordingBus(t)
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock(), rb)
	ctx := context.Background()

	e, err := svc.Create(ctx, "article", Input{Title: "One", Fields: content.Fields{"rating": {Raw: "1"}}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.updated", e.ID)

	if _, err := svc.Edit(ctx, e.ID, Input{Title: "One", Fields: content.Fields{"rating": {Raw: "2"}}}); err != nil {
		t.Fatalf("edit: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.updated", e.ID)

	if _, err := publishPending(ctx, svc, e.ID); err != nil {
		t.Fatalf("publish: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.published", e.ID)

	if _, err := svc.Unpublish(ctx, e.ID); err != nil {
		t.Fatalf("unpublish: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.updated", e.ID)

	if err := svc.SetTerms(ctx, e.ID, []string{"t1"}); err != nil {
		t.Fatalf("set terms: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.updated", e.ID)

	if err := svc.Delete(ctx, e.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	assertContentEvent(t, rb.last(), "content.deleted", e.ID)
}

// failingEmitter always returns an error to prove emit errors are swallowed:
// the domain write already succeeded, so the caller sees no error.
type failingEmitter struct{}

func (failingEmitter) Emit(context.Context, sdkevents.Event) error {
	return errors.New("emit boom")
}

func TestService_EmitErrorNotReturned(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock(), failingEmitter{})
	e, err := svc.Create(context.Background(), "article", Input{Title: "Resilient", Fields: content.Fields{"rating": {Raw: "1"}}})
	if err != nil {
		t.Fatalf("Create returned emit error to caller: %v", err)
	}
	if e.ID == "" {
		t.Fatal("entry was not created despite emit failure")
	}
}

func TestService_NilEmitterNoPanic(t *testing.T) {
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock(), nil)
	if _, err := svc.Create(context.Background(), "article", Input{Title: "Quiet", Fields: content.Fields{"rating": {Raw: "1"}}}); err != nil {
		t.Fatalf("create with nil emitter: %v", err)
	}
}
