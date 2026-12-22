package store

import (
	"fmt"
	"time"
)

// The counters of delivery_log_days (migration 0007): what the reconcile sweep
// and the log tailer did, a row per day of the container's zone, read off a copy of the database
// to decide the sweep's fate (audit 2026-10-12, stage 1). No page shows them.

// deliveryLogKeepDays is how long a day of the counters is kept.
const deliveryLogKeepDays = 366

// deliveryLogCounters are the columns addDeliveryLogDay may add to: the
// name is put into the statement, so nothing else may reach it.
var deliveryLogCounters = map[string]bool{
	"reconcile_closed": true, "reconcile_missed": true, "tailer_blind_seconds": true,
}

// addDeliveryLogDay adds n to one counter of the day of at.
func (s *Store) addDeliveryLogDay(at time.Time, column string, n int64) error {
	if !deliveryLogCounters[column] {
		return fmt.Errorf("delivery log day: no counter %q", column)
	}
	if n <= 0 {
		return nil
	}
	_, err := s.db.Exec(fmt.Sprintf(
		`INSERT INTO delivery_log_days (day, %[1]s) VALUES (?, ?)
		 ON CONFLICT (day) DO UPDATE SET %[1]s = %[1]s + excluded.%[1]s`, column),
		at.Local().Format(dayLayout), n,
	)
	if err != nil {
		return fmt.Errorf("delivery log day, %s: %w", column, err)
	}
	return nil
}

// AddReconcileClosed counts n rows the reconcile sweep closed.
func (s *Store) AddReconcileClosed(at time.Time, n int64) error {
	return s.addDeliveryLogDay(at, "reconcile_closed", n)
}

// AddReconcileMissed counts n rows the sweep closed whose delivery line was
// in mail.log all along: the tailer did not read it.
func (s *Store) AddReconcileMissed(at time.Time, n int64) error {
	return s.addDeliveryLogDay(at, "reconcile_missed", n)
}

// AddTailerBlind counts a stretch the log tailer could not read mail.log,
// on the day it began. Under a second counts nothing.
func (s *Store) AddTailerBlind(from time.Time, d time.Duration) error {
	return s.addDeliveryLogDay(from, "tailer_blind_seconds", int64(d/time.Second))
}

// SetQueuedOverLifetime records how many rows are still queued past Postfix's
// queue lifetime. It is a level, not a sum: each sweep overwrites the day's
// value, so a past day keeps what its last sweep saw.
func (s *Store) SetQueuedOverLifetime(at time.Time, n int64) error {
	_, err := s.db.Exec(
		`INSERT INTO delivery_log_days (day, queued_over_lifetime) VALUES (?, ?)
		 ON CONFLICT (day) DO UPDATE SET queued_over_lifetime = excluded.queued_over_lifetime`,
		at.Local().Format(dayLayout), n,
	)
	if err != nil {
		return fmt.Errorf("delivery log day, queued_over_lifetime: %w", err)
	}
	return nil
}

// countOpenQuery is CountOpenOlderThan's, by idx_send_log_open (openRows).
const countOpenQuery = `SELECT COUNT(*) FROM send_log WHERE ` + openRows + ` AND created_at < ?`

// CountOpenOlderThan counts the rows still open - "queued" or "deferred" -
// that were accepted before cutoff. created_at is RFC3339 UTC, so the strings
// compare as times.
func (s *Store) CountOpenOlderThan(cutoff time.Time) (int64, error) {
	var n int64
	err := s.db.QueryRow(countOpenQuery, cutoff.UTC().Format(time.RFC3339)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count queued send_log rows: %w", err)
	}
	return n, nil
}

// DeliveryLogDay is one day of the counters, for tests and for reading a copy.
type DeliveryLogDay struct {
	Day                                               string
	Closed, Missed, Contradicted, BlindSeconds, Stuck int64
}

// DeliveryLogDays returns the counted days, oldest first.
func (s *Store) DeliveryLogDays() ([]DeliveryLogDay, error) {
	rows, err := s.db.Query(
		`SELECT day, reconcile_closed, reconcile_missed, reconcile_contradicted, tailer_blind_seconds, queued_over_lifetime
		 FROM delivery_log_days ORDER BY day`)
	if err != nil {
		return nil, fmt.Errorf("delivery log days: %w", err)
	}
	defer rows.Close()
	var out []DeliveryLogDay
	for rows.Next() {
		var d DeliveryLogDay
		if err := rows.Scan(&d.Day, &d.Closed, &d.Missed, &d.Contradicted, &d.BlindSeconds, &d.Stuck); err != nil {
			return nil, fmt.Errorf("scan delivery log day: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TailerBlindTotals is one period of the Log tailer card: how long the tailer
// could not read mail.log.
type TailerBlindTotals struct {
	Blind time.Duration
}

// TailerBlindStats is the Log tailer card's history (Health; review 2026-12-22,
// RV-M12): the stretches the tailer could not read mail.log, summed over the
// same periods as the Sender check card. AddTailerBlind writes a stretch as it
// ends and once a minute while it lasts, so today is complete only once the
// stretch is over - the card says so, and the live state comes from
// logtail.Reading, not from here.
type TailerBlindStats struct {
	Today, Month, Year TailerBlindTotals
	// Since is the first day counted; zero before anything was.
	Since time.Time
}

// TailerBlindStats sums the counted blind stretches over the card's three
// periods: today, the last 30 days and the last 12 months, the bounds
// senderCheckStats uses.
func (s *Store) TailerBlindStats(now time.Time) (TailerBlindStats, error) {
	now = now.Local()
	var out TailerBlindStats
	sum := func(days int) (TailerBlindTotals, error) {
		var secs int64
		err := s.db.QueryRow(
			`SELECT COALESCE(SUM(tailer_blind_seconds), 0)
			 FROM delivery_log_days WHERE day > ? AND day <= ?`,
			now.AddDate(0, 0, -days).Format(dayLayout), now.Format(dayLayout),
		).Scan(&secs)
		if err != nil {
			return TailerBlindTotals{}, fmt.Errorf("tailer blind stats: %w", err)
		}
		return TailerBlindTotals{Blind: time.Duration(secs) * time.Second}, nil
	}
	var err error
	if out.Today, err = sum(1); err != nil {
		return out, err
	}
	if out.Month, err = sum(30); err != nil {
		return out, err
	}
	if out.Year, err = sum(365); err != nil {
		return out, err
	}
	// The first day counted is the oldest inside the year's window - the
	// window the sums above cover, since a day older than it is not in any of
	// them and a card whose "counted since" named it would claim history it
	// does not show.
	var oldest string
	if err := s.db.QueryRow(
		`SELECT COALESCE(MIN(day), '') FROM delivery_log_days
		  WHERE tailer_blind_seconds > 0 AND day > ? AND day <= ?`,
		now.AddDate(0, 0, -365).Format(dayLayout), now.Format(dayLayout),
	).Scan(&oldest); err != nil {
		return out, fmt.Errorf("tailer blind stats: %w", err)
	}
	out.Since, _ = time.ParseInLocation(dayLayout, oldest, time.Local)
	return out, nil
}

// PruneDeliveryLogDays deletes the days older than a year.
func (s *Store) PruneDeliveryLogDays(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM delivery_log_days WHERE day < ?`,
		now.Local().AddDate(0, 0, -deliveryLogKeepDays).Format(dayLayout))
	if err != nil {
		return fmt.Errorf("prune delivery log days: %w", err)
	}
	return nil
}
