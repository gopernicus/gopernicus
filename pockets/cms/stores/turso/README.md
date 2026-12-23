# pockets/cms/stores/turso

The CMS pocket's **libSQL / SQLite** store adapter, the dialect sibling of
`pockets/cms/stores/pgx`. See that README for the shared structure; this file
carries the turso-specific upgrade steps.

## Pending drafts

`ListDrafts` (the admin's Pending changes list) sorts `entry_drafts` without an
index. If draft counts grow, add `entry_drafts (updated_at DESC, entry_id)` in a
new host migration.

## Media list

`0027_assets_created_idx.sql` adds `idx_assets_created` on `(created_at, id)`, the
access path of the paged media list. No boot check asks for it; after upgrading,
confirm 0027 is in your ledger.

## Converting categories to tags

The cms pocket keeps tags only (admin contract 0.5). Category rows and their entry
links stay in the database untouched: no read returns them, and saving an entry
replaces its tag links only. To bring old categories back as tags, run this once,
after taking the new cms and store tags. A category whose slug a tag already has
moves its links onto that tag and is deleted; every other category becomes a flat
tag. Revision snapshots that named a deleted category keep its id; restoring one
links nothing visible.

<!-- convert-categories -->
```sql
BEGIN;
INSERT OR IGNORE INTO entry_terms (entry_id, term_id)
SELECT et.entry_id, t.id
FROM entry_terms et
JOIN terms c ON c.id = et.term_id AND c.kind = 'category'
JOIN terms t ON t.kind = 'tag' AND t.slug = c.slug;
DELETE FROM entry_terms WHERE term_id IN (
  SELECT c.id FROM terms c JOIN terms t ON t.kind = 'tag' AND t.slug = c.slug WHERE c.kind = 'category');
DELETE FROM terms WHERE kind = 'category' AND slug IN (SELECT slug FROM terms WHERE kind = 'tag');
UPDATE terms SET kind = 'tag', parent_id = '' WHERE kind = 'category';
COMMIT;
```

`TestConvertCategories` (build tag `integration`) runs this block, read from this
file, against a seeded tag and category slug clash on a local file database.
