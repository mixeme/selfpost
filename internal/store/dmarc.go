package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// DMARCReportsMaxKeep is how many parsed reports are kept before pruning.
	DMARCReportsMaxKeep = 500
	// DMARCReportsMaxBytes is the payload one domain's reports may hold
	// together - every text column of the reports and their records - before
	// the oldest are deleted (pruneDMARCByBytes). 256 MiB is roughly 160 000
	// realistic reports (1.6 KiB measured), far more than the 90 days of
	// history a busy domain makes, and about a tenth of one domain's worst
	// case at the parser's limits (0.82 GiB for 500 reports, measured
	// 2026-12-22, RV-M11).
	DMARCReportsMaxBytes = 256 << 20
	// DMARCReportsMaxAgeDays drops reports older than this window.
	DMARCReportsMaxAgeDays = 90
	// DMARCParseFailuresKey counts ingest failures (settings).
	DMARCParseFailuresKey = "dmarc_parse_failures_total"
)

// ErrDMARCReportNotFound is returned when a report id does not exist.
var ErrDMARCReportNotFound = errors.New("dmarc report not found")

// DMARCReport is one parsed aggregate summary.
type DMARCReport struct {
	ID           int64
	Domain       string
	Reporter     string
	ReportID     string
	PeriodBegin  time.Time
	PeriodEnd    time.Time
	ReceivedAt   time.Time
	ContactEmail string
	PolicyP      string
	PolicySP     string
	PolicyPct    int
	PolicyADKIM  string
	PolicyASPF   string
	PassCount    int
	FailCount    int
	Recipient    string
	Records      []DMARCReportRecord
}

// DMARCReportRecord is one source row inside a report.
type DMARCReportRecord struct {
	SourceIP    string
	Count       int
	Disposition string
	SPFResult   string
	DKIMResult  string
	HeaderFrom  string
}

// DMARCReportSummary is a list-row without per-record detail.
type DMARCReportSummary struct {
	ID          int64
	Domain      string
	Reporter    string
	PeriodBegin time.Time
	PeriodEnd   time.Time
	ReceivedAt  time.Time
	PassCount   int
	FailCount   int
}

// DMARCSourceRollup aggregates pass/fail per source over a window.
type DMARCSourceRollup struct {
	SourceIP    string
	PassCount   int
	FailCount   int
	Disposition string
}

// DMARCIngestStats is panel-facing ingest health.
type DMARCIngestStats struct {
	LastReceivedAt *time.Time
	KeptThisWeek   int
	ParseFailures  int
	IngestOK       bool
}

// ErrNoSuchReportDomain is a DMARC report for a domain this relay does not
// have: the domain was deleted between the sender's check and the insert, or
// it was never here.
var ErrNoSuchReportDomain = errors.New("no such domain for the DMARC report")

// InsertDMARCReport stores a parsed report and its records, replacing any prior
// row with the same reporter/report_id/domain triple; the prior report's
// records go with it by ON DELETE CASCADE (see DeleteDomain). The domain is
// looked up inside the transaction: a report that arrived for a domain deleted
// - and maybe added again - meanwhile is ErrNoSuchReportDomain, not a row
// under the name's new owner (review 2026-12-22, RV-M4).
func (s *Store) InsertDMARCReport(rep DMARCReport) (int64, error) {
	// The first statement is a write (see UpdateStatus).
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin insert dmarc report: %w", err)
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM domains WHERE name = ? COLLATE NOCASE`, strings.TrimSpace(rep.Domain)).Scan(&n); err != nil {
		return 0, fmt.Errorf("domain of dmarc report: %w", err)
	}
	if n == 0 {
		return 0, ErrNoSuchReportDomain
	}

	if _, err := tx.Exec(
		`DELETE FROM dmarc_reports WHERE reporter = ? AND report_id = ? AND domain = ?`,
		rep.Reporter, rep.ReportID, rep.Domain,
	); err != nil {
		return 0, fmt.Errorf("delete prior dmarc report: %w", err)
	}

	res, err := tx.Exec(`
		INSERT INTO dmarc_reports (
			domain, reporter, report_id, period_begin, period_end, received_at,
			contact_email, policy_p, policy_sp, policy_pct, policy_adkim, policy_aspf,
			pass_count, fail_count, recipient
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rep.Domain, rep.Reporter, rep.ReportID,
		rep.PeriodBegin.UTC().Format(time.RFC3339),
		rep.PeriodEnd.UTC().Format(time.RFC3339),
		rep.ReceivedAt.UTC().Format(time.RFC3339),
		rep.ContactEmail, rep.PolicyP, rep.PolicySP, rep.PolicyPct,
		rep.PolicyADKIM, rep.PolicyASPF, rep.PassCount, rep.FailCount, rep.Recipient,
	)
	if err != nil {
		return 0, fmt.Errorf("insert dmarc report: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("dmarc report id: %w", err)
	}
	for _, rec := range rep.Records {
		if _, err := tx.Exec(`
			INSERT INTO dmarc_report_records (
				report_row_id, source_ip, count, disposition, spf_result, dkim_result, header_from
			) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, rec.SourceIP, rec.Count, rec.Disposition, rec.SPFResult, rec.DKIMResult, rec.HeaderFrom,
		); err != nil {
			return 0, fmt.Errorf("insert dmarc record: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit dmarc report: %w", err)
	}
	return id, nil
}

// PruneDMARCReports enforces the age cap for every domain, and for domain the
// count cap and the byte budget. The caps are kept per domain on purpose:
// reports are accepted from anyone who knows a domain's report address, and
// with one cap for the whole instance a stranger filing reports under one
// domain would push every other domain's reports out.
func (s *Store) PruneDMARCReports(domain string) error {
	cutoff := time.Now().UTC().AddDate(0, 0, -DMARCReportsMaxAgeDays).Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM dmarc_reports WHERE received_at < ?`, cutoff); err != nil {
		return fmt.Errorf("prune dmarc by age: %w", err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM dmarc_reports WHERE domain = ?`, domain).Scan(&count); err != nil {
		return fmt.Errorf("count dmarc reports: %w", err)
	}
	if count > DMARCReportsMaxKeep {
		excess := count - DMARCReportsMaxKeep
		if _, err := s.db.Exec(`
			DELETE FROM dmarc_reports WHERE id IN (
				SELECT id FROM dmarc_reports WHERE domain = ? ORDER BY received_at ASC LIMIT ?
			)`, domain, excess); err != nil {
			return fmt.Errorf("prune dmarc by count: %w", err)
		}
	}
	return s.pruneDMARCByBytes(domain, DMARCReportsMaxBytes)
}

// pruneDMARCByBytes deletes domain's oldest reports, records and all, while
// what it keeps is over budget (DMARCReportsMaxBytes in production; the test
// passes its own, since the real budget on real report sizes is many rows).
// The count cap alone is no byte budget: measured 2026-12-22 (RV-M11), 500
// reports at the parser's limits were 0.82 GiB with the field limits, 3.21 GiB
// before them, and a realistic report is 1.6 KiB - the cap lets a stranger
// with the report address decide which.
//
// The size counted is the payload: every text column of a report and of its
// records. SQLite's own overhead (row headers, indexes, pages) is not counted,
// so the file on disk is larger - about a tenth for the records, from the same
// measurement - and the budget is a bound on what is stored, not a promise of
// the file's size.
func (s *Store) pruneDMARCByBytes(domain string, budget int64) error {
	// One pass over the domain's reports, newest first, with each one's size
	// (its own text plus its records'): what is kept is the newest prefix
	// under the budget. Measuring again after every delete instead would be
	// a whole scan per deleted report - the test of this took a minute.
	rows, err := s.db.Query(`
		SELECT p.id,
			length(p.domain) + length(p.reporter) + length(p.report_id)
			+ length(p.period_begin) + length(p.period_end) + length(p.received_at)
			+ length(p.contact_email) + length(p.policy_p) + length(p.policy_sp)
			+ length(p.policy_adkim) + length(p.policy_aspf) + length(p.recipient)
			+ COALESCE((SELECT SUM(length(source_ip) + length(disposition)
				+ length(spf_result) + length(dkim_result) + length(header_from))
				FROM dmarc_report_records r WHERE r.report_row_id = p.id), 0)
		FROM dmarc_reports p WHERE p.domain = ? ORDER BY p.received_at DESC, p.id DESC`, domain)
	if err != nil {
		return fmt.Errorf("measure dmarc reports: %w", err)
	}
	var held int64
	var over []int64
	for rows.Next() {
		var id, size int64
		if err := rows.Scan(&id, &size); err != nil {
			rows.Close()
			return fmt.Errorf("measure dmarc reports: %w", err)
		}
		held += size
		if held > budget {
			over = append(over, id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("measure dmarc reports: %w", err)
	}
	rows.Close()
	for _, id := range over {
		if _, err := s.db.Exec(`DELETE FROM dmarc_reports WHERE id = ?`, id); err != nil {
			return fmt.Errorf("prune dmarc by bytes: %w", err)
		}
	}
	return nil
}

// CountDMARCReports is how many reports a domain has: what deleting it
// deletes with it (DeleteDomain).
func (s *Store) CountDMARCReports(domain string) (int, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM dmarc_reports WHERE domain = ?`, domain).Scan(&n); err != nil {
		return 0, fmt.Errorf("count dmarc reports of %s: %w", domain, err)
	}
	return n, nil
}

// IncrDMARCParseFailures bumps the failure counter in settings, in one
// statement: the counter is read and written as a whole by the ingest worker
// and by the panel's own reading of it, and the read-then-write pair this used
// to be lost an increment whenever the two overlapped (review 2026-12-22, the
// low findings; L22 of the 2026-10-12 audit (registry in docs/findings.md).
//
// CAST(NULLIF(value, ”) AS INTEGER) keeps a non-numeric or empty value from
// failing the upsert: it counts as 0 and the row becomes 1, which is what the
// old %d-into-0 scan did.
func (s *Store) IncrDMARCParseFailures() error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, '1')
		 ON CONFLICT(key) DO UPDATE
		    SET value = CAST(CAST(NULLIF(settings.value, '') AS INTEGER) + 1 AS TEXT)`,
		DMARCParseFailuresKey,
	)
	if err != nil {
		return fmt.Errorf("count a dmarc parse failure: %w", err)
	}
	return nil
}

// DMARCReportScope is whose reports a listing may return: every domain's
// (AllDomains) or those of the named domains. A scope with neither is a viewer
// who reaches nothing and gets no rows — an empty list is never "all"; see
// SendLogFilter, which has the same shape.
type DMARCReportScope struct {
	AllDomains bool
	Domains    []string
}

// ListDMARCReports returns recent summaries within the scope.
func (s *Store) ListDMARCReports(scope DMARCReportScope, limit int) ([]DMARCReportSummary, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, domain, reporter, period_begin, period_end, received_at, pass_count, fail_count
		FROM dmarc_reports`
	var args []any
	if !scope.AllDomains {
		if len(scope.Domains) == 0 {
			return nil, nil
		}
		marks := make([]string, len(scope.Domains))
		for i, d := range scope.Domains {
			marks[i] = "?"
			args = append(args, d)
		}
		q += " WHERE domain IN (" + strings.Join(marks, ",") + ")"
	}
	q += " ORDER BY received_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("list dmarc reports: %w", err)
	}
	defer rows.Close()
	var out []DMARCReportSummary
	for rows.Next() {
		var (
			summary DMARCReportSummary
			begin   string
			end     string
			recv    string
		)
		if err := rows.Scan(&summary.ID, &summary.Domain, &summary.Reporter, &begin, &end, &recv, &summary.PassCount, &summary.FailCount); err != nil {
			return nil, err
		}
		summary.PeriodBegin, _ = time.Parse(time.RFC3339, begin)
		summary.PeriodEnd, _ = time.Parse(time.RFC3339, end)
		summary.ReceivedAt, _ = time.Parse(time.RFC3339, recv)
		out = append(out, summary)
	}
	return out, rows.Err()
}

// GetDMARCReport loads one report with records.
func (s *Store) GetDMARCReport(id int64) (DMARCReport, error) {
	row := s.db.QueryRow(`
		SELECT id, domain, reporter, report_id, period_begin, period_end, received_at,
		       contact_email, policy_p, policy_sp, policy_pct, policy_adkim, policy_aspf,
		       pass_count, fail_count, recipient
		FROM dmarc_reports WHERE id = ?`, id)
	rep, err := scanDMARCReport(row)
	if errors.Is(err, sql.ErrNoRows) {
		return DMARCReport{}, ErrDMARCReportNotFound
	}
	if err != nil {
		return DMARCReport{}, err
	}
	recs, err := s.listDMARCReportRecords(id)
	if err != nil {
		return DMARCReport{}, err
	}
	rep.Records = recs
	return rep, nil
}

// ListDMARCReportsForDomain returns summaries for one sending domain.
func (s *Store) ListDMARCReportsForDomain(domain string, limit int) ([]DMARCReportSummary, error) {
	return s.ListDMARCReports(DMARCReportScope{Domains: []string{domain}}, limit)
}

// DMARCDomainRollup summarises pass/fail for a domain over the last windowDays.
func (s *Store) DMARCDomainRollup(domain string, windowDays int) (pass, fail int, err error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -windowDays).Format(time.RFC3339)
	err = s.db.QueryRow(`
		SELECT COALESCE(SUM(pass_count), 0), COALESCE(SUM(fail_count), 0)
		FROM dmarc_reports WHERE domain = ? AND received_at >= ?`,
		domain, cutoff,
	).Scan(&pass, &fail)
	if err != nil {
		return 0, 0, fmt.Errorf("dmarc domain rollup: %w", err)
	}
	return pass, fail, nil
}

// DMARCSourceRollups aggregates per-source rows for a domain over windowDays.
func (s *Store) DMARCSourceRollups(domain string, windowDays int) ([]DMARCSourceRollup, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -windowDays).Format(time.RFC3339)
	rows, err := s.db.Query(`
		SELECT r.source_ip,
		       SUM(CASE WHEN r.spf_result = 'pass' OR r.dkim_result = 'pass' THEN r.count ELSE 0 END),
		       SUM(CASE WHEN r.spf_result != 'pass' AND r.dkim_result != 'pass' THEN r.count ELSE 0 END),
		       MAX(r.disposition)
		FROM dmarc_report_records r
		INNER JOIN dmarc_reports d ON d.id = r.report_row_id
		WHERE d.domain = ? AND d.received_at >= ?
		GROUP BY r.source_ip
		ORDER BY 2 DESC, 3 DESC`, domain, cutoff)
	if err != nil {
		return nil, fmt.Errorf("dmarc source rollups: %w", err)
	}
	defer rows.Close()
	var out []DMARCSourceRollup
	for rows.Next() {
		var rollup DMARCSourceRollup
		if err := rows.Scan(&rollup.SourceIP, &rollup.PassCount, &rollup.FailCount, &rollup.Disposition); err != nil {
			return nil, err
		}
		out = append(out, rollup)
	}
	return out, rows.Err()
}

// DMARCIngestStats returns ingest health for the panel.
func (s *Store) DMARCIngestStats() (DMARCIngestStats, error) {
	var stats DMARCIngestStats
	var last sql.NullString
	err := s.db.QueryRow(`SELECT MAX(received_at) FROM dmarc_reports`).Scan(&last)
	if err != nil {
		return stats, fmt.Errorf("dmarc last received: %w", err)
	}
	if last.Valid && last.String != "" {
		t, _ := time.Parse(time.RFC3339, last.String)
		stats.LastReceivedAt = &t
		stats.IngestOK = time.Since(t) < 8*24*time.Hour
	}
	weekCutoff := time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339)
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM dmarc_reports WHERE received_at >= ?`, weekCutoff).Scan(&stats.KeptThisWeek); err != nil {
		return stats, fmt.Errorf("dmarc week count: %w", err)
	}
	raw, err := s.GetSetting(DMARCParseFailuresKey)
	if err != nil {
		return stats, err
	}
	if raw != "" {
		fmt.Sscanf(raw, "%d", &stats.ParseFailures)
	}
	return stats, nil
}

func (s *Store) listDMARCReportRecords(reportID int64) ([]DMARCReportRecord, error) {
	rows, err := s.db.Query(`
		SELECT source_ip, count, disposition, spf_result, dkim_result, header_from
		FROM dmarc_report_records WHERE report_row_id = ? ORDER BY count DESC`, reportID)
	if err != nil {
		return nil, fmt.Errorf("list dmarc records: %w", err)
	}
	defer rows.Close()
	var out []DMARCReportRecord
	for rows.Next() {
		var rec DMARCReportRecord
		if err := rows.Scan(&rec.SourceIP, &rec.Count, &rec.Disposition, &rec.SPFResult, &rec.DKIMResult, &rec.HeaderFrom); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanDMARCReport(r scanRow) (DMARCReport, error) {
	var (
		rep   DMARCReport
		begin string
		end   string
		recv  string
	)
	if err := r.Scan(
		&rep.ID, &rep.Domain, &rep.Reporter, &rep.ReportID, &begin, &end, &recv,
		&rep.ContactEmail, &rep.PolicyP, &rep.PolicySP, &rep.PolicyPct,
		&rep.PolicyADKIM, &rep.PolicyASPF, &rep.PassCount, &rep.FailCount, &rep.Recipient,
	); err != nil {
		return DMARCReport{}, err
	}
	rep.PeriodBegin, _ = time.Parse(time.RFC3339, begin)
	rep.PeriodEnd, _ = time.Parse(time.RFC3339, end)
	rep.ReceivedAt, _ = time.Parse(time.RFC3339, recv)
	return rep, nil
}
