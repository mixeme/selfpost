package logtail

import (
	"testing"
	"time"
)

// The tailer reports on every tick, and the report is what Health's Log tailer
// card reads: a stretch the file could not be read is blind with its reason, a
// reading tick clears it, and before the first tick nothing has started
// (review 2026-12-22, RV-M12).
func TestReadingReportsTheLastTick(t *testing.T) {
	forgetReading()
	t.Cleanup(forgetReading)

	if r := Reading(); r.Started || r.Blind {
		t.Fatalf("before a tick: %+v, want not started", r)
	}

	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	report(at, true, "mail.log is not there")
	r := Reading()
	if !r.Started || !r.Blind || r.Reason != "mail.log is not there" || !r.When.Equal(at) {
		t.Fatalf("a blind tick: %+v", r)
	}

	report(at.Add(time.Second), false, "")
	r = Reading()
	if r.Blind || r.Reason != "" {
		t.Fatalf("a reading tick did not clear the blind stretch: %+v", r)
	}
	if !r.When.Equal(at.Add(time.Second)) {
		t.Fatalf("the report is from %v, want the later tick", r.When)
	}
}
