SET LOCAL lock_timeout = '5s';
-- Keyset list index: the media library pages assets newest first by
-- (created_at, id), matching the cursor's order field. Admitted, not
-- required — without it every page sorts the whole table.
CREATE INDEX IF NOT EXISTS idx_assets_created ON assets (created_at, id);
