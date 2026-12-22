package store

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestRateLimitSetGetDelete(t *testing.T) {
	st := openTestStore(t)
	d, err := st.AddDomain("example.com", "selfpost")
	if err != nil {
		t.Fatalf("AddDomain: %v", err)
	}

	if _, ok, err := st.GetRateLimit(RateLimitScopeDomain, d.ID); err != nil || ok {
		t.Fatalf("GetRateLimit on empty: ok=%v err=%v", ok, err)
	}

	want := RateLimit{
		Scope:         RateLimitScopeDomain,
		RefID:         d.ID,
		MaxMessages:   100,
		WindowSeconds: 3600,
	}
	if err := st.SetRateLimit(want); err != nil {
		t.Fatalf("SetRateLimit: %v", err)
	}

	got, ok, err := st.GetRateLimit(RateLimitScopeDomain, d.ID)
	if err != nil || !ok {
		t.Fatalf("GetRateLimit after set: ok=%v err=%v", ok, err)
	}
	if got.MaxMessages != 100 || got.WindowSeconds != 3600 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}

	// Upsert replaces in place (UNIQUE(scope, ref_id)).
	want.MaxMessages = 5
	if err := st.SetRateLimit(want); err != nil {
		t.Fatalf("SetRateLimit upsert: %v", err)
	}
	got, _, _ = st.GetRateLimit(RateLimitScopeDomain, d.ID)
	if got.MaxMessages != 5 || got.WindowSeconds != 3600 {
		t.Fatalf("upsert did not replace: %+v", got)
	}

	if err := st.DeleteRateLimit(RateLimitScopeDomain, d.ID); err != nil {
		t.Fatalf("DeleteRateLimit: %v", err)
	}
	if _, ok, _ := st.GetRateLimit(RateLimitScopeDomain, d.ID); ok {
		t.Fatalf("limit still present after delete")
	}
}

func TestRateLimitByNameAndLogin(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("example.com", "selfpost")
	a, err := st.AddApplication(d.ID, "app1", AddressModeWildcard, nil)
	if err != nil {
		t.Fatalf("AddApplication: %v", err)
	}

	if err := st.SetRateLimit(RateLimit{Scope: RateLimitScopeDomain, RefID: d.ID, MaxMessages: 10, WindowSeconds: 60}); err != nil {
		t.Fatalf("set domain limit: %v", err)
	}
	if err := st.SetRateLimit(RateLimit{Scope: RateLimitScopeApp, RefID: a.ID, MaxMessages: 3, WindowSeconds: 60}); err != nil {
		t.Fatalf("set app limit: %v", err)
	}

	// The milter resolves limits by domain name and by SASL login.
	rl, ok, err := st.RateLimit(RateLimitScopeDomain, "example.com")
	if err != nil || !ok || rl.MaxMessages != 10 {
		t.Fatalf("RateLimit domain: ok=%v err=%v rl=%+v", ok, err, rl)
	}
	rl, ok, err = st.RateLimit(RateLimitScopeApp, "app1")
	if err != nil || !ok || rl.MaxMessages != 3 {
		t.Fatalf("RateLimit app: ok=%v err=%v rl=%+v", ok, err, rl)
	}
	if _, ok, _ := st.RateLimit(RateLimitScopeDomain, "unknown.example"); ok {
		t.Fatalf("RateLimit for unknown domain should be not-ok")
	}
}

func TestCountMessagesDistinctAndWindowed(t *testing.T) {
	st := openTestStore(t)
	// A domain's messages are those of its applications (send_log.domain_id).
	d, _ := st.AddDomain("example.com", "selfpost")
	if _, err := st.AddApplication(d.ID, "app1", AddressModeWildcard, nil); err != nil {
		t.Fatal(err)
	}

	// Two recipients share a queue-id → one message. A second message → two.
	for _, to := range []string{"a@x.net", "b@x.net"} {
		if err := st.InsertQueued(SendLogEntry{QueueID: "Q1", Domain: "example.com", AppLogin: "app1", To: to}); err != nil {
			t.Fatalf("InsertQueued: %v", err)
		}
	}
	if err := st.InsertQueued(SendLogEntry{QueueID: "Q2", Domain: "example.com", AppLogin: "app1", To: "c@x.net"}); err != nil {
		t.Fatalf("InsertQueued: %v", err)
	}
	// A rejected row must not count toward the window.
	if err := st.InsertRejected(SendLogEntry{Domain: "example.com", AppLogin: "app1", From: "s@example.com"}); err != nil {
		t.Fatalf("InsertRejected: %v", err)
	}

	n, err := st.CountMessages(RateLimitScopeDomain, "example.com", time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("CountMessages: %v", err)
	}
	if n != 2 {
		t.Fatalf("distinct-message count = %d, want 2 (two queue-ids, rejected excluded)", n)
	}
	n, _ = st.CountMessages(RateLimitScopeApp, "app1", time.Now().Add(-time.Hour))
	if n != 2 {
		t.Fatalf("app count = %d, want 2", n)
	}

	// Backdate Q1 beyond the window: only Q2 remains inside a 30-minute window.
	old := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if _, err := st.db.Exec(`UPDATE send_log SET created_at = ? WHERE queue_id = 'Q1'`, old); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	n, _ = st.CountMessages(RateLimitScopeDomain, "example.com", time.Now().Add(-30*time.Minute))
	if n != 1 {
		t.Fatalf("windowed count = %d, want 1 (Q1 aged out)", n)
	}
}

func TestDeleteRateLimitsForDomain(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("example.com", "selfpost")
	a, _ := st.AddApplication(d.ID, "app1", AddressModeWildcard, nil)
	other, _ := st.AddDomain("other.example", "selfpost")

	_ = st.SetRateLimit(RateLimit{Scope: RateLimitScopeDomain, RefID: d.ID, MaxMessages: 10, WindowSeconds: 60})
	_ = st.SetRateLimit(RateLimit{Scope: RateLimitScopeApp, RefID: a.ID, MaxMessages: 3, WindowSeconds: 60})
	_ = st.SetRateLimit(RateLimit{Scope: RateLimitScopeDomain, RefID: other.ID, MaxMessages: 1, WindowSeconds: 60})

	if err := st.DeleteRateLimitsForDomain(d.ID); err != nil {
		t.Fatalf("DeleteRateLimitsForDomain: %v", err)
	}
	if _, ok, _ := st.GetRateLimit(RateLimitScopeDomain, d.ID); ok {
		t.Fatalf("domain limit survived")
	}
	if _, ok, _ := st.GetRateLimit(RateLimitScopeApp, a.ID); ok {
		t.Fatalf("application limit survived")
	}
	// The unrelated domain's limit is untouched.
	if _, ok, _ := st.GetRateLimit(RateLimitScopeDomain, other.ID); !ok {
		t.Fatalf("unrelated domain limit was deleted")
	}
}

// Deleting a domain takes its own limit and its applications' in the same
// transaction as the rows, and deleting an application takes its limit: no
// orphan limit is left behind (review 2026-12-22, RV-M6).
func TestDeletingRowsTakesTheirRateLimits(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("example.com", "selfpost")
	a, _ := st.AddApplication(d.ID, "app1", AddressModeWildcard, nil)
	kept, _ := st.AddDomain("other.example", "selfpost")
	keptApp, _ := st.AddApplication(kept.ID, "app2", AddressModeWildcard, nil)
	for _, rl := range []RateLimit{
		{Scope: RateLimitScopeDomain, RefID: d.ID, MaxMessages: 10, WindowSeconds: 60},
		{Scope: RateLimitScopeApp, RefID: a.ID, MaxMessages: 3, WindowSeconds: 60},
		{Scope: RateLimitScopeDomain, RefID: kept.ID, MaxMessages: 1, WindowSeconds: 60},
		{Scope: RateLimitScopeApp, RefID: keptApp.ID, MaxMessages: 1, WindowSeconds: 60},
	} {
		if err := st.SetRateLimit(rl); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := st.DeleteApplication(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetRateLimit(RateLimitScopeApp, a.ID); ok {
		t.Error("the application's limit survived its row")
	}
	if err := st.DeleteDomain(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetRateLimit(RateLimitScopeDomain, d.ID); ok {
		t.Error("the domain's limit survived its row")
	}
	for _, rl := range []RateLimit{
		{Scope: RateLimitScopeDomain, RefID: kept.ID},
		{Scope: RateLimitScopeApp, RefID: keptApp.ID},
	} {
		if _, ok, _ := st.GetRateLimit(rl.Scope, rl.RefID); !ok {
			t.Errorf("another scope's limit %s/%d was deleted", rl.Scope, rl.RefID)
		}
	}
}

func TestRateLimitActive(t *testing.T) {
	inactive := []RateLimit{
		{},
		{Scope: RateLimitScopeDomain}, // no ceiling
		{Scope: RateLimitScopeDomain, MaxMessages: 5}, // no window
		{Scope: RateLimitScopeApp, MaxMessages: 5},    // no window
	}
	for i, rl := range inactive {
		if rl.Active() {
			t.Fatalf("case %d: %+v should be inactive", i, rl)
		}
	}
	active := []RateLimit{
		{Scope: RateLimitScopeDomain, MaxMessages: 5, WindowSeconds: 60},
		{Scope: RateLimitScopeApp, MaxMessages: 5, WindowSeconds: 60},
	}
	for i, rl := range active {
		if !rl.Active() {
			t.Fatalf("case %d: %+v should be active", i, rl)
		}
	}
}

func TestAutoRateLimitRecalc(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("example.com", "selfpost")
	a, _ := st.AddApplication(d.ID, "app1", AddressModeWildcard, nil)

	for i := 0; i < 10; i++ {
		if err := st.InsertQueued(SendLogEntry{
			QueueID: fmt.Sprintf("Q%d", i), Domain: "example.com", AppLogin: "app1", To: "t@x.net",
		}); err != nil {
			t.Fatalf("InsertQueued: %v", err)
		}
	}

	if err := st.SetRateLimit(RateLimit{
		Scope: RateLimitScopeDomain, RefID: d.ID, Mode: RateLimitModeAuto,
		AutoMultiplier: 2.0, WindowSeconds: 3600,
	}); err != nil {
		t.Fatalf("SetRateLimit domain: %v", err)
	}
	if err := st.RecalcAutoRateLimit(RateLimitScopeDomain, d.ID, 90, 100, 3600); err != nil {
		t.Fatalf("RecalcAutoRateLimit domain: %v", err)
	}
	rl, ok, err := st.GetRateLimit(RateLimitScopeDomain, d.ID)
	if err != nil || !ok {
		t.Fatalf("GetRateLimit: ok=%v err=%v", ok, err)
	}
	if !rl.Active() || rl.MaxMessages > 100 {
		t.Fatalf("domain auto limit = %+v", rl)
	}
	if rl.WindowSeconds != 3600 {
		t.Fatalf("window = %d, want 3600", rl.WindowSeconds)
	}

	// Domain limit at ceiling; app auto is capped at L1 independently.
	_ = st.SetRateLimit(RateLimit{
		Scope: RateLimitScopeDomain, RefID: d.ID, Mode: RateLimitModeManual,
		MaxMessages: 100, WindowSeconds: 3600,
	})
	if err := st.SetRateLimit(RateLimit{
		Scope: RateLimitScopeApp, RefID: a.ID, Mode: RateLimitModeAuto,
		AutoMultiplier: 2.0,
	}); err != nil {
		t.Fatalf("SetRateLimit app: %v", err)
	}
	if err := st.RecalcAutoRateLimit(RateLimitScopeApp, a.ID, 90, 100, 3600); err != nil {
		t.Fatalf("RecalcAutoRateLimit app: %v", err)
	}
	appRL, ok, _ := st.GetRateLimit(RateLimitScopeApp, a.ID)
	if !ok || !appRL.Active() || appRL.MaxMessages > 100 {
		t.Fatalf("app auto at L1 cap should still be active: %+v", appRL)
	}

	_ = st.SetRateLimit(RateLimit{
		Scope: RateLimitScopeDomain, RefID: d.ID, Mode: RateLimitModeManual,
		MaxMessages: 40, WindowSeconds: 3600,
	})
	if err := st.RecalcAutoRateLimit(RateLimitScopeApp, a.ID, 90, 100, 3600); err != nil {
		t.Fatalf("RecalcAutoRateLimit app: %v", err)
	}
	appRL, ok, _ = st.GetRateLimit(RateLimitScopeApp, a.ID)
	if !ok || !appRL.Active() {
		t.Fatalf("app auto should remain active with domain at 40: %+v", appRL)
	}

	// Milter reads the stored ceiling via RateLimit(name/login).
	milterRL, ok, err := st.RateLimit(RateLimitScopeDomain, "example.com")
	if err != nil || !ok || milterRL.MaxMessages != 40 {
		t.Fatalf("milter domain limit = %+v ok=%v err=%v", milterRL, ok, err)
	}
}

func TestAutoRateLimitZeroTrafficInactive(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("quiet.com", "selfpost")
	if err := st.SetRateLimit(RateLimit{
		Scope: RateLimitScopeDomain, RefID: d.ID, Mode: RateLimitModeAuto,
		AutoMultiplier: 2.5,
	}); err != nil {
		t.Fatalf("SetRateLimit: %v", err)
	}
	if err := st.RecalcAutoRateLimit(RateLimitScopeDomain, d.ID, 90, 100, 3600); err != nil {
		t.Fatalf("RecalcAutoRateLimit: %v", err)
	}
	rl, ok, _ := st.GetRateLimit(RateLimitScopeDomain, d.ID)
	if ok && rl.Active() {
		t.Fatalf("zero traffic auto should be inactive: %+v", rl)
	}
}

// The auto ceiling counts messages per level-1 window, so the per-hour average
// must be scaled to that window: half an hour of traffic, not a full hour's.
func TestComputeAutoMaxMessagesScalesToWindow(t *testing.T) {
	stats := SendStats{Total: 100, AvgPerHour: 10}
	cases := []struct {
		name          string
		windowSeconds int
		want          int
	}{
		{"one hour", 3600, 20},
		{"half an hour", 1800, 10},
		{"two hours", 7200, 40},
		{"unset falls back to an hour", 0, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeAutoMaxMessages(stats, 2.0, 1000, tc.windowSeconds)
			if got != tc.want {
				t.Fatalf("max = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestComputeAutoMaxMessagesBounds(t *testing.T) {
	if got := computeAutoMaxMessages(SendStats{}, 2.0, 1000, 3600); got != 0 {
		t.Fatalf("no traffic: max = %d, want 0 (inactive)", got)
	}
	// A trickle still has to leave room for one message.
	if got := computeAutoMaxMessages(SendStats{Total: 1, AvgPerHour: 0.001}, 1.0, 1000, 3600); got != 1 {
		t.Fatalf("trickle: max = %d, want 1", got)
	}
	if got := computeAutoMaxMessages(SendStats{Total: 100, AvgPerHour: 500}, 2.0, 100, 3600); got != 100 {
		t.Fatalf("capped: max = %d, want the level-1 ceiling 100", got)
	}
}

// A recalc of a row that is no longer automatic writes nothing: the
// administrator may switch to manual while it is computed (RV-M7).
func TestRecalcDoesNotOverwriteAHandSetLimit(t *testing.T) {
	st := openTestStore(t)
	d, _ := st.AddDomain("example.com", "selfpost")
	for i := 0; i < 10; i++ {
		if err := st.InsertQueued(SendLogEntry{QueueID: fmt.Sprintf("Q%d", i), Domain: "example.com", AppLogin: "app1", To: "t@x.net"}); err != nil {
			t.Fatal(err)
		}
	}
	// The row the recalculation read is auto; the stored one is now manual.
	handSet := RateLimit{Scope: RateLimitScopeDomain, RefID: d.ID, Mode: RateLimitModeManual, MaxMessages: 7, WindowSeconds: 600}
	if err := st.SetRateLimit(handSet); err != nil {
		t.Fatal(err)
	}
	if err := st.RecalcAutoRateLimit(RateLimitScopeDomain, d.ID, 90, 100, 3600); !errors.Is(err, ErrNotAutoRateLimit) {
		t.Fatalf("recalc of a manual limit = %v, want ErrNotAutoRateLimit", err)
	}
	rl, ok, _ := st.GetRateLimit(RateLimitScopeDomain, d.ID)
	if !ok || rl.Mode != RateLimitModeManual || rl.MaxMessages != 7 || rl.WindowSeconds != 600 {
		t.Fatalf("the hand-set limit became %+v", rl)
	}
}
