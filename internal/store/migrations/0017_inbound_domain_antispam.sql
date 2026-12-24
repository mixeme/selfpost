-- Per-domain spam filter switch (owner, 2026-12-24).
--
-- The inbound antispam milter (INBOUND_ANTISPAM_MILTER) is attached on port 25
-- for the whole instance; this column lets each inbound domain say whether the
-- filter applies to its mail. Empty milter on a row means "use the instance
-- default"; a non-empty action says accept (default) or tempfail.
ALTER TABLE inbound_domains ADD COLUMN inbound_antispam_milter TEXT;
ALTER TABLE inbound_domains ADD COLUMN inbound_antispam_action TEXT;
