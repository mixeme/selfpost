package view

import (
	"strings"
	"testing"
)

// ---- One inbound domain

func TestInDomainShowsTheMockupsBoxes(t *testing.T) {
	out := renderSignedIn(t, "in-domain", inDomainFixture())
	pageHas(t, "Inbound domain", out,
		`<h1 class="title is-3">lists.example.org</h1>`, `<b>OK</b>`, `<span>MX POINTS HERE</span>`,
		`Accepted on port 25, handed to <span class="sp-mono">mx.internal:25</span> over required TLS · 4 recipients`,
		`action="/inbound/domains/1/dns-recheck"`, `Re-check DNS`,
		`<h2>MX record</h2>`, `<span class="tag is-success is-light">published</span>`, `<span class="tag is-light">backup MX</span>`, `value="20 mail.example.org."`,
		`<h2>Upstream</h2>`, `action="/inbound/domains/1/upstream"`, `name="host" value="mx.internal"`, `name="port" inputmode="numeric" value="25"`,
		`name="tls_mode"`, `<option value="encrypt" selected>Required</option>`,
		`<h2>Valid recipients</h2>`, `action="/inbound/domains/1/recipients"`, `name="recipient_mode" data-list-mode="list"`,
		`<option value="list" selected>Listed addresses only</option>`, `name="addresses"`,
		"announce@lists.example.org\ndev@lists.example.org\nowner@lists.example.org\nsecurity@lists.example.org",
		`<h2>Spam filter</h2>`, `href="#filter"`, `href="/inbound/domains/1/delete"`, `Delete domain`,
		`Checked 1 min ago`, `<a href="/inbound/log?domain=lists.example.org"><i class="ti ti-list-details"></i>Log for this domain</a>`,
	)
	// What has no source in this build is not drawn.
	pageLacks(t, "Inbound domain", out, `rspamd`, `quarantine`, `Quarantine`, `/inbound/quarantine`, `Allow and deny`)
}

// The Spam filter box carries the domain's own switch and nothing else: the
// sentence says what happens to the domain's mail, the switch row is the
// form's only control (a click posts the target state), and the help keeps
// the engine and the down behaviour the server's. While the instance has no
// filter there is nothing to switch, and the box says so - the global role
// is told the variable that turns it on.
func TestInDomainSpamFilterBoxInTheFourCases(t *testing.T) {
	domain := func(m Meta, serverOn, domainOn bool) string {
		p := NewInDomain(m, InDomainInput{ID: 1, Name: "lists.example.org", DNSStatus: "ok", Host: "mx.internal", Port: 25,
			TLSMode: "may", RecipientMode: "any"}).
			WithMX("mail.example.org", DNSCheck{Status: "ok"}).WithFilter(serverOn, domainOn)
		return renderSignedIn(t, "in-domain", p)
	}
	ops := Meta{User: "ops", HasInbound: true}

	out := domain(admin(), true, true)
	pageHas(t, "switch on, global", out, `<span class="tag is-success is-light">on</span>`,
		`This domain&#39;s mail is screened by the server&#39;s spam filter before it goes on to the upstream.`,
		`action="/inbound/domains/1/antispam"`,
		`<label class="label" for="antispam">Spam filter for this domain</label>`,
		`class="sp-switch" name="antispam" value="off" aria-pressed="true"`,
		`<span class="sp-switch-text">On</span>`,
		`Off passes this domain&#39;s mail to the upstream unfiltered.`,
		`its engine and its down behaviour are shown on <a href="/inbound/domains">Inbound domains</a>.`)
	pageLacks(t, "switch on, global", out, `Save spam filter`, `sp-mono">inet:`, `<dl class="sp-facts">`)

	out = domain(admin(), true, false)
	pageHas(t, "switch off, global", out, `<span class="tag is-light">off</span>`,
		`This domain&#39;s mail goes to the upstream unfiltered.`,
		`class="sp-switch" name="antispam" value="on" aria-pressed="false"`,
		`<span class="sp-switch-text">Off</span>`)

	out = domain(admin(), false, true)
	pageHas(t, "no server filter, global", out, `<span class="tag is-light">off</span>`,
		`This domain&#39;s mail goes to the upstream unfiltered.`,
		`Turning the filter on is a server setting (<code>INBOUND_ANTISPAM_MILTER</code>).`)
	pageLacks(t, "no server filter, global", out, `name="antispam"`, `sp-switch`)

	out = domain(ops, false, true)
	pageHas(t, "no server filter, domain role", out,
		`Turning the filter on is a server setting, set by the server&#39;s administrator.`)
	pageLacks(t, "no server filter, domain role", out, `INBOUND_ANTISPAM_MILTER`)
}

// The role tag sits beside the green published tag only when an MX points here:
// neutral tag is-light, the value field keeps this server's own preference.
func TestInDomainMXRoleTag(t *testing.T) {
	page := func(c DNSCheck) string {
		return renderSignedIn(t, "in-domain", NewInDomain(admin(), InDomainInput{ID: 1, Name: "lists.example.org", DNSStatus: c.Status, Host: "mx.internal", Port: 25, TLSMode: "encrypt", RecipientMode: "list", RecipientCount: 4}).
			WithMX("mail.example.org", c).WithFilter(true, true))
	}

	back := page(DNSCheck{Status: "ok", MXRole: "backup", MXSelfPref: 20, MXMinPref: 10, MXPrimary: "10 mx1.example.org.", Found: []string{"10 mx1.example.org.", "20 mail.example.org."}})
	pageHas(t, "backup role", back,
		`<span class="tag is-success is-light">published</span><span class="tag is-light">backup MX</span>`,
		`MX priority 20 · primary 10`, `value="20 mail.example.org."`, `Primary in DNS is`, `10 mx1.example.org.</code>`)
	pageLacks(t, "backup role", back, `is-primary is-light">backup MX`, `value="10 mail.example.org."`)

	prim := page(DNSCheck{Status: "ok", MXRole: "primary", MXSelfPref: 10, MXMinPref: 10, MXPrimary: "10 mail.example.org."})
	pageHas(t, "primary role", prim,
		`<span class="tag is-light">primary MX</span>`,
		`<small>MX priority 10</small>`, `value="10 mail.example.org."`, `The lowest MX preference in DNS — senders deliver to this server first.`)

	for _, c := range []DNSCheck{
		{Status: "error", MXRole: "backup", MXSelfPref: 20, MXMinPref: 10, Found: []string{"10 mx1.example.org."}},
		{Status: "unknown"},
		{Status: "ok"}, // defensive: an ok result without a computed role still has no tag
	} {
		out := page(c)
		pageLacks(t, "no role without a published MX", out, `>primary MX</span>`, `>backup MX</span>`, `MX priority`)
	}
}

// The stamp, the record's tag and the menu say the same about the MX check.
func TestInDomainMXStates(t *testing.T) {
	page := func(c DNSCheck) string {
		p := NewInDomain(admin(), InDomainInput{ID: 1, Name: "lists.example.org", DNSStatus: c.Status, Host: "mx.internal", Port: 25, TLSMode: "may"}).
			WithMX("mail.example.org", c).WithFilter(false, false)
		return renderSignedIn(t, "in-domain", p)
	}
	out := page(DNSCheck{Status: "error", Detail: "No MX points at mail.example.org (this server).", Found: []string{"10 mx.other.net."}})
	pageHas(t, "mismatch", out, `<b>FAIL</b>`, `NO MX HERE`, `sp-fail`, `<span class="tag is-danger is-light">mismatch</span>`,
		`value="10 mx.other.net."`, `No MX points at mail.example.org (this server).`, `<span class="tag is-danger is-light">fail</span>`)

	out = page(DNSCheck{Status: "error", Detail: "No MX record is published at lists.example.org."})
	pageHas(t, "missing", out, `<span class="tag is-danger is-light">missing</span>`, `No MX record is published at lists.example.org.`)
	pageLacks(t, "missing", out, `In DNS now`)

	out = page(DNSCheck{Status: "unknown"})
	pageHas(t, "unknown", out, `<b>WARN</b>`, `NOT CHECKED`, `not checked</span>`, `<span class="tag is-light">unknown</span>`)
}

// A domain with nothing saved yet says so in its lead; any-recipient mode shows
// an empty list, and what was refused is a flash above the boxes.
func TestInDomainNewAndRefused(t *testing.T) {
	p := NewInDomain(admin(), InDomainInput{ID: 3, Name: "new.example.org", DNSStatus: "unknown", Host: "", Port: 25, TLSMode: "may", RecipientMode: "list"}).
		WithMX("mail.example.org", DNSCheck{Status: "unknown"}).WithFilter(false, false).WithResult("", "Host is required.")
	out := renderSignedIn(t, "in-domain", p)
	pageHas(t, "new domain", out, `Not accepting mail yet: no upstream is saved · no recipients listed`,
		`<div class="notification is-danger is-light">`, `Host is required.`, `<span class="tag is-light">0</span>`)

	p = NewInDomain(admin(), InDomainInput{ID: 3, Name: "new.example.org", Host: "h", Port: 25, TLSMode: "none", RecipientMode: "any"}).
		WithMX("mail.example.org", DNSCheck{Status: "ok"}).WithFilter(false, false).WithResult("Upstream saved.", "")
	out = renderSignedIn(t, "in-domain", p)
	pageHas(t, "any recipient", out, `without TLS · any recipient`, `<option value="any" selected>Any recipient at this domain</option>`,
		`<option value="none" selected>Off</option>`, `<span class="tag is-light">any</span>`, `<div class="notification is-success is-light">`, `Upstream saved.`)
}

func TestInDomainEscapesWhatPeopleTyped(t *testing.T) {
	p := NewInDomain(admin(), InDomainInput{ID: 1, Name: `<script>alert(1)</script>`, Host: `"><img src=x>`, Port: 25, TLSMode: "may",
		RecipientMode: "list", Addresses: []string{`</textarea><b>x</b>`}}).
		WithMX("mail.example.org", DNSCheck{Status: "error", Found: []string{`<i>x</i>`}}).WithFilter(true, true).WithResult("", `<s>bad</s>`)
	out := renderSignedIn(t, "in-domain", p)
	pageLacks(t, "Inbound domain", out, `<script>alert(1)</script>`, `<img src=x>`, `</textarea><b>`, `<i>x</i>`, `<s>bad`)
}

// The list's head says whether the instance filters, and its Spam filter box
// carries the server's facts beside the per-domain status in the table.
func TestInDomainsHeadStatesTheFilter(t *testing.T) {
	out := renderSignedIn(t, "in-domains", inDomainsFixture())
	pageHas(t, "Inbound domains", out, `Spam filter <span class="tag is-success is-light">on</span> · 2 domains`,
		`<h2>Spam filter</h2>`, `<dt>Filter</dt><dd class="sp-mono">inet:antispam:11332</dd>`,
		`<dt>Filter lists</dt><dd><a href="/inbound/filter-lists">Inbound › Filter lists</a></dd>`)

	p := NewInDomains(admin(), true).WithFilter(false, "", "").WithRows(nil)
	pageHas(t, "Inbound domains", renderSignedIn(t, "in-domains", p), `Spam filter <span class="tag is-light">off</span> · 0 domains`)
	// Either order of the two calls says the same.
	p = NewInDomains(admin(), true).WithRows(nil).WithFilter(false, "", "")
	pageHas(t, "Inbound domains", renderSignedIn(t, "in-domains", p), `Spam filter <span class="tag is-light">off</span> · 0 domains`)
}

// Test connection's outcome sits under the Upstream form's buttons with the
// typed values kept, and the message's text is escaped (mockup design e9d50b8).
func TestInDomainUpstreamTestResult(t *testing.T) {
	p := inDomainFixture().WithUpstreamTest("mail.other.example", "abc", "may", false,
		`Connection failed — mail.other.example:abc · Opportunistic TLS: port <script>alert(1)</script>. Nothing saved.`)
	out := renderSignedIn(t, "in-domain", p)
	pageHas(t, "Upstream test result", out,
		`formaction="/inbound/domains/1/upstream/test"`, `<i class="ti ti-plug"></i>Test connection`,
		`name="host" value="mail.other.example"`, `name="port" inputmode="numeric" value="abc"`,
		`<option value="may" selected>Opportunistic</option>`,
		`<div class="notification is-danger is-light">`, `<strong>Connection failed</strong>`,
		`port &lt;script&gt;alert(1)&lt;/script&gt;`, `Nothing saved.`)
	pageLacks(t, "Upstream test escapes message", out, `<script>alert(1)</script>`)
	upPart := out[strings.Index(out, `id="upstream"`):]
	if idxNotif, idxFormEnd := strings.Index(upPart, `class="notification is-danger`), strings.Index(upPart, `</form>`); idxNotif < 0 || idxFormEnd < 0 || idxNotif > idxFormEnd {
		t.Error("test notification sits outside the Upstream form")
	}
}
