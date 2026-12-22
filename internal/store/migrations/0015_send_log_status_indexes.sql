-- The status filter of the Outbound log (review 2026-12-22, RV-M5). A page,
-- or the count behind it, narrowed by status alone walked the whole send log:
-- measured with EXPLAIN QUERY PLAN, `status = ?` as literal and as bound
-- parameter alike gave `SCAN send_log`, for every status but a refused count,
-- which idx_send_log_rejected covered. The review proposed status literals;
-- the measurement showed literals alone change nothing.
--
-- A partial index per status is read whenever the query names that status,
-- literal or parameter (https://sqlite.org/partialindex.html § 4: a bound
-- parameter counts), and turns the scan into `SCAN ... USING INDEX`: only the
-- rows of that status are visited. A plain (status, id) was measured too and
-- dropped: SQLite then preferred it over idx_send_log_open and
-- idx_send_log_rejected for the open-rows sweep and the refusal queries, which
-- is a regression. These do not: each partial index is only a candidate for
-- the statements that name its status, so the sweep and the refusal queries
-- keep their own.
--
-- The key is id, not created_at: the page orders by id and a filtered page is
-- read in that order without a sort. One index per status rather than one over
-- the five: a status is a short list, and idx_send_log_open already covers the
-- two that are open together.
CREATE INDEX idx_send_log_queued ON send_log (id) WHERE status = 'queued';
CREATE INDEX idx_send_log_sent ON send_log (id) WHERE status = 'sent';
CREATE INDEX idx_send_log_deferred ON send_log (id) WHERE status = 'deferred';
CREATE INDEX idx_send_log_bounced ON send_log (id) WHERE status = 'bounced';
