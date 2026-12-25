-- Spam lists bound to domains (owner, 2026-12-24).
--
-- An allow/deny entry may apply to one inbound domain or to all (NULL = all).
-- The panel writes the entries the filter sees; the filter (rspamd,
-- deploy/antispam/rspamd/multimap.conf) needs to know the domain, so the row
-- carries it and internal/inbound/lists.go writes one map line per entry.
--
-- Uniqueness: the old UNIQUE (list_type, entry_type, value) made the same
-- value impossible twice - on two domains, or once for all and once for one.
-- The unique key becomes the domain as well. SQLite treats NULLs as distinct,
-- so an index on (list_type, entry_type, value, inbound_domain_id) would let
-- many "all" rows through; the partial indexes below cover the two cases
-- separately - one "all" per value, and one entry per (value, domain).
--
-- The table of 0002 carries the old UNIQUE and SQLite cannot drop a
-- constraint, so the table is rebuilt around the new column. This migration
-- reached no release (it landed with the domain-bound lists of 2026-12-24);
-- the rebuild is what an install that ran its first form would have missed,
-- and there is none.

CREATE TABLE inbound_spam_list_new (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    list_type         TEXT NOT NULL CHECK (list_type IN ('allow', 'deny')),
    entry_type        TEXT NOT NULL CHECK (entry_type IN ('address', 'domain', 'ip')),
    value             TEXT NOT NULL,
    note              TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL,
    inbound_domain_id INTEGER REFERENCES inbound_domains(id) ON DELETE CASCADE
);

INSERT INTO inbound_spam_list_new (id, list_type, entry_type, value, note, created_at, inbound_domain_id)
    SELECT id, list_type, entry_type, value, note, created_at, NULL FROM inbound_spam_list;

DROP TABLE inbound_spam_list;
ALTER TABLE inbound_spam_list_new RENAME TO inbound_spam_list;

CREATE UNIQUE INDEX IF NOT EXISTS idx_spam_list_all
    ON inbound_spam_list (list_type, entry_type, value)
    WHERE inbound_domain_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_spam_list_domain
    ON inbound_spam_list (list_type, entry_type, value, inbound_domain_id)
    WHERE inbound_domain_id IS NOT NULL;
