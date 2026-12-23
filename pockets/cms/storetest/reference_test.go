package storetest

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// TestReference runs the conformance suite against the in-package reference
// implementation. This is what lets pockets/cms self-verify under guard G2
// (the core cannot import a driver or a host store, so without an in-package
// implementation the suite would compile but never execute). newRepos returns a
// fresh, empty Store per call — the memory harness's clean-isolation contract.
func TestReference(t *testing.T) {
	Run(t, func(t *testing.T) cms.Repositories {
		return newReference().repositories()
	})
}

// reference is a stdlib-only, test-scoped in-memory Repositories. It exists to
// give the pocket module something to run the suite against; it deliberately
// hand-enforces the uniqueness, referential, and cascade semantics that SQL
// gives a dialect store for free, because those are exactly the invariants the
// suite is proving and the class of drift a naive memory store silently loses.
type reference struct {
	mu         sync.RWMutex
	entries    map[string]content.Entry
	entryTerms map[string][]string
	terms      map[string]taxonomy.Term
	menus      map[string]menus.Menu
	items      map[string]menus.MenuItem
	assets     map[string]media.Asset
	inquiries  map[string]messaging.Inquiry
	drafts     map[string]content.Draft
	revisions  map[string]content.Revision
}

func newReference() *reference {
	return &reference{
		entries:    map[string]content.Entry{},
		entryTerms: map[string][]string{},
		terms:      map[string]taxonomy.Term{},
		menus:      map[string]menus.Menu{},
		items:      map[string]menus.MenuItem{},
		assets:     map[string]media.Asset{},
		inquiries:  map[string]messaging.Inquiry{},
		drafts:     map[string]content.Draft{},
		revisions:  map[string]content.Revision{},
	}
}

func (r *reference) repositories() cms.Repositories {
	return cms.Repositories{
		Entries:   refEntries{r},
		Terms:     refTerms{r},
		Menus:     refMenus{r},
		Media:     refAssets{r},
		Inquiries: refInquiries{r},

		InquiryMaintenance: refInquiries{r},

		Drafts:    refDrafts{r},
		Revisions: refRevisions{r},
	}
}

// --- content.DraftRepository / content.RevisionRepository ---

type refDrafts struct{ *reference }

func (r refDrafts) GetDraft(_ context.Context, entryID string) (content.Draft, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.drafts[entryID]
	if !ok {
		return content.Draft{}, sdk.ErrNotFound
	}
	return d, nil
}

func (r refDrafts) PutDraft(_ context.Context, d content.Draft, expected time.Time) (content.Draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[d.EntryID]; !ok {
		return content.Draft{}, sdk.ErrNotFound // the foreign key SQL enforces
	}
	if current := r.drafts[d.EntryID].UpdatedAt; !current.Equal(expected) {
		return content.Draft{}, &sdk.StaleError{CurrentUpdatedAt: current}
	}
	r.drafts[d.EntryID] = d
	return d, nil
}

func (r refDrafts) DeleteDraft(_ context.Context, entryID string, expected time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.drafts[entryID]
	switch {
	case !ok && expected.IsZero():
		return sdk.ErrNotFound
	case !d.UpdatedAt.Equal(expected):
		return &sdk.StaleError{CurrentUpdatedAt: d.UpdatedAt}
	}
	delete(r.drafts, entryID)
	return nil
}

func (r refDrafts) GetDrafts(_ context.Context, entryIDs []string) (map[string]content.Draft, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]content.Draft{}
	for _, id := range entryIDs {
		if d, ok := r.drafts[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

// draftOrderField is the cursor order field ListDrafts pages by.
const draftOrderField = "updated_at"

func (r refDrafts) ListDrafts(_ context.Context, q content.DraftQuery) (list.Page[content.Draft], error) {
	req := list.Request{Cursor: q.Cursor, Limit: q.Limit}
	if err := req.Validate(); err != nil {
		return list.Page[content.Draft]{}, err
	}
	cur, err := list.DecodeCursor(q.Cursor, draftOrderField)
	if err != nil {
		return list.Page[content.Draft]{}, err
	}
	var cv time.Time
	if cur != nil {
		var ok bool
		if cv, ok = cur.OrderValue.(time.Time); !ok {
			return list.Page[content.Draft]{}, fmt.Errorf("cursor order value must be a timestamp: %w", sdk.ErrInvalidInput)
		}
	}
	r.mu.RLock()
	var all []content.Draft
	for id, d := range r.drafts {
		if e, ok := r.entries[id]; ok && e.Type == q.Type {
			all = append(all, d)
		}
	}
	r.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		if !all[i].UpdatedAt.Equal(all[j].UpdatedAt) {
			return all[i].UpdatedAt.After(all[j].UpdatedAt)
		}
		return all[i].EntryID > all[j].EntryID
	})
	// after reports d strictly after the cursor in (updated_at, entry_id) descending order.
	after := func(d content.Draft) bool {
		return cur == nil || d.UpdatedAt.Before(cv) || d.UpdatedAt.Equal(cv) && d.EntryID < cur.PK
	}
	var forward, before []content.Draft
	for _, d := range all {
		if after(d) {
			forward = append(forward, d)
		} else {
			before = append(before, d)
		}
	}
	limit := req.NormalizedLimit(list.Limits{})
	if len(forward) > limit+1 {
		forward = forward[:limit+1]
	}
	encode := func(d content.Draft) (string, error) {
		return list.EncodeCursor(draftOrderField, d.UpdatedAt, d.EntryID)
	}
	pg, err := list.TrimPage(forward, limit, encode)
	if err != nil {
		return list.Page[content.Draft]{}, err
	}
	if cur != nil {
		if len(before) > limit+1 {
			before = before[len(before)-limit-1:]
		}
		if err := list.MarkPrevPage(&pg, before, limit, encode); err != nil {
			return list.Page[content.Draft]{}, err
		}
	}
	return pg, nil
}

type refRevisions struct{ *reference }

func (r refRevisions) AppendRevision(_ context.Context, rev content.Revision) (content.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[rev.EntryID]; !ok {
		return content.Revision{}, sdk.ErrNotFound
	}
	if rev.ID == "" {
		rev.ID = ids.MustGenerate()
	}
	if _, dup := r.revisions[rev.ID]; dup {
		return content.Revision{}, sdk.ErrAlreadyExists
	}
	r.revisions[rev.ID] = rev
	return rev, nil
}

func (r refRevisions) ListRevisions(_ context.Context, entryID string, limit int) ([]content.Revision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []content.Revision{}
	for _, rev := range r.revisions {
		if rev.EntryID == entryID {
			out = append(out, rev)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- content.EntryRepository ---

type refEntries struct{ *reference }

func (r refEntries) Create(_ context.Context, e content.Entry) (content.Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ex := range r.entries {
		if ex.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if e.ID == "" {
		e.ID = ids.MustGenerate()
	}
	r.entries[e.ID] = e
	return e, nil
}

func (r refEntries) Update(_ context.Context, id string, e content.Entry) (content.Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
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

func (r refEntries) Get(_ context.Context, id string) (content.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[id]
	if !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	e.TermIDs = r.tagIDs(id)
	return e, nil
}

func (r refEntries) GetMany(_ context.Context, ids []string) (map[string]content.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]content.Entry{}
	for _, id := range ids {
		if e, ok := r.entries[id]; ok {
			e.TermIDs = nil
			out[id] = e
		}
	}
	return out, nil
}

func (r refEntries) GetBySlug(_ context.Context, slug string) (content.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, e := range r.entries {
		if e.Slug == slug {
			e.TermIDs = r.tagIDs(e.ID)
			return e, nil
		}
	}
	return content.Entry{}, sdk.ErrNotFound
}

func (r refEntries) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(r.entries, id)
	delete(r.entryTerms, id) // cascade the associations, as SQL's ON DELETE CASCADE would
	delete(r.drafts, id)
	for rid, rev := range r.revisions {
		if rev.EntryID == id {
			delete(r.revisions, rid)
		}
	}
	return nil
}

func (r refEntries) List(_ context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
	typ, err := q.ListType()
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var all []content.Entry
	for _, e := range r.entries {
		if e.Type == typ && (q.Status == "" || e.Status == q.Status) && list.MatchesSearch(e.Title, q.Search) {
			all = append(all, e)
		}
	}
	return refPage(all, q.Request, content.OrderFields, entryKey)
}

func (r refEntries) ListByTerm(_ context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
	types, err := q.TermTypes()
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var matched []content.Entry
	for id, e := range r.entries {
		if !slices.Contains(types, e.Type) || (q.Status != "" && e.Status != q.Status) || !list.MatchesSearch(e.Title, q.Search) {
			continue
		}
		for _, tid := range r.entryTerms[id] {
			if tid == termID {
				matched = append(matched, e)
				break
			}
		}
	}
	return refPage(matched, q.Request, content.OrderFields, entryKey)
}

// SetTerms replaces the entry's tag links; links to a term of another kind
// (the retired category) stay.
func (r refEntries) SetTerms(_ context.Context, entryID string, termIDs []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var kept []string
	for _, tid := range r.entryTerms[entryID] {
		if t, ok := r.terms[tid]; ok && t.Kind != taxonomy.KindTag {
			kept = append(kept, tid)
		}
	}
	for _, tid := range termIDs {
		if !slices.Contains(kept, tid) {
			kept = append(kept, tid)
		}
	}
	r.entryTerms[entryID] = kept
	return nil
}

// tagIDs is the entry's links minus those to a term of another kind. Callers
// hold the lock.
func (r *reference) tagIDs(entryID string) []string {
	var out []string
	for _, tid := range r.entryTerms[entryID] {
		if t, ok := r.terms[tid]; ok && t.Kind != taxonomy.KindTag {
			continue
		}
		out = append(out, tid)
	}
	return out
}

// refPage sorts by (created_at, id) in the resolved direction, then applies the
// full sdk/pkg/list list matrix — cursor or offset mode, the reverse-probe prev
// page, and the optional count — the same keyset shape the dialect stores
// implement, hand-rolled here so the reference impl paginates identically. It
// encodes the cursor from the record's stored created_at (this store keeps
// nanoseconds, so no truncation happens), which is the property the precision
// case guards. created_at is the only sortable field (content.OrderFields,
// media.OrderFields); key reads a record's created_at and id.
func refPage[T any](items []T, req list.Request, fields map[string]list.OrderField, key func(T) (time.Time, string)) (list.Page[T], error) {
	if err := req.Validate(); err != nil {
		return list.Page[T]{}, err
	}
	if req.Order.Field != "" {
		if _, ok := fields[req.Order.Field]; !ok {
			return list.Page[T]{}, fmt.Errorf("unknown order field %q: %w", req.Order.Field, sdk.ErrInvalidInput)
		}
	}
	asc := req.Order.Direction == list.ASC

	sort.Slice(items, func(i, j int) bool {
		ti, idi := key(items[i])
		tj, idj := key(items[j])
		if !ti.Equal(tj) {
			if asc {
				return ti.Before(tj)
			}
			return ti.After(tj)
		}
		if asc {
			return idi < idj
		}
		return idi > idj
	})

	total := int64(len(items))
	limit := req.NormalizedLimit(list.Limits{})
	encode := func(e T) (string, error) {
		at, id := key(e)
		return list.EncodeCursor(orderField, at, id)
	}

	if req.ResolvedStrategy() == list.StrategyOffset {
		window := items
		if req.Offset < len(window) {
			window = window[req.Offset:]
		} else {
			window = window[:0]
		}
		if len(window) > limit+1 {
			window = window[:limit+1]
		}
		pg, err := list.TrimPage(window, limit, encode)
		if err != nil {
			return list.Page[T]{}, err
		}
		pg.NextCursor = ""
		pg.HasPrev = req.Offset > 0
		if req.WithCount {
			pg.Total = &total
		}
		return pg, nil
	}

	cur, err := list.DecodeCursor(req.Cursor, orderField)
	if err != nil {
		return list.Page[T]{}, err
	}

	var cv time.Time
	forward := items
	if cur != nil {
		var ok bool
		cv, ok = cur.OrderValue.(time.Time)
		if !ok {
			return list.Page[T]{}, fmt.Errorf("cursor order value must be a timestamp: %w", sdk.ErrInvalidInput)
		}
		forward = forward[:0:0]
		for _, e := range items {
			if refAfterCursor(e, key, cv, cur.PK, asc) {
				forward = append(forward, e)
			}
		}
	}
	window := forward
	if len(window) > limit+1 {
		window = window[:limit+1]
	}
	pg, err := list.TrimPage(window, limit, encode)
	if err != nil {
		return list.Page[T]{}, err
	}

	if cur != nil {
		var before []T
		for _, e := range items {
			if !refAfterCursor(e, key, cv, cur.PK, asc) {
				before = append(before, e)
			}
		}
		if len(before) > limit+1 {
			before = before[len(before)-limit-1:]
		}
		if err := list.MarkPrevPage(&pg, before, limit, encode); err != nil {
			return list.Page[T]{}, err
		}
	}

	if req.WithCount {
		pg.Total = &total
	}
	return pg, nil
}

// entryKey and assetKey are refPage's keys: a record's created_at and id.
func entryKey(e content.Entry) (time.Time, string) { return e.CreatedAt, e.ID }
func assetKey(a media.Asset) (time.Time, string)   { return a.CreatedAt, a.ID }

// refAfterCursor reports whether e sorts strictly after the cursor under the
// resolved direction — the next-page predicate.
func refAfterCursor[T any](e T, key func(T) (time.Time, string), cv time.Time, cpk string, asc bool) bool {
	at, id := key(e)
	if !at.Equal(cv) {
		if asc {
			return at.After(cv)
		}
		return at.Before(cv)
	}
	if asc {
		return id > cpk
	}
	return id < cpk
}

// --- taxonomy.TermRepository ---

type refTerms struct{ *reference }

func (r refTerms) Get(_ context.Context, id string) (taxonomy.Term, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.terms[id]
	if !ok || t.Kind != taxonomy.KindTag {
		return taxonomy.Term{}, sdk.ErrNotFound
	}
	return t, nil
}

func (r refTerms) GetBySlug(_ context.Context, kind taxonomy.Kind, slug string) (taxonomy.Term, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, t := range r.terms {
		if t.Kind == kind && t.Slug == slug {
			return t, nil
		}
	}
	return taxonomy.Term{}, sdk.ErrNotFound
}

func (r refTerms) ListByKind(_ context.Context, kind taxonomy.Kind) ([]taxonomy.Term, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []taxonomy.Term
	for _, t := range r.terms {
		if t.Kind == kind && kind == taxonomy.KindTag {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r refTerms) Create(_ context.Context, t taxonomy.Term) (taxonomy.Term, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ex := range r.terms {
		if ex.Kind == t.Kind && ex.Slug == t.Slug {
			return taxonomy.Term{}, sdk.ErrAlreadyExists
		}
	}
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if t.ID == "" {
		t.ID = ids.MustGenerate()
	}
	r.terms[t.ID] = t
	return t, nil
}

func (r refTerms) Update(_ context.Context, id string, t taxonomy.Term) (taxonomy.Term, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.terms[id]; !ok {
		return taxonomy.Term{}, sdk.ErrNotFound
	}
	for xid, ex := range r.terms {
		if xid != id && ex.Kind == t.Kind && ex.Slug == t.Slug {
			return taxonomy.Term{}, sdk.ErrAlreadyExists
		}
	}
	r.terms[id] = t
	return t, nil
}

func (r refTerms) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.terms, id)
	// Drop the term from every entry's associations, mirroring the store's
	// "removes the term and any associations" contract.
	for entryID, ids := range r.entryTerms {
		kept := ids[:0:0]
		for _, tid := range ids {
			if tid != id {
				kept = append(kept, tid)
			}
		}
		r.entryTerms[entryID] = kept
	}
	return nil
}

// --- menus.MenuRepository ---

type refMenus struct{ *reference }

func (r refMenus) CreateMenu(_ context.Context, m menus.Menu) (menus.Menu, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ex := range r.menus {
		if ex.Slug == m.Slug {
			return menus.Menu{}, sdk.ErrAlreadyExists
		}
	}
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if m.ID == "" {
		m.ID = ids.MustGenerate()
	}
	r.menus[m.ID] = m
	return m, nil
}

func (r refMenus) GetMenu(_ context.Context, id string) (menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.menus[id]
	if !ok {
		return menus.Menu{}, sdk.ErrNotFound
	}
	return m, nil
}

func (r refMenus) GetMenuBySlug(_ context.Context, slug string) (menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, m := range r.menus {
		if m.Slug == slug {
			return m, nil
		}
	}
	return menus.Menu{}, sdk.ErrNotFound
}

func (r refMenus) ListMenus(_ context.Context) ([]menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]menus.Menu, 0, len(r.menus))
	for _, m := range r.menus {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r refMenus) ItemsForMenu(_ context.Context, menuID string) ([]menus.MenuItem, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []menus.MenuItem
	for _, it := range r.items {
		if it.MenuID == menuID {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ParentID == out[j].ParentID {
			return out[i].Position < out[j].Position
		}
		return out[i].ParentID < out[j].ParentID
	})
	return out, nil
}

func (r refMenus) AddItem(_ context.Context, item menus.MenuItem) (menus.MenuItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if item.ID == "" {
		item.ID = ids.MustGenerate()
	}
	r.items[item.ID] = item
	return item, nil
}

func (r refMenus) GetItem(_ context.Context, id string) (menus.MenuItem, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	it, ok := r.items[id]
	if !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	return it, nil
}

func (r refMenus) UpdateItem(_ context.Context, id string, item menus.MenuItem) (menus.MenuItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	r.items[id] = item
	return item, nil
}

func (r refMenus) UpdateMenu(_ context.Context, id string, m menus.Menu) (menus.Menu, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.menus[id]
	if !ok {
		return menus.Menu{}, sdk.ErrNotFound
	}
	cur.Name, cur.UpdatedAt = m.Name, m.UpdatedAt
	r.menus[id] = cur
	return cur, nil
}

func (r refMenus) DeleteMenu(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.menus[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(r.menus, id)
	for iid, it := range r.items {
		if it.MenuID == id {
			delete(r.items, iid)
		}
	}
	return nil
}

func (r refMenus) DeleteItem(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	return nil
}

// --- media.AssetRepository ---

type refAssets struct{ *reference }

func (r refAssets) Create(_ context.Context, a media.Asset) (media.Asset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if a.ID == "" {
		a.ID = ids.MustGenerate()
	}
	r.assets[a.ID] = a
	return a, nil
}

func (r refAssets) Get(_ context.Context, id string) (media.Asset, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.assets[id]
	if !ok {
		return media.Asset{}, sdk.ErrNotFound
	}
	return a, nil
}

func (r refAssets) GetMany(_ context.Context, ids []string) (map[string]media.Asset, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]media.Asset{}
	for _, id := range ids {
		if a, ok := r.assets[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}

func (r refAssets) UpdateAlt(_ context.Context, id, alt string) (media.Asset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.assets[id]
	if !ok {
		return media.Asset{}, sdk.ErrNotFound
	}
	a.Alt = alt
	r.assets[id] = a
	return a, nil
}

func (r refAssets) List(_ context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var all []media.Asset
	for _, a := range r.assets {
		if list.MatchesSearch(a.Filename, q.Search) {
			all = append(all, a)
		}
	}
	return refPage(all, q.Request, media.OrderFields, assetKey)
}

func (r refAssets) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.assets, id)
	return nil
}

// --- messaging.InquiryRepository ---

type refInquiries struct{ *reference }

func (r refInquiries) Create(_ context.Context, in messaging.Inquiry) (messaging.Inquiry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if in.ID == "" {
		in.ID = ids.MustGenerate()
	}
	r.inquiries[in.ID] = in
	return in, nil
}

func (r refInquiries) List(_ context.Context) ([]messaging.Inquiry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]messaging.Inquiry, 0, len(r.inquiries))
	for _, in := range r.inquiries {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (r refInquiries) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.inquiries[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(r.inquiries, id)
	return nil
}

// DeleteByEmail matches with strings.EqualFold, which agrees with the port's
// ASCII case fold on the ASCII range.
func (r refInquiries) DeleteByEmail(_ context.Context, email string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for id, in := range r.inquiries {
		if strings.EqualFold(in.Email, email) {
			delete(r.inquiries, id)
			n++
		}
	}
	return n, nil
}

func (r refInquiries) PurgeBefore(_ context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("inquiry purge limit %d must be positive: %w", limit, sdk.ErrInvalidInput)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []messaging.Inquiry
	for _, in := range r.inquiries {
		if !in.CreatedAt.After(before) {
			due = append(due, in)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].CreatedAt.Equal(due[j].CreatedAt) {
			return due[i].ID < due[j].ID
		}
		return due[i].CreatedAt.Before(due[j].CreatedAt)
	})
	if len(due) > limit {
		due = due[:limit]
	}
	for _, in := range due {
		delete(r.inquiries, in.ID)
	}
	return len(due), nil
}
