-- Spam lists bound to domains (owner, 2026-12-24).
--
-- An allow/deny entry may apply to one inbound domain, to several, or to all
-- (NULL = all). The panel writes the entries the filter sees; the filter
-- (rspamd, deploy/antispam/rspamd/multimap.conf) needs to know the domain, so
-- the row carries it and the panel writes one rule per domain-bearing entry
-- (a per-domain multimap rule, see internal/inbound/lists.go).
--
-- Uniqueness: the old UNIQUE (list_type, entry_type, value) made the same
-- value impossible on two lists; a per-domain entry and an all-domains entry
-- are different rows, so the unique key becomes the domain as well. SQLite
-- treats NULLs as distinct, so an index on (list_type, entry_type, value,
-- inbound_domain_id) would let many "all" rows through; the partial indexes
-- below cover the two cases separately - one "all" per value, and one entry
-- per (value, domain). A domain id of -1 stands for "all" in the index so
-- NULL is not special-cased by the engine (SQLite: NULLs compare distinct).
--
-- A value that exists on several domains at once is legal: it is several
-- rules, and the filter applies the first matching domain rule (deny over
-- allow, see multimap.conf).

CREATE UNIQUE INDEX IF NOT EXISTS idx_spam_list_all
    ON inbound_spam_list (list_type, entry_type, value)
    WHERE inbound_domain_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_spam_list_domain
    ON inbound_spam_list (list_type, entry_type, value, inbound_domain_id)
    WHERE inbound_domain_id IS NOT NULL;
