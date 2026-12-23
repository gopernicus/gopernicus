// Package memstore is an in-memory implementation of the CMS pocket's
// repositories. It exists to prove the load-bearing property of the pocket
// module split (plan §2): a host can run pockets/cms with a store of its own
// choosing, so this module's graph pulls NO libsql — only pockets/cms (+ its
// theme deps) and sdk. It is a reference "bring your own store", not a
// production datastore: data lives in maps and is lost on exit.
//
// NOTE: this package is a verbatim copy of examples/minimal/pockets/cms/outbound/memstore —
// a host never reaches into another example's packages, so the
// two-pocket proof host owns its own copy of the cms store. Keep it in sync
// with the source if the cms ports change.
//
// The six repository ports reuse method names (Get/Create/List/Update/Delete)
// with different entity types, so one Go type cannot satisfy all of them. Each
// port is therefore a thin value over a shared *data holder.
package memstore

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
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

// ids assigns entity keys when a Create arrives with an empty ID (the
// sdk.DatabaseID strategy, amended D10) — mimicking a schema default.
var ids = sdk.IDGenerator{}

// orderField is the keyset order column entries paginate by; it must match the
// cursor's order field so a stale cursor from a different sort is ignored.
const orderField = "created_at"

// data holds every CMS entity in maps behind one mutex.
type data struct {
	mu         sync.RWMutex
	entries    map[string]content.Entry
	entryTerms map[string][]string
	terms      map[string]taxonomy.Term
	menus      map[string]menus.Menu
	items      map[string]menus.MenuItem
	assets     map[string]media.Asset
	inquiries  map[string]messaging.Inquiry
}

// Store is an in-memory CMS datastore. Its Repositories method yields the port
// set pockets/cms needs.
type Store struct{ d *data }

// New returns an empty Store.
func New() *Store {
	return &Store{d: &data{
		entries:    map[string]content.Entry{},
		entryTerms: map[string][]string{},
		terms:      map[string]taxonomy.Term{},
		menus:      map[string]menus.Menu{},
		items:      map[string]menus.MenuItem{},
		assets:     map[string]media.Asset{},
		inquiries:  map[string]messaging.Inquiry{},
	}}
}

// Repositories bundles the per-port views as the pocket's repository set.
func (s *Store) Repositories() cms.Repositories {
	return cms.Repositories{
		Entries:   entryRepo{s.d},
		Terms:     termRepo{s.d},
		Menus:     menuRepo{s.d},
		Media:     assetRepo{s.d},
		Inquiries: inquiryRepo{s.d},

		InquiryMaintenance: inquiryRepo{s.d},
	}
}

// --- content.EntryRepository ---

type entryRepo struct{ *data }

func (r entryRepo) Create(_ context.Context, e content.Entry) (content.Entry, error) {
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

func (r entryRepo) Update(_ context.Context, id string, e content.Entry) (content.Entry, error) {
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

func (r entryRepo) Get(_ context.Context, id string) (content.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[id]
	if !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	e.TermIDs = r.tagIDs(id)
	return e, nil
}

// GetMany returns the present entries among ids, keyed by ID, without term IDs.
func (r entryRepo) GetMany(_ context.Context, ids []string) (map[string]content.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]content.Entry{}
	for _, id := range ids {
		if e, ok := r.entries[id]; ok {
			out[id] = e
		}
	}
	return out, nil
}

func (r entryRepo) GetBySlug(_ context.Context, slug string) (content.Entry, error) {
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

func (r entryRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(r.entries, id)
	delete(r.entryTerms, id)
	return nil
}

func (r entryRepo) List(_ context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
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
	return pageOf(all, q.Request, content.OrderFields, entryKey)
}

func (r entryRepo) ListByTerm(_ context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
	types, err := q.TermTypes()
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var matched []content.Entry
	for id, e := range r.entries {
		if slices.Contains(types, e.Type) && (q.Status == "" || e.Status == q.Status) && slices.Contains(r.entryTerms[id], termID) && list.MatchesSearch(e.Title, q.Search) {
			matched = append(matched, e)
		}
	}
	return pageOf(matched, q.Request, content.OrderFields, entryKey)
}

// SetTerms replaces the entry's tag links; links to a term of another kind
// (the retired category) stay.
func (r entryRepo) SetTerms(_ context.Context, entryID string, termIDs []string) error {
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
func (d *data) tagIDs(entryID string) []string {
	var out []string
	for _, tid := range d.entryTerms[entryID] {
		if t, ok := d.terms[tid]; ok && t.Kind != taxonomy.KindTag {
			continue
		}
		out = append(out, tid)
	}
	return out
}

// --- taxonomy.TermRepository ---

type termRepo struct{ *data }

func (r termRepo) Get(_ context.Context, id string) (taxonomy.Term, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.terms[id]
	if !ok || t.Kind != taxonomy.KindTag {
		return taxonomy.Term{}, sdk.ErrNotFound
	}
	return t, nil
}

func (r termRepo) GetBySlug(_ context.Context, kind taxonomy.Kind, slug string) (taxonomy.Term, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, t := range r.terms {
		if t.Kind == kind && t.Slug == slug {
			return t, nil
		}
	}
	return taxonomy.Term{}, sdk.ErrNotFound
}

func (r termRepo) ListByKind(_ context.Context, kind taxonomy.Kind) ([]taxonomy.Term, error) {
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

func (r termRepo) Create(_ context.Context, t taxonomy.Term) (taxonomy.Term, error) {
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

func (r termRepo) Update(_ context.Context, id string, t taxonomy.Term) (taxonomy.Term, error) {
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

func (r termRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.terms, id)
	return nil
}

// --- menus.MenuRepository ---

type menuRepo struct{ *data }

func (r menuRepo) CreateMenu(_ context.Context, m menus.Menu) (menus.Menu, error) {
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

func (r menuRepo) GetMenu(_ context.Context, id string) (menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.menus[id]
	if !ok {
		return menus.Menu{}, sdk.ErrNotFound
	}
	return m, nil
}

func (r menuRepo) GetMenuBySlug(_ context.Context, slug string) (menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, m := range r.menus {
		if m.Slug == slug {
			return m, nil
		}
	}
	return menus.Menu{}, sdk.ErrNotFound
}

// UpdateMenu writes the name and updated_at; the slug never changes.
func (r menuRepo) UpdateMenu(_ context.Context, id string, m menus.Menu) (menus.Menu, error) {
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

// DeleteMenu removes a menu and its items.
func (r menuRepo) DeleteMenu(_ context.Context, id string) error {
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

func (r menuRepo) ListMenus(_ context.Context) ([]menus.Menu, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]menus.Menu, 0, len(r.menus))
	for _, m := range r.menus {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r menuRepo) ItemsForMenu(_ context.Context, menuID string) ([]menus.MenuItem, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []menus.MenuItem
	for _, it := range r.items {
		if it.MenuID == menuID {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out, nil
}

func (r menuRepo) AddItem(_ context.Context, item menus.MenuItem) (menus.MenuItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if item.ID == "" {
		item.ID = ids.MustGenerate()
	}
	r.items[item.ID] = item
	return item, nil
}

func (r menuRepo) GetItem(_ context.Context, id string) (menus.MenuItem, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	it, ok := r.items[id]
	if !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	return it, nil
}

func (r menuRepo) UpdateItem(_ context.Context, id string, item menus.MenuItem) (menus.MenuItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	r.items[id] = item
	return item, nil
}

func (r menuRepo) DeleteItem(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	return nil
}

// --- media.AssetRepository ---

type assetRepo struct{ *data }

func (r assetRepo) Create(_ context.Context, a media.Asset) (media.Asset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if a.ID == "" {
		a.ID = ids.MustGenerate()
	}
	r.assets[a.ID] = a
	return a, nil
}

func (r assetRepo) Get(_ context.Context, id string) (media.Asset, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.assets[id]
	if !ok {
		return media.Asset{}, sdk.ErrNotFound
	}
	return a, nil
}

// GetMany returns the present assets among ids, keyed by ID.
func (r assetRepo) GetMany(_ context.Context, ids []string) (map[string]media.Asset, error) {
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

// UpdateAlt sets an asset's alt text.
func (r assetRepo) UpdateAlt(_ context.Context, id, alt string) (media.Asset, error) {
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

func (r assetRepo) List(_ context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var all []media.Asset
	for _, a := range r.assets {
		if list.MatchesSearch(a.Filename, q.Search) {
			all = append(all, a)
		}
	}
	return pageOf(all, q.Request, media.OrderFields, assetKey)
}

func (r assetRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.assets, id)
	return nil
}

// --- messaging.InquiryRepository ---

type inquiryRepo struct{ *data }

func (r inquiryRepo) Create(_ context.Context, in messaging.Inquiry) (messaging.Inquiry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Empty ID → mimic a schema default (amended D10): assign the key at insert.
	if in.ID == "" {
		in.ID = ids.MustGenerate()
	}
	r.inquiries[in.ID] = in
	return in, nil
}

func (r inquiryRepo) List(_ context.Context) ([]messaging.Inquiry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]messaging.Inquiry, 0, len(r.inquiries))
	for _, in := range r.inquiries {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// --- messaging.InquiryEraser (the optional cms.Repositories.InquiryMaintenance) ---

func (r inquiryRepo) Delete(_ context.Context, id string) error {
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
func (r inquiryRepo) DeleteByEmail(_ context.Context, email string) (int, error) {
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

func (r inquiryRepo) PurgeBefore(_ context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("memstore: inquiry purge limit %d must be positive: %w", limit, sdk.ErrInvalidInput)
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

// pageOf sorts items by (created_at, id) in the resolved direction, then
// applies the sdk/pkg/list list matrix — cursor or offset mode, the reverse-probe
// prev page, and the optional count — the same keyset shape the dialect stores
// implement in SQL, hand-rolled here so this demo store paginates identically.
// created_at is the only sortable field (content.OrderFields,
// media.OrderFields); key reads a record's created_at and id.
func pageOf[T any](items []T, req list.Request, fields map[string]list.OrderField, key func(T) (time.Time, string)) (list.Page[T], error) {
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
			if afterCursor(e, key, cv, cur.PK, asc) {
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
			if !afterCursor(e, key, cv, cur.PK, asc) {
				before = append(before, e)
			}
		}
		// Include the boundary and one extra predecessor for the previous cursor.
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

// entryKey and assetKey are pageOf's keys: a record's created_at and id.
func entryKey(e content.Entry) (time.Time, string) { return e.CreatedAt, e.ID }
func assetKey(a media.Asset) (time.Time, string)   { return a.CreatedAt, a.ID }

// afterCursor reports whether e sorts strictly after the cursor under the
// resolved direction — the next-page predicate.
func afterCursor[T any](e T, key func(T) (time.Time, string), cv time.Time, cpk string, asc bool) bool {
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
