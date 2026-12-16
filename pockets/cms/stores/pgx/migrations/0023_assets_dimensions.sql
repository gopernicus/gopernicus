SET LOCAL lock_timeout = '5s';
-- Asset dimensions. APPEND-ONLY: 0016_assets.sql is already tagged and
-- immutable, so the columns arrive as an ALTER here. A host that copied
-- 0001-0022 must copy and apply THIS file before deploying a binary built
-- against the new store tag.
--
-- width and height are pixels, read on upload for an image whose format the host
-- can decode; 0 means unknown (every pre-existing row, and every non-image).
-- Themes emit them as <img width height> so the browser reserves the space and
-- the page does not shift as images load. A constant DEFAULT makes ADD COLUMN a
-- metadata-only change (no table rewrite); the brief ACCESS EXCLUSIVE lock is
-- bounded by lock_timeout.
ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS width INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS height INTEGER NOT NULL DEFAULT 0;
