package store

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"time"
)

// RecalcAllAutoRateLimits recomputes max_messages for every auto-mode limit.
// Store errors for individual rows are logged and skipped (fail-open on the
// last successfully written limit). Returns how many rows were updated.
func (s *Store) RecalcAllAutoRateLimits(retentionDays, l1Max, l1Window int) (int, error) {
	rows, err := s.listAutoRateLimits()
	if err != nil {
		return 0, err
	}
	var updated int
	for _, rl := range rows {
		if err := s.recalcAutoRateLimit(rl, retentionDays, l1Max, l1Window); err != nil {
			log.Printf("store: auto rate-limit recalc %s ref %d: %v", rl.Scope, rl.RefID, err)
			continue
		}
		updated++
	}
	return updated, nil
}

// ErrNotAutoRateLimit is returned by RecalcAutoRateLimit for a limit that is
// missing or not in auto mode: there is nothing to recalculate. It is the one
// refusal of that call that is the administrator's to read.
var ErrNotAutoRateLimit = errors.New("rate limit not in auto mode")

// RecalcAutoRateLimit recomputes one auto-mode limit. Returns
// ErrNotAutoRateLimit when the row is missing or not in auto mode.
func (s *Store) RecalcAutoRateLimit(scope string, refID int64, retentionDays, l1Max, l1Window int) error {
	rl, ok, err := s.GetRateLimit(scope, refID)
	if err != nil {
		return err
	}
	if !ok || !rl.IsAuto() {
		return ErrNotAutoRateLimit
	}
	rl.Scope, rl.RefID = scope, refID
	return s.recalcAutoRateLimit(rl, retentionDays, l1Max, l1Window)
}

func (s *Store) listAutoRateLimits() ([]RateLimit, error) {
	rows, err := s.db.Query(
		`SELECT scope, ref_id, max_messages, window_seconds, mode, auto_multiplier, auto_updated_at
		 FROM rate_limits WHERE mode = ?`, RateLimitModeAuto,
	)
	if err != nil {
		return nil, fmt.Errorf("list auto rate limits: %w", err)
	}
	defer rows.Close()

	var out []RateLimit
	for rows.Next() {
		var scope string
		var refID int64
		var maxMsgs, windowSecs sql.NullInt64
		var mode sql.NullString
		var autoMult sql.NullFloat64
		var autoUpdated sql.NullString
		if err := rows.Scan(&scope, &refID, &maxMsgs, &windowSecs, &mode, &autoMult, &autoUpdated); err != nil {
			return nil, fmt.Errorf("scan auto rate limit: %w", err)
		}
		rl := RateLimit{
			Scope:         scope,
			RefID:         refID,
			MaxMessages:   int(maxMsgs.Int64),
			WindowSeconds: int(windowSecs.Int64),
			Mode:          mode.String,
		}
		if autoMult.Valid {
			rl.AutoMultiplier = autoMult.Float64
		}
		if autoUpdated.Valid {
			rl.AutoUpdatedAt, _ = time.Parse(time.RFC3339, autoUpdated.String)
		}
		out = append(out, rl)
	}
	return out, rows.Err()
}

// setAutoRateLimit writes a recalculated limit only while it is still an
// automatic one: the row was read (or listed) a moment earlier, and the
// administrator may have switched it to manual since. An unconditional upsert
// here overwrote a hand-set ceiling with the computed one (review 2026-12-22,
// RV-M7); ErrNotAutoRateLimit says the row is no longer auto and nothing was
// written.
func (s *Store) setAutoRateLimit(rl RateLimit) error {
	res, err := s.db.Exec(
		`UPDATE rate_limits
		    SET max_messages = ?, window_seconds = ?, auto_multiplier = ?, auto_updated_at = ?
		  WHERE scope = ? AND ref_id = ? AND mode = ?`,
		rl.MaxMessages, rl.WindowSeconds, rl.AutoMultiplier,
		rl.AutoUpdatedAt.UTC().Format(time.RFC3339),
		rl.Scope, rl.RefID, RateLimitModeAuto,
	)
	if err != nil {
		return fmt.Errorf("set auto rate limit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotAutoRateLimit
	}
	return nil
}

func (s *Store) recalcAutoRateLimit(rl RateLimit, retentionDays, l1Max, l1Window int) error {
	if !rl.IsAuto() {
		return fmt.Errorf("not auto mode")
	}
	mult := rl.AutoMultiplier
	if mult <= 0 {
		mult = DefaultAutoMultiplier
	}

	var stats SendStats

	switch rl.Scope {
	case RateLimitScopeDomain:
		d, err := s.GetDomain(rl.RefID)
		if err != nil {
			return err
		}
		stats, err = s.DomainSendStats(d.Name, retentionDays, d.CreatedAt)
		if err != nil {
			return err
		}
	case RateLimitScopeApp:
		a, err := s.GetApplication(rl.RefID)
		if err != nil {
			return err
		}
		stats, err = s.AppSendStats(a.Login, retentionDays, a.CreatedAt)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown scope %q", rl.Scope)
	}

	maxMsgs := computeAutoMaxMessages(stats, mult, l1Max, l1Window)

	rl.MaxMessages = maxMsgs
	rl.WindowSeconds = l1Window
	rl.AutoUpdatedAt = time.Now().UTC()
	if rl.AutoMultiplier <= 0 {
		rl.AutoMultiplier = mult
	}

	return s.setAutoRateLimit(rl)
}

// computeAutoMaxMessages turns an average send rate into a ceiling for one
// level-1 window. AvgPerHour is per hour, the ceiling counts messages per
// windowSeconds, so the rate is scaled to the window before the multiplier is
// applied — otherwise a window other than the default 3600s would silently
// shift the effective allowance by windowSeconds/3600. The result is never
// below 1 for a domain that has sent anything, and never above level 1.
func computeAutoMaxMessages(stats SendStats, multiplier float64, l1Max, windowSeconds int) int {
	if stats.Total == 0 {
		return 0
	}
	if windowSeconds <= 0 {
		windowSeconds = 3600
	}
	perWindow := stats.AvgPerHour * float64(windowSeconds) / 3600
	max := int(math.Ceil(perWindow * multiplier))
	if max < 1 {
		max = 1
	}
	if max > l1Max {
		max = l1Max
	}
	return max
}
