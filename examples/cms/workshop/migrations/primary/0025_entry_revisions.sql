-- Published states of an entry, appended on publish and never updated.
-- snapshot uses the entry_drafts encoding, so a restore copies it into a draft.
CREATE TABLE IF NOT EXISTS entry_revisions (
    id         TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(16)))),
    entry_id   TEXT NOT NULL REFERENCES entries (id) ON DELETE CASCADE,
    snapshot   TEXT NOT NULL,
    created_at TEXT NOT NULL
);

-- Newest-first history per entry.
CREATE INDEX IF NOT EXISTS idx_entry_revisions_entry_created ON entry_revisions (entry_id, created_at, id);
