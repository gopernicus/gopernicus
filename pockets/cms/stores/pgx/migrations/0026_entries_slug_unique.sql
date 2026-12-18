SET LOCAL lock_timeout = '5s';
-- Slugs are unique across every content type: an entry's public URL is
-- /{slug} or /{prefix}/{slug}, and any type can sit at the site root. Required,
-- not admitted: StatusCheck fails without it. The (type, slug) constraint from
-- 0018 stays. On a database where two types share a slug this fails and rolls
-- back; rename one and rerun.
CREATE UNIQUE INDEX IF NOT EXISTS idx_entries_slug ON entries (slug);
