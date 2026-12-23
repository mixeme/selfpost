// The two anvil limits that come with level 1 — smtpd_client_recipient_rate_limit
// and smtpd_client_auth_rate_limit — are off by default in Postfix (0), and the
// review of 2026-12-22 found neither set: a client could spray recipients or
// AUTH attempts and nothing counted them (the low findings, "The mail path").
// postfix-config.sh sets both; this keeps them set, and keeps the recipient
// ceiling from overflowing the int postconf takes.
package build

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// postfixConfig is the script's text, read once.
func postfixConfig(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("postfix-config.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Both limits are set, on every start, and documented where they are set.
func TestAnvilRecipientAndAuthLimitsAreSet(t *testing.T) {
	text := postfixConfig(t)
	for _, param := range []string{"smtpd_client_recipient_rate_limit", "smtpd_client_auth_rate_limit"} {
		// A postconf -e line: `"name=${something}"` or `"name=value"`.
		re := regexp.MustCompile(`"` + param + `=[^"]*"`)
		if !re.MatchString(text) {
			t.Errorf("postfix-config.sh never sets %s; Postfix leaves it at 0 (off)", param)
		}
	}
	// The window they count in is the level-1 one: anvil_rate_time_unit.
	if !strings.Contains(text, `"anvil_rate_time_unit=${RATE_WINDOW}s"`) {
		t.Error("anvil_rate_time_unit is not set to the level-1 window")
	}
}

// The recipient ceiling is RATE_MSGS times the recipients one message may
// address, and RATE_MSGS may be a full Postfix int: the product is capped
// rather than wrapped.
func TestRecipientCeilingIsCappedBeforeItWraps(t *testing.T) {
	text := postfixConfig(t)
	if !strings.Contains(text, "RATE_RCPTS=$((RATE_MSGS * 1000))") {
		t.Fatal("the recipient ceiling is not derived from RATE_MSGS and the 1000-recipient message limit")
	}
	cap := regexp.MustCompile(`if \[ "\$RATE_RCPTS" -gt 2147483647 \]; then`)
	if !cap.MatchString(text) {
		t.Fatal("the recipient ceiling is not capped at the largest int, so a large RATE_MSGS would wrap it")
	}
	if !strings.Contains(text, `"smtpd_client_recipient_rate_limit=${RATE_RCPTS}"`) {
		t.Fatal("smtpd_client_recipient_rate_limit is not set from the capped value")
	}
}

// The AUTH ceiling is ten times the message limit, capped the same way: a
// client that submits one message per connection authenticates once per
// message, so an AUTH ceiling at the message limit refused a working sender's
// AUTH before its MAIL — measured by the e2e run of v2.16.25, whose level-1
// step failed at "450 4.7.1 Error: too many AUTH commands" on attempt 50 of 60
// (RATE_MSGS = 50).
func TestAuthCeilingIsAboveTheMessageLimit(t *testing.T) {
	text := postfixConfig(t)
	if !strings.Contains(text, "RATE_AUTHS=$((RATE_MSGS * 10))") {
		t.Fatal("the AUTH ceiling is not ten times the message limit")
	}
	cap := regexp.MustCompile(`if \[ "\$RATE_AUTHS" -gt 2147483647 \]; then`)
	if !cap.MatchString(text) {
		t.Fatal("the AUTH ceiling is not capped at the largest int")
	}
	if strings.Contains(text, `"smtpd_client_auth_rate_limit=${RATE_MSGS}"`) {
		t.Fatal("the AUTH ceiling is at the message limit: a working sender's AUTH is refused before its MAIL")
	}
	if !strings.Contains(text, `"smtpd_client_auth_rate_limit=${RATE_AUTHS}"`) {
		t.Fatal("smtpd_client_auth_rate_limit is not set from the capped value")
	}
}

// The comments name the Postfix version and the functions behind the behaviour,
// as the evidence rule asks: a reader must be able to check the claim.
func TestAnvilLimitsCitePostfixSources(t *testing.T) {
	text := postfixConfig(t)
	for _, want := range []string{"Postfix\n# 3.10.13, src/smtpd/smtpd.c:775", ":2150"} {
		if !strings.Contains(text, want) {
			t.Errorf("the comment beside the limits does not cite %q", want)
		}
	}
}
