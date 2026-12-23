package e2e

import (
	"strings"
	"testing"
)

// The a11y pass (2026-12-23, a2447ef) added aria-label after value in the
// copy_field partial; the release e2e run of v2.16.24 (51305384546) failed its
// add_domain gate because the scraper pinned the attribute order. This test
// keeps both shapes matching.
func TestExtractCodeRowMatchesBothAttributeOrders(t *testing.T) {
	valueBefore := `<div class="field"><label class="label">Host / name</label><div class="field has-addons"><div class="control is-expanded"><input class="input" readonly value="sp2026._domainkey.example.org"></div><div class="control"><button type="button" class="button" data-copy>Copy</button></div></div></div>`
	valueAfter := strings.Replace(valueBefore, `readonly value="sp2026._domainkey.example.org">`,
		`readonly value="sp2026._domainkey.example.org" aria-label="Host / name">`, 1)
	for name, body := range map[string]string{"value first": valueBefore, "aria-label after value": valueAfter} {
		if got, ok := extractCodeRow(body, "Host / name"); !ok || got != "sp2026._domainkey.example.org" {
			t.Errorf("%s: got %q (ok=%v), want the host", name, got, ok)
		}
	}
	// The data-secret flag after value, and DKIM's textarea shape.
	secret := strings.Replace(valueAfter, `class="input" readonly`, `class="input" readonly data-secret`, 1)
	secret = strings.Replace(secret, `value="sp2026._domainkey.example.org"`, `value="p@55w0rd"`, 1)
	if got, ok := extractCodeRow(secret, "Host / name"); !ok || got != "p@55w0rd" {
		t.Errorf("data-secret shape: got %q (ok=%v)", got, ok)
	}
	textarea := strings.Replace(valueAfter, `<input class="input" readonly value="sp2026._domainkey.example.org" aria-label="Host / name">`,
		`<textarea class="textarea" rows="3" readonly aria-label="Host / name">v=DKIM1; p=AAA</textarea>`, 1)
	if got, ok := extractCodeRow(textarea, "Host / name"); !ok || got != "v=DKIM1; p=AAA" {
		t.Errorf("textarea shape: got %q (ok=%v)", got, ok)
	}
}
