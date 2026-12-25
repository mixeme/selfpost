package e2e

// testInboundSplitVerdict: one message, two recipients, two domains - the
// owner's per-recipient split of 2026-12-25 («чтобы спам-фильтр работал так,
// как выставлены настройки домена, даже если получателей несколько»). A deny
// entry for the sender refuses the copy of the domain that keeps the filter
// and no other: the copy of a domain switched off goes to its upstream as it
// arrived, and the journal says so one row per recipient (the split is the
// inbound journal milter's - internal/milter/inbound.go; the filter only
// marks, its rspamd.local.lua says no_action).

import (
	"fmt"
	"net"
	"net/smtp"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	splitDomain    = "off.e2e.test"
	splitRecipient = "user@" + splitDomain
	splitSender    = "split@stranger.e2e.test"
)

func testInboundSplitVerdict(t *testing.T, sc *scenario) {
	// The second inbound domain, to the same sink, one recipient - and its
	// spam filter switch off (Inbound > off.e2e.test > Spam filter).
	resp, body, err := sc.panel.postForm("/inbound/domains", url.Values{"name": {splitDomain}})
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^/inbound/domains/(\d+)$`).FindStringSubmatch(resp.Request.URL.Path)
	if m == nil {
		t.Fatalf("add %s: landed on %s:\n%.800s", splitDomain, resp.Request.URL.Path, body)
	}
	base := "/inbound/domains/" + m[1]
	for _, form := range []url.Values{
		{"host": {"10.77.0.11"}, "port": {"25"}, "tls_mode": {"none"}},
		{"recipient_mode": {"list"}, "addresses": {splitRecipient}},
		{"antispam": {"off"}},
	} {
		end := "/upstream"
		switch {
		case form.Get("recipient_mode") != "":
			end = "/recipients"
		case form.Get("antispam") != "":
			end = "/antispam"
		}
		if resp, body, err := sc.panel.postForm(base+end, form); err != nil ||
			resp.StatusCode != 200 || resp.Request.URL.Path != base {
			t.Fatalf("set %s: status %v, landed on %s, %v\n%.800s", end, resp.StatusCode, resp.Request.URL.Path, err, body)
		}
	}

	// The sender is denied for the whole instance (all domains ticked).
	resp, body, err = sc.panel.postForm("/inbound/filter-lists", url.Values{
		"list_type": {"deny"}, "entry_type": {"address"}, "value": {splitSender},
		"all_domains": {"on"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Request.URL.Path != "/inbound/filter-lists" || !strings.Contains(body, "Entry added.") {
		t.Fatalf("deny %s: status %d, landed on %s:\n%.800s", splitSender, resp.StatusCode, resp.Request.URL.Path, body)
	}

	// One message for both domains' recipients.
	token := uniqueToken("inbound-split")
	msg := "From: " + splitSender + "\r\nTo: " + inboundRecipient + ", " + splitRecipient +
		"\r\nSubject: e2e " + token + "\r\nDate: " + time.Now().UTC().Format(time.RFC1123Z) +
		"\r\n\r\nmail for two domains at once\r\n"
	if err := deliverPort25Multi(splitSender, []string{inboundRecipient, splitRecipient}, msg); err != nil {
		t.Fatalf("port 25 did not take the mixed message: %v\n%s", err, mailLogTail(h, "postfix/"))
	}

	// The switched-off domain's copy is at its upstream, and the other copy is
	// not: one message with the token arrives, quietly (a bounce would reach
	// the sender spam forges).
	if _, err := findSinkMessage(h.stageDir, token, 30*time.Second); err != nil {
		t.Fatalf("the switched-off domain's copy never reached its upstream: %v\n%s", err, mailLogTail(h, "postfix/"))
	}
	time.Sleep(5 * time.Second)
	if n := sinkMessagesWith(t, h.stageDir, token); n != 1 {
		t.Fatalf("%d messages at the upstream carry the token, want 1 - the refused copy went there too", n)
	}

	// The journal says it one row per recipient: the refused copy of the
	// filtered domain with the deny list's reply, the delivered one accepted.
	rows := splitLogRows(t, sc, "domain="+splitDomain, token)
	row := splitRowWith(t, rows, token)
	if !strings.Contains(row, "accept") {
		t.Errorf("the switched-off domain's row is not an accept:\n%s", row)
	}
	rows = splitLogRows(t, sc, "domain="+inboundDomain, token)
	row = splitRowWith(t, rows, token)
	if !strings.Contains(row, "reject") || !strings.Contains(row, "Refused by this server&#39;s deny list") &&
		!strings.Contains(row, "Refused by this server's deny list") {
		t.Errorf("the filtered domain's row does not say the deny list refused it:\n%s", row)
	}
}

// deliverPort25Multi is deliverPort25 for several recipients: one message,
// one envelope, every recipient offered before DATA.
func deliverPort25Multi(from string, tos []string, message string) error {
	conn, err := net.DialTimeout("tcp", port25Addr, 10*time.Second)
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, selfpostHostname)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Hello("mx.stranger.e2e.test"); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, to := range tos {
		if err := c.Rcpt(to); err != nil {
			return fmt.Errorf("rcpt %s: %w", to, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(message)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// splitLogRows is the Inbound log rows of one filter, waited for until one
// holds the token (the pattern of port25_features_test.go's logRows).
func splitLogRows(t *testing.T, sc *scenario, filter, token string) []string {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(time.Second) {
		resp, body, err := sc.panel.get("/inbound/log?" + filter)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("GET /inbound/log?%s: status %v, %v\n%.800s", filter, resp.StatusCode, err, body)
		}
		if !strings.Contains(body, token) {
			if time.Now().After(deadline) {
				t.Fatalf("no row of /inbound/log?%s carries %q:\n%.3000s", filter, token, body)
			}
			continue
		}
		var rows []string
		for _, row := range strings.Split(body, "<tr><td")[1:] {
			rows = append(rows, row[:strings.LastIndex(row, "</tr>")])
		}
		return rows
	}
}

// splitRowWith finds the one row that holds the token.
func splitRowWith(t *testing.T, rows []string, token string) string {
	t.Helper()
	for _, row := range rows {
		if strings.Contains(row, token) {
			return row
		}
	}
	t.Fatalf("no row carries %q", token)
	return ""
}
