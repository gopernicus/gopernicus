-- Published states of an entry, appended on publish and never updated.
-- snapshot uses the entry_drafts encoding, so a restore copies it into a draft.
CREATE TABLE IF NOT EXISTS entry_revisions (
    id         TEXT COLLATE "C" PRIMARY KEY DEFAULT uuidv7()::text,
    entry_id   TEXT COLLATE "C" NOT NULL REFERENCES entries (id) ON DELETE CASCADE,
    snapshot   TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

-- Newest-first history per entry.
CREATE INDEX IF NOT EXISTS idx_entry_revisions_entry_created ON entry_revisions (entry_id, created_at, id);
