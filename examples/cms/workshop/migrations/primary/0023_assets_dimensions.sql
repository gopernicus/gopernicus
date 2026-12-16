-- Asset dimensions. APPEND-ONLY: 0016_assets.sql is already tagged and
-- immutable, so the columns arrive as ALTERs here. A host that copied 0001-0022
-- must copy and apply THIS file before deploying a binary built against the new
-- store tag.
--
-- This is the dialect sibling of the pgx 0023: same filename, same columns.
-- width and height are pixels, read on upload for an image whose format the host
-- can decode; 0 means unknown (every pre-existing row, and every non-image).
-- Themes emit them as <img width height> so the browser reserves the space and
-- the page does not shift as images load. SQLite's ADD COLUMN fills existing rows
-- from the DEFAULT, so no separate UPDATE is needed.
--
-- SQLite has no ADD COLUMN IF NOT EXISTS; the migration ledger's applied-once
-- guarantee is what makes this safe, exactly as it is for every CREATE TABLE here.
ALTER TABLE assets ADD COLUMN width INTEGER NOT NULL DEFAULT 0;
ALTER TABLE assets ADD COLUMN height INTEGER NOT NULL DEFAULT 0;
