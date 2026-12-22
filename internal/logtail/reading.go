package logtail

import (
	"sync"
	"time"
)

// The tailer's own reading of itself, for Health (review 2026-12-22, RV-M12):
// delivery_log_days counts the stretches that are over, and logtail_state
// records where the reading stopped, but neither says whether the tailer is
// reading now - a log with no new lines and a dead tailer look the same in
// both. The follower reports here on every tick, and the panel's Health card
// asks (Reading).
//
// One follower per process, so this is a package-level pair of values under
// a lock rather than something threaded through follow: the panel runs one
// tailer (cmd/panel's role list), and a test's run replaces the report.

var live struct {
	mu     sync.Mutex
	at     time.Time // the last tick that read the file, zero before the first
	blind  bool      // that tick could not read it
	reason string    // why, for the card when it is long
}

// ReadingState is what the tailer last did, as Health shows it: When the
// last tick ran, and whether that tick could read mail.log. Started is false
// before the first tick, which a card says as "not started" rather than as a
// fault.
type ReadingState struct {
	Started bool
	When    time.Time
	Blind   bool
	Reason  string
}

// Reading returns the tailer's last report. It is what the panel's Health
// card reads; process-local, so a run of the panel always has it.
func Reading() ReadingState {
	live.mu.Lock()
	defer live.mu.Unlock()
	return ReadingState{Started: !live.at.IsZero(), When: live.at, Blind: live.blind, Reason: live.reason}
}

// report records a tick's outcome: read, or not read with the reason the
// follower had.
func report(at time.Time, blind bool, reason string) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.at, live.blind, live.reason = at, blind, reason
}

// forgetReading clears the report, for a test that must start from nothing.
func forgetReading() {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.at, live.blind, live.reason = time.Time{}, false, ""
}
