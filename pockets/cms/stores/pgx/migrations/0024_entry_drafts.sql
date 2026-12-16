-- An entry's pending working copy: at most one per entry. Public reads never
-- touch it; publish applies the snapshot to entries/entry_fields. snapshot is
-- the entry service's JSON, kept byte for byte (TEXT, never jsonb).
CREATE TABLE IF NOT EXISTS entry_drafts (
    entry_id   TEXT COLLATE "C" PRIMARY KEY REFERENCES entries (id) ON DELETE CASCADE,
    snapshot   TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
