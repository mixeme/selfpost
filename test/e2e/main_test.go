// Package e2e is the hermetic container e2e gate: it drives the shipped
// deploy/docker-compose.yml (plus a test-only override) exactly as an
// administrator and their applications would, so the class of failure unit
// tests cannot see — broken container wiring — has one place to be caught
// before an image is published.
//
// It is a separate module on purpose (see ../../docs/development.md):
// `go test ./...` in the main module never pulls this in, and its test-only
// dependencies (DKIM verification) never enter the shipped binaries' build
// graph.
package e2e

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var statusCellPattern = regexp.MustCompile(`<span class="tag[^"]*">(queued|sent|deferred|bounced|rejected)</span>`)

// h is the single shared stand for the whole ordered scenario in TestE2E.
// TestHostnameGate does not use it — it spins its own disposable container.
var h *stack

// TestMain brings the stand up once for the whole run and takes it down once,
// whatever happened in between (review 2026-12-22, RV-M23). Every step that
// fails goes through one exit path, so the teardown below is never skipped by
// an os.Exit just above it: the stand stays up after a failed build or a
// failed `up` otherwise, and the next run fails obscurely against a half-up
// stack of the same compose project.
func TestMain(m *testing.M) {
	code := run(m)
	os.Exit(code)
}

// run is TestMain's body with a single return, so the deferred teardown runs
// on every path - an early failure included.
func run(m *testing.M) int {
	s, err := newStack()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: build stack:", err)
		return 1
	}
	h = s

	// From here a stand may exist: the teardown runs even when the step after
	// the last successful one fails.
	up := false
	var code int
	defer func() {
		if !up {
			// A stand that never came up may still have left containers
			// (compose up creates them in order): down is idempotent and safe
			// to call, and reclaimData needs a running selfpost.
			s.down()
			return
		}
		if code != 0 {
			for _, svc := range []string{"selfpost", "coredns", "sink"} {
				fmt.Fprintf(os.Stderr, "\n==== logs: %s ====\n%s\n", svc, s.logs(svc))
			}
		}
		// Panel/postfix-owned files under the /data bind mount outlive the
		// container; reclaim ownership while selfpost is still up so a later
		// prepareStage RemoveAll (or a local re-run) is not stuck on EACCES.
		s.reclaimData()
		s.down()
	}()

	if err := prepareStage(s); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: prepare stage:", err)
		return 1
	}
	if err := s.build(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: build:", err)
		return 1
	}
	if err := s.up(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: up:", err)
		return 1
	}
	up = true
	code = m.Run()
	return code
}

// The one administrator of the run.
const (
	adminUser     = "e2eadmin"
	adminPassword = "correct-horse-battery-staple"
)

// scenario carries state forward between the ordered subtests of TestE2E:
// each later step needs something an earlier one produced (the domain id, the
// DKIM record, the application credentials, an observed client IP).
type scenario struct {
	panel *panelClient

	domainID        string
	dkimName        string
	dkimValue       string
	dkimZoneRelName string // dkimName without the trailing ".e2e.test."
	appLogin        string
	appPassword     string
	l2AppLogin      string
	l2AppPassword   string
	clientIP        string
	zoneRecords     []txtRecord
	// deliveryPage is the panel page of the first delivered message.
	deliveryPage string
}

func TestE2E(t *testing.T) {
	sc := &scenario{}

	// Ordered scenario, in three phases. Phase one sets the scenario state up
	// (sc.panel, the domain, the application): a failure there leaves the rest
	// without what they read, so the later phase-one steps are skipped with
	// the failure named. Phases two and three change the installation — a
	// restore, then the port-25 features, then another time zone — and must
	// run in order; a failure inside a phase still lets the rest of that
	// phase run, and the next phase starts only from its predecessor's green
	// (review 2026-12-22, the low findings, "Tests": the ordered run hid every
	// check after the first failure).
	//
	// needsState marks a step that reads sc: it runs unless an earlier step
	// failed and left that state incomplete. The steps that read nothing of
	// the scenario (the startup checks, the image stamp, the certificate
	// arrivals) run regardless — they are what tells a failing release why
	// the stand itself is broken, which is the information the ordered run
	// hid behind its first failure (review 2026-12-22, the low findings,
	// "Tests").
	failed := func() bool { return t.Failed() }
	run := func(needsState bool, name string, fn func(*testing.T)) {
		if needsState && failed() {
			t.Skip("an earlier step's failure left the scenario state incomplete")
		}
		t.Run(name, fn)
	}

	run(false, "startup_processes_running", func(t *testing.T) {
		if err := checkSupervisorProcesses(h); err != nil {
			t.Fatal(err)
		}
		if err := checkDKIMTree(h); err != nil {
			t.Fatal(err)
		}
		if err := checkPostfixHardening(h); err != nil {
			t.Fatal(err)
		}
		if err := checkPidsLimit(h); err != nil {
			t.Fatal(err)
		}
		if err := checkInboundRelayOff(h); err != nil {
			t.Fatal(err)
		}
		if err := checkCitedPackageVersions(h); err != nil {
			t.Fatal(err)
		}
		if err := checkPort25ConfigCombinations(h); err != nil {
			t.Fatal(err)
		}
		if err := checkLogrotateConfigMode(h); err != nil {
			t.Fatal(err)
		}
		if err := checkLogrotateRotation(h); err != nil {
			t.Fatal(err)
		}
		if err := waitForPanelReady(); err != nil {
			t.Fatal(err)
		}
	})

	// The image is pushed as the release, so it must say it is the release:
	// the footer, -version and the backup/restore version check all read this
	// stamp. Release images were once stamped "e2e" because this stand rebuilt
	// them with its own VERSION (audit 2026-10-12, H1).
	run(false, "image_stamped_with_version", func(t *testing.T) {
		want := expectedVersion()
		for _, bin := range []string{"panel", "selfpost-backup"} {
			out, err := h.execIn("selfpost", bin, "-version")
			if err != nil {
				t.Fatalf("%s -version: %v", bin, err)
			}
			if got := strings.TrimSpace(out); got != want {
				t.Fatalf("%s -version = %q, want %q", bin, got, want)
			}
		}
	})

	run(false, "renewed_certificate_picked_up", func(t *testing.T) {
		if err := checkCertRenewalPickedUp(h); err != nil {
			t.Fatal(err)
		}
	})

	run(false, "certificate_arriving_after_start_picked_up", func(t *testing.T) {
		if err := checkCertArrivingAfterStart(h); err != nil {
			t.Fatal(err)
		}
	})

	run(true, "setup_and_login", func(t *testing.T) {
		token, err := readSetupToken(h)
		if err != nil {
			t.Fatalf("read setup token: %v", err)
		}
		p, err := newPanelClient()
		if err != nil {
			t.Fatal(err)
		}
		if err := p.setup(token, adminUser, adminPassword); err != nil {
			t.Fatalf("setup: %v", err)
		}
		if err := p.login(adminUser, adminPassword); err != nil {
			t.Fatalf("login: %v", err)
		}
		sc.panel = p
	})

	run(true, "health_shows_what_is_served", func(t *testing.T) {
		testHealthShowsWhatIsServed(t, sc)
	})
	run(true, "form_post_with_the_browsers_origin", func(t *testing.T) {
		testFormPostWithTheBrowsersOrigin(t, sc)
	})

	run(true, "inbound_ui_absent_when_disabled", func(t *testing.T) {
		resp, body, err := sc.panel.get("/overview")
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if strings.Contains(body, `href="/inbound/domains"`) {
			t.Fatal("status page shows Inbound nav while INBOUND_RELAY_ENABLE is off")
		}
		resp, _, err = sc.panel.get("/inbound/domains")
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 404 {
			t.Fatalf("GET /inbound/domains = %d, want 404 with inbound relay off", resp.StatusCode)
		}
	})

	// The panel runs postqueue as its own user. That works only while the queue's
	// public/ directory belongs to Postfix's setgid group, which the entrypoint
	// has to restore after its recursive chown of the queue tree.
	run(true, "queue_readable_by_the_panel", func(t *testing.T) {
		resp, body, err := sc.panel.get("/outbound/queue")
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("GET /outbound/queue = %d", resp.StatusCode)
		}
		if strings.Contains(body, "Could not read the mail queue") {
			t.Fatal("the panel could not run postqueue -j (queue directory permissions)")
		}
		if !strings.Contains(body, "Nothing is waiting. Every message has reached its receiving server.") {
			t.Fatalf("the queue page does not say the queue is empty:\n%s", body)
		}
	})

	run(true, "add_domain_and_publish_dkim", func(t *testing.T) {
		id, err := sc.panel.addDomain(senderDomain)
		if err != nil {
			t.Fatalf("add domain: %v", err)
		}
		sc.domainID = id

		name, value, err := sc.panel.dkimRecord(id)
		if err != nil {
			t.Fatalf("read dkim record: %v", err)
		}
		sc.dkimName, sc.dkimValue = name, value

		relName, ok := trimZoneSuffix(name)
		if !ok {
			t.Fatalf("dkim record name %q is not under e2e.test", name)
		}
		sc.dkimZoneRelName = relName

		records, err := publishTXT(h.stageDir, sc.zoneRecords, txtRecord{name: relName, value: value})
		if err != nil {
			t.Fatalf("publish dkim record to fake zone: %v", err)
		}
		sc.zoneRecords = records
	})

	run(true, "add_application", func(t *testing.T) {
		login, password, err := sc.panel.addApplication(sc.domainID, "app1", "wildcard", "")
		if err != nil {
			t.Fatalf("add application: %v", err)
		}
		if err := waitForSenderMap(login, password, "alerts@"+senderDomain); err != nil {
			t.Fatal(err)
		}
		sc.appLogin, sc.appPassword = login, password
	})

	run(true, "send_verify_dkim_and_status", func(t *testing.T) {
		token := uniqueToken("positive")
		res := attemptSend(sendAttempt{
			authLogin: sc.appLogin, authPassword: sc.appPassword,
			from: "alerts@" + senderDomain, to: recipient,
			subject: "e2e " + token, body: "hello from selfpost e2e",
		})
		if !res.ok() {
			t.Fatalf("positive-path send failed: dial=%v auth=%v mail=%v rcpt=%v data=%v",
				res.dialErr, res.authErr, res.mailErr, res.rcptErr, res.dataErr)
		}

		file, raw, err := findSinkFile(h.stageDir, token, 30*time.Second)
		if err != nil {
			t.Fatalf("message never reached the sink: %v", err)
		}
		if err := verifyDKIM(raw, senderDomain); err != nil {
			t.Fatalf("DKIM did not verify against the record the panel published: %v", err)
		}
		if err := checkPanelSignature(h, file, raw, senderDomain); err != nil {
			t.Fatalf("the panel's signer: %v\n%s", err, raw)
		}
		if err := checkReceivedHidden(raw); err != nil {
			t.Fatalf("port 465 should hide the application's session: %v", err)
		}

		if err := waitFor("send-log row to reach status=sent", 30*time.Second, 500*time.Millisecond, func() (bool, error) {
			rows, err := sc.panel.sendLogRows(senderDomain, "")
			if err != nil {
				return false, err
			}
			if containsCell(rows, "sent") {
				return true, nil
			}
			return false, fmt.Errorf("send log not yet at status=sent (still %s)", firstStatusCell(rows))
		}); err != nil {
			t.Fatal(err)
		}

		// The only row so far; its page is looked at again once the log has
		// been rotated (delivery_log_survives_rotation).
		page, err := firstDeliveryPage(sc)
		if err != nil {
			t.Fatal(err)
		}
		sc.deliveryPage = page
	})

	run(true, "signature_over_awkward_headers", func(t *testing.T) {
		testSignatureOverAwkwardHeaders(t, sc)
	})
	run(true, "notifications_set_up", func(t *testing.T) {
		testNotificationsSetUp(t, sc)
	})
	run(true, "negative_level2_ratelimit_via_panel", func(t *testing.T) {
		testLevel2RateLimit(t, sc)
	})
	run(true, "rate_limit_refusal_is_notified", func(t *testing.T) {
		testRateLimitRefusalIsNotified(t, sc)
	})
	run(true, "domain_limit_not_reserved_by_a_stranger", func(t *testing.T) {
		testDomainLimitNotReservedByAStranger(t, sc)
	})
	run(true, "negative_sender_login_mismatch", func(t *testing.T) {
		testSenderLoginMismatch(t, sc)
	})
	run(true, "negative_no_auth_rejected", func(t *testing.T) {
		testNoAuthRejected(t, sc)
	})
	run(true, "negative_foreign_relay_rejected", func(t *testing.T) {
		testForeignRelayRejected(t, sc)
	})
	run(true, "sender_check_holds_the_from_line", func(t *testing.T) {
		testSenderCheck(t, sc)
	})
	run(true, "sender_check_holds_the_sender_line", func(t *testing.T) {
		testSenderLine(t, sc)
	})
	run(true, "passed_from_lines_signed_for_their_domain_only", func(t *testing.T) {
		testSignedForItsDomainOnly(t, sc)
	})
	run(true, "refusals_show_postfixs_line", func(t *testing.T) {
		testRefusalsShowPostfixsLine(t, sc)
	})
	run(true, "refusal_recovered_from_the_log", func(t *testing.T) {
		testRefusalRecoveredFromTheLog(t, sc)
	})
	run(true, "login_in_other_capitals_does_not_authenticate", func(t *testing.T) {
		testLoginCaseMatters(t, sc)
	})
	run(true, "panel_down_defers_mail", func(t *testing.T) {
		testPanelDownDefersMail(t, sc)
	})
	run(true, "panel_hung_mid_message_is_counted", func(t *testing.T) {
		testPanelHungMidMessage(t, sc)
	})
	run(true, "session_survives_restart", func(t *testing.T) {
		testSessionSurvivesRestart(t, sc)
	})
	run(true, "sasldb_changed_by_rename", func(t *testing.T) {
		testSASLDBChangedByRename(t, sc)
	})
	run(true, "supervision_stops_postfix_and_gives_up", func(t *testing.T) {
		testSupervision(t, sc)
	})
	run(true, "negative_level1_ratelimit", func(t *testing.T) {
		testLevel1RateLimit(t, sc)
	})
	// Rotates mail.log, so it comes after the steps that read what they need
	// from the current file.
	run(true, "delivery_log_survives_rotation", func(t *testing.T) {
		testDeliveryLogSurvivesRotation(t, sc)
	})

	// From here on the installation is no longer the one the run started: it
	// is restored from its own backup, then switched to accept mail on port 25.
	run(true, "recipients_as_postfix_logs_them", func(t *testing.T) {
		testRecipientsAsPostfixLogsThem(t, sc)
	})
	run(true, "address_literal_is_not_local", func(t *testing.T) {
		testAddressLiteralIsNotLocal(t, sc)
	})
	run(true, "expired_message_is_closed", func(t *testing.T) {
		testExpiredMessageIsClosed(t, sc)
	})
	run(true, "test_message_reaches_the_sink", func(t *testing.T) {
		testTestMessage(t, sc)
	})
	run(true, "full_backup_restore", func(t *testing.T) {
		testFullBackupRestore(t, sc)
	})
	run(true, "certbot_layout_followed", func(t *testing.T) {
		testCertbotLayout(t, sc)
	})
	run(true, "enable_port25_features", func(t *testing.T) {
		testEnablePort25Features(t, sc)
	})
	run(true, "dmarc_report_reaches_the_panel", func(t *testing.T) {
		testDMARCReportReachesThePanel(t, sc)
	})
	run(true, "dmarc_junk_is_dropped", func(t *testing.T) {
		testDMARCJunkIsDropped(t, sc)
	})
	run(true, "inbound_relay_delivers_and_refuses", func(t *testing.T) {
		testInboundRelay(t, sc)
	})
	run(true, "inbound_split_verdict_per_recipient", func(t *testing.T) {
		testInboundSplitVerdict(t, sc)
	})
	run(true, "inbound_bare_newline_is_one_message", func(t *testing.T) {
		testInboundBareNewline(t, sc)
	})
	run(true, "inbound_upstream_verified_tls", func(t *testing.T) {
		testVerifiedUpstreamTLS(t, sc)
	})
	// After every step that uses adminPassword: the reset sets another.
	run(true, "password_reset_by_e_mail", func(t *testing.T) {
		testPasswordReset(t, sc)
	})
	// Last: it recreates the container in another zone.
	run(true, "time_zone_is_the_containers", func(t *testing.T) {
		testTimeZone(t, sc)
	})
}

// trimZoneSuffix strips the "e2e.test" suffix a fully-qualified DKIM record
// name carries, returning the name relative to the zone db.zone's $ORIGIN
// expects (see dns_zone.go).
func trimZoneSuffix(fqdn string) (string, bool) {
	const suffix = ".e2e.test"
	if len(fqdn) > len(suffix) && fqdn[len(fqdn)-len(suffix):] == suffix {
		return fqdn[:len(fqdn)-len(suffix)], true
	}
	return "", false
}

var tokenCounter int

// uniqueToken returns a short, human-readable, monotonically distinct marker
// safe to embed in a Subject header and grep for in the sink's dump
// directory.
func uniqueToken(label string) string {
	tokenCounter++
	return fmt.Sprintf("%s-%d-%d", label, time.Now().UnixNano(), tokenCounter)
}

func containsCell(html, needle string) bool {
	return strings.Contains(html, `<span class="tag`) && strings.Contains(html, `">`+needle+`</span>`)
}

func firstStatusCell(html string) string {
	m := statusCellPattern.FindStringSubmatch(html)
	if m == nil {
		return "(no rows yet)"
	}
	return m[1]
}
