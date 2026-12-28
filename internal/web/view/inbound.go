package view

// The data of the Inbound domain pages: the list (templates/in_domains.html,
// mockup in-domains.html), one domain (in_domain.html, in-domain.html) and the
// confirmation before a domain is deleted (in_domain_delete.html,
// in-domain-delete.html).
//
// A page is a typed struct that embeds Meta, built by a constructor and filled
// by With… methods; the handler reads the stores and the DNS checker, the view
// decides what is said and how it is worded.

import (
	"strconv"
	"strings"
)

const inboundDomains = "/inbound/domains"

// InboundDomainHref is the address of an inbound domain's page.
func InboundDomainHref(id int64) string { return inboundDomains + "/" + strconv.FormatInt(id, 10) }

// The values of an inbound domain's recipient mode and TLS mode, as the store
// keeps them.
const (
	recipientModeAny = "any"
	tlsModeEncrypt   = "encrypt"
	tlsModeSecure    = "secure"
	tlsModeNone      = "none"
)

// ---- Inbound domains

// InDomains is the data of the list. The global role adds and deletes domains
// (CanManage); a domain administrator sees the list alone, so the add box is
// absent for them and the table is the first box.
type InDomains struct {
	Meta
	Head  Head
	Flash *Flash

	CanManage bool
	Add       Box
	AddHelp   Text
	// AddName is what was typed into the form, shown again when it is refused.
	AddName string

	List   Box
	Rows   []InDomainRow
	Empty  EmptyState
	Legend Foot

	// FilterBox is the server's spam filter box (the mockup's box 03): what
	// the instance's filter applies to, its engine, what happens while it is
	// down, and where the lists are kept. The owner's word of 2026-12-24 put
	// these server facts here, beside the per-domain status in the table.
	FilterBox   Box
	FilterFacts []Fact

	filter *bool
}

// InDomainRow is one line of the Domains table: the verdict of the MX check as
// a tag, where accepted mail is handed on, who is accepted, the TLS the hand
// over needs, and whether the domain's mail is screened (the spam filter
// switch, as the owner asked for it in the table on 2026-12-24).
// DeleteHref is empty when the viewer may not delete.
type InDomainRow struct {
	Name       string
	Href       string
	DeleteHref string
	DNS        Tag
	Upstream   string
	Recipients string
	TLS        Tag
	Filter     Tag
}

// InDomainInput is what the list knows of one inbound domain: the store's
// fields and the status the MX check returned (ok, warn, error or unknown).
// Host is empty while no upstream is saved.
type InDomainInput struct {
	ID             int64
	Name           string
	DNSStatus      string
	Host           string
	Port           int
	TLSMode        string
	RecipientMode  string
	RecipientCount int
	// Addresses is the listed recipients, which only the page of one domain
	// shows.
	Addresses []string
	// AntispamOn is what happens to the domain's mail: screened by the
	// instance's filter and not switched off for this domain.
	AntispamOn bool
}

// NewInDomainRow words one domain of the list. canDelete is the global role.
func NewInDomainRow(in InDomainInput, canDelete bool) InDomainRow {
	href := InboundDomainHref(in.ID)
	r := InDomainRow{
		Name: in.Name, Href: href,
		DNS:        Tag{Status: in.DNSStatus, Label: "MX"},
		Upstream:   upstreamLabel(in.Host, in.Port),
		Recipients: recipientsLabel(in.RecipientMode, in.RecipientCount),
		TLS:        tlsTag(in.TLSMode),
		Filter:     *filterTag(in.AntispamOn).Tag,
	}
	if canDelete {
		r.DeleteHref = href + "/delete"
	}
	return r
}

// upstreamLabel is host:port, or a dash while no upstream is saved.
func upstreamLabel(host string, port int) string {
	if host == "" {
		return "—"
	}
	return host + ":" + strconv.Itoa(port)
}

// recipientsLabel says who a domain accepts: "any address" or the number of
// listed ones.
func recipientsLabel(mode string, n int) string {
	if mode == recipientModeAny {
		return "any address"
	}
	return plural(int64(n), "address", "addresses")
}

// tlsTag is the TLS a domain's upstream needs: green when it is required,
// neutral for the two modes that let mail through in the clear.
func tlsTag(mode string) Tag {
	switch mode {
	case tlsModeEncrypt:
		return Tag{Status: "ok", Label: "required"}
	case tlsModeSecure:
		return Tag{Status: "ok", Label: "verified"}
	case tlsModeNone:
		return Tag{Status: "off", Label: "off"}
	}
	return Tag{Status: "off", Label: "opportunistic"}
}

// NewInDomains builds the list for a viewer. canManage is the global role.
func NewInDomains(m Meta, canManage bool) *InDomains {
	m.Title, m.Section, m.Page = "Inbound domains", "inbound", "domains"
	p := &InDomains{
		Meta: m,
		Head: Head{
			Kicker: "Inbound",
			Title:  "Inbound domains",
			Lead:   Plain("Backup-MX / forwarder. Port 25 accepts mail only for the domains listed here and hands it to their upstream. No mailboxes."),
		},
		CanManage: canManage,
		List:      Box{No: "01", Title: "Domains", Help: topicLink(HelpInbound, "Backup-MX and forwarding")},
		Empty:     EmptyState{Icon: "ti-world-download", Text: Plain("No inbound domains yet.")},
		Legend:    Foot{Bare: true, Text: Plain("The MX tag is green when at least one MX of the domain points at this server.")},
	}
	if canManage {
		p.Add = Box{No: "01", Title: "Add a domain"}
		p.List.No = "02"
		p.AddHelp = Plain("Mail is not accepted until an upstream host is saved on the domain's page. Adding and deleting domains is for a global administrator; a domain administrator sees the list without this form and without Delete.")
		p.Empty.Text = Plain("No inbound domains yet. Add the first one above, then set its upstream on its page.")
	}
	return p
}

// WithRows sets the table and counts it in the box head.
func (p *InDomains) WithRows(rows []InDomainRow) *InDomains {
	p.Rows = rows
	p.setEnd()
	return p
}

// WithFilter says in the box head whether the instance filters inbound mail,
// and fills the server's facts box: what the filter applies to, its engine
// (the global role's), what happens while it is down, and where the lists
// are kept. Without a filter the box says so instead.
func (p *InDomains) WithFilter(on bool, milter, action string) *InDomains {
	p.filter = &on
	p.setEnd()
	p.FilterBox = Box{No: "03", Title: "Spam filter", Help: topicLink(HelpFilter, "The server's spam filter")}
	if !on {
		p.FilterFacts = []Fact{
			{Label: "Applies to", Value: Plain("Nothing is screened — no spam filter is attached")},
			{Label: "Filter", Value: Plain("None attached")},
		}
		return p
	}
	p.FilterFacts = []Fact{
		{Label: "Applies to", Value: Plain("Every inbound domain above, unless the domain opts out on its page")},
	}
	if p.CanManage && milter != "" {
		p.FilterFacts = append(p.FilterFacts, Fact{Label: "Filter", Value: Plain(milter), Mono: true})
	}
	switch action {
	case "accept":
		p.FilterFacts = append(p.FilterFacts, Fact{Label: "If the filter is down", Value: Plain("Mail is accepted unfiltered")})
	case "tempfail":
		p.FilterFacts = append(p.FilterFacts, Fact{Label: "If the filter is down", Value: Plain("Mail is deferred until it answers")})
	}
	p.FilterFacts = append(p.FilterFacts, Fact{Label: "Filter lists", Value: Text{Link(inboundFilterLists, "Inbound › Filter lists")}})
	return p
}

// setEnd writes the box head's end slot: the spam filter's state, when it is
// known, and how many domains the table lists.
func (p *InDomains) setEnd() {
	count := plural(int64(len(p.Rows)), "domain", "domains")
	if p.filter == nil {
		p.List.End = Plain(count)
		return
	}
	p.List.End = Rich("Spam filter ", filterTag(*p.filter), " · "+count)
}

// filterTag is the on / off tag of the spam filter.
func filterTag(on bool) Inline {
	if on {
		return TagOf("ok", "on")
	}
	return TagOf("off", "off")
}

// WithResult shows the result of the last action, or the refusal of the add
// form (with what was typed kept in the field), between the head and the first
// box.
func (p *InDomains) WithResult(flash, formErr, typed string) *InDomains {
	p.AddName = typed
	p.Flash = resultFlash(flash, formErr)
	return p
}

// ---- Delete an inbound domain

// InDomainDelete is the data of the confirmation before an inbound domain is
// deleted: what goes with it, the one button that does it, and the way out.
type InDomainDelete struct {
	Meta
	Head Head

	Danger       Box
	Intro        Text
	Consequences []Text
	Note         Text
	Action       string
	Confirm      string
	KeepHref     string
}

// NewInDomainDelete builds the page. hasUpstream says that an upstream host is
// saved on the domain; listed is how many recipient addresses it lists (0 when
// it accepts any address): both go with the domain, so both are named.
func NewInDomainDelete(m Meta, id int64, name string, hasUpstream bool, listed int) *InDomainDelete {
	m.Title, m.Section, m.Page = "Delete "+name, "inbound", "domains"
	href := InboundDomainHref(id)
	crumbs := []Crumb{{Href: inboundDomains, Label: "Inbound domains"}, {Href: href, Label: name}}
	p := &InDomainDelete{
		Meta:   m,
		Head:   Head{Crumbs: crumbs, Title: "Delete " + name},
		Danger: Box{Icon: "ti-alert-triangle", Title: "This cannot be undone", Variant: BoxDanger},
		Intro:  Rich("Deleting the inbound domain ", Strong(name), " will:"),
		Consequences: []Text{
			Plain("stop accepting mail for it on port 25 — senders get a relay-denied reply;"),
		},
		Note:     Plain("Remove or repoint the MX record first, or mail for the domain will bounce. Outbound domains are not touched."),
		Action:   href + "/delete",
		Confirm:  "Delete " + name,
		KeepHref: href,
	}
	switch {
	case hasUpstream && listed > 0:
		p.Consequences = append(p.Consequences, Plain("remove its upstream and its "+plural(int64(listed), "listed recipient", "listed recipients")+"."))
	case hasUpstream:
		p.Consequences = append(p.Consequences, Plain("remove its upstream."))
	case listed > 0:
		p.Consequences = append(p.Consequences, Plain("remove its "+plural(int64(listed), "listed recipient", "listed recipients")+"."))
	}
	return p
}

// ---- One inbound domain

// InDomain is the data of a domain's page: the MX record to publish and what
// DNS says of it, the upstream and the recipients — each its own form with its
// own POST — and what the spam filter does for the domain. The side menu leads
// to the boxes and, for the global role, to deleting the domain.
type InDomain struct {
	Meta
	Head  Head
	Flash *Flash

	id             int64
	name           string
	dnsStatus      string
	recipientCount int
	recipientMode  string
	filterOn       bool
	logHref        string

	DNS    Box
	Record Record

	Upstream           Box
	UpstreamAction     string
	UpstreamTestAction string
	// UpstreamNotice is the result of Test connection inside the form under
	// its buttons (nil when no test has run on this render).
	UpstreamNotice *Flash
	Host           string
	Port           string
	TLSOptions     []Option
	TLSSelected    string

	Recipients       Box
	RecipientsAction string
	ModeOptions      []Option
	ModeSelected     string
	Addresses        string
	RecipientsHelp   Text

	Filter Box
	// FilterText is the sentence that says what happens to this domain's
	// mail; FilterSwitch is the row that changes it (nil while the instance
	// has no filter to follow), and FilterHelp speaks in that case.
	FilterText   Text
	FilterAction string
	FilterSwitch *SwitchRow
	FilterHelp   Text
}

// NewInDomain builds the page of a domain. The MX record is filled by WithMX
// and the filter box by WithFilter.
func NewInDomain(m Meta, in InDomainInput) *InDomain {
	m.Title, m.Section, m.Page = in.Name+" · Inbound domains", "inbound", "domains"
	href := InboundDomainHref(in.ID)
	return &InDomain{
		Meta: m,
		Head: Head{
			Crumbs:  []Crumb{{Href: inboundDomains, Label: "Inbound domains"}},
			Title:   in.Name,
			Lead:    inDomainLead(in),
			Actions: []Action{{Label: "Re-check DNS", Icon: "ti-refresh", Post: href + "/dns-recheck"}},
		},
		id: in.ID, name: in.Name, dnsStatus: in.DNSStatus, recipientCount: in.RecipientCount, recipientMode: in.RecipientMode,

		DNS: Box{No: "01", Title: "MX record", ID: "dns", Help: topicLink(HelpInbound, "Backup-MX and forwarding")},

		Upstream:           Box{No: "02", Title: "Upstream", ID: "upstream", End: Plain("Not a mailbox"), Help: topicLink(HelpUpstream, "Host, port and TLS")},
		UpstreamAction:     href + "/upstream",
		UpstreamTestAction: href + "/upstream/test",
		Host:               in.Host,
		Port:               strconv.Itoa(in.Port),
		TLSOptions: []Option{{Value: "may", Label: "Opportunistic"}, {Value: tlsModeEncrypt, Label: "Required"},
			{Value: tlsModeSecure, Label: "Verified"}, {Value: tlsModeNone, Label: "Off"}},
		TLSSelected: in.TLSMode,

		Recipients:       Box{No: "03", Title: "Valid recipients", ID: "recipients", Help: topicLink(HelpRecipients, "Listed addresses or any address")},
		RecipientsAction: href + "/recipients",
		ModeOptions: []Option{{Value: "list", Label: "Listed addresses only"},
			{Value: recipientModeAny, Label: "Any recipient at this domain"}},
		ModeSelected:   in.RecipientMode,
		Addresses:      strings.Join(in.Addresses, "\n"),
		RecipientsHelp: Plain("One per line or comma-separated. Unknown recipients are rejected at RCPT, so this relay generates no backscatter. Prefer a list unless the upstream itself rejects unknowns."),

		Filter:       Box{No: "04", Title: "Spam filter", ID: "filter", Help: topicLink(HelpFilter, "This domain's spam filtering")},
		FilterAction: href + "/antispam",
	}
}

// inDomainLead is the sentence under the title: what port 25 does with mail
// for the domain and who it accepts.
func inDomainLead(in InDomainInput) Text {
	who := "no recipients listed"
	switch {
	case in.RecipientMode == recipientModeAny:
		who = "any recipient"
	case in.RecipientCount > 0:
		who = plural(int64(in.RecipientCount), "recipient", "recipients")
	}
	if in.Host == "" {
		return Plain("Not accepting mail yet: no upstream is saved · " + who)
	}
	tls := "over opportunistic TLS"
	switch in.TLSMode {
	case tlsModeEncrypt:
		tls = "over required TLS"
	case tlsModeSecure:
		tls = "over verified TLS"
	case tlsModeNone:
		tls = "without TLS"
	}
	return Rich("Accepted on port 25, handed to ", Mono(in.Host+":"+strconv.Itoa(in.Port)), " "+tls+" · "+who)
}

// MXRecord is the MX record to publish: it points the domain at this server
// (hostname is SELFPOST_HOSTNAME) and keeps any primary MX of its own.
func MXRecord(domain, hostname string, c DNSCheck) Record {
	r := Record{Name: "MX", Note: Plain("Keep any existing primary MX if this is a backup-MX"),
		Host: domain, Type: "MX", Value: "10 " + strings.TrimSuffix(hostname, ".") + "."}
	applyCheck(&r, c, nil, nil)
	// Only a published MX has a role: an MX that is missing, wrong or not
	// checked yet keeps the check's own verdict and the default value to add.
	// The value field carries this server's published preference, so copying
	// it again does not change a backup's number back to 10 (owner, 2026-12-28).
	if c.Status == "ok" && (c.MXRole == "primary" || c.MXRole == "backup") {
		pref := strconv.Itoa(int(c.MXSelfPref))
		r.Role = Tag{Status: "off", Label: c.MXRole + " MX"}
		r.Value = pref + " " + strings.TrimSuffix(hostname, ".") + "."
		r.Note = Plain("MX priority " + pref)
		if c.MXRole == "backup" {
			r.Note = Plain("MX priority " + pref + " · primary " + strconv.Itoa(int(c.MXMinPref)))
			r.ValueHelp = Rich("Primary in DNS is ", Code(c.MXPrimary), " — senders try the lowest preference number first.")
		} else {
			r.ValueHelp = Plain("The lowest MX preference in DNS — senders deliver to this server first.")
		}
	}
	return r
}

// WithMX sets the MX record and, from its check, the stamp under the title.
func (p *InDomain) WithMX(hostname string, c DNSCheck) *InDomain {
	p.Record = MXRecord(p.name, hostname, c)
	p.dnsStatus = c.Status
	level := tagLevel(c.Status)
	pm := &Postmark{Top: "DNS", Word: "OK", Bottom: "MX POINTS HERE", Level: level}
	switch level {
	case LevelFail:
		pm.Word, pm.Bottom = "FAIL", "NO MX HERE"
	case LevelWarn:
		pm.Word, pm.Bottom = "WARN", "NOT CHECKED"
	}
	p.Head.Postmark = pm
	return p
}

// WithFilter fills the Spam filter box from the instance's filter and this
// domain's own switch (the owner's rounds of 2026-12-24). serverOn says a
// filter is attached to port 25 (INBOUND_ANTISPAM_MILTER); domainOn is the
// domain's switch. The sentence says what happens to this domain's mail and
// the switch row is the form's only control - a click posts the opposite
// state, so there is no Save button. The engine and the down behaviour are
// the server's, shown on Inbound domains. While the instance has no filter
// there is nothing to switch, and the box says so.
func (p *InDomain) WithFilter(serverOn, domainOn bool) *InDomain {
	eff := serverOn && domainOn
	p.filterOn = eff
	p.Filter.End = Rich(filterTag(eff))
	if !serverOn {
		p.FilterText = Plain("This domain's mail goes to the upstream unfiltered.")
		if p.IsGlobal {
			p.FilterHelp = Rich("Turning the filter on is a server setting (", Code("INBOUND_ANTISPAM_MILTER"), ").")
		} else {
			p.FilterHelp = Plain("Turning the filter on is a server setting, set by the server's administrator.")
		}
		return p
	}
	if domainOn {
		p.FilterText = Plain("This domain's mail is screened by the server's spam filter before it goes on to the upstream.")
	} else {
		p.FilterText = Plain("This domain's mail goes to the upstream unfiltered.")
	}
	p.FilterSwitch = &SwitchRow{
		Label: "Spam filter for this domain", Name: "antispam", ID: "antispam", On: domainOn,
		Help: Rich("Off passes this domain's mail to the upstream unfiltered. The filter itself is a server setting - its engine and its down behaviour are shown on ",
			Link(inboundDomains, "Inbound domains"), "."),
	}
	return p
}

// WithChecked says, as the MX box's end slot, how long ago the record was
// checked (FormatAge; "" says nothing), as a sending domain's records do.
func (p *InDomain) WithChecked(checked string) *InDomain {
	if checked != "" {
		p.DNS.End = Plain("Checked " + checked)
	}
	return p
}

// WithLog links the domain's rows of the Inbound log from the side menu's
// See also, as a sending domain's page links its own log.
func (p *InDomain) WithLog(href string) *InDomain {
	p.logHref = href
	return p
}

// WithUpstreamTest puts back the Upstream form's typed values and shows the
// result of Test connection under its buttons (mockup box 02 of in-domain.html;
// owner, 2026-12-28: "Принимаем"). The form shows what the operator typed; the
// page's lead above still says what is saved.
func (p *InDomain) WithUpstreamTest(host, port, tlsMode string, ok bool, message string) *InDomain {
	p.Host, p.Port, p.TLSSelected = host, port, tlsMode
	text := Plain(message)
	if lead, rest, found := strings.Cut(message, " — "); found {
		text = Rich(Strong(lead), " — "+rest)
	}
	p.UpstreamNotice = &Flash{Error: !ok, Text: text}
	return p
}

// WithResult shows the result of the last action, or its refusal, between the
// head and the boxes.
func (p *InDomain) WithResult(flash, formErr string) *InDomain {
	p.Flash = resultFlash(flash, formErr)
	return p
}

// Menu is the side menu: this page's boxes with their state, and the entry that
// deletes the domain for the global role.
func (p *InDomain) Menu() SideMenu {
	mx := Tag{Status: p.dnsStatus, Label: p.dnsStatus}
	if p.dnsStatus == "error" {
		mx = Tag{Status: "fail", Label: "fail"}
	}
	recipients := &Tag{Label: strconv.Itoa(p.recipientCount)}
	if p.recipientMode == recipientModeAny {
		recipients.Label = "any"
	}
	here := MenuGroup{Label: "This domain", Items: []MenuItem{
		{Label: "MX record", Icon: "ti-world-check", Href: "#dns", Active: true, Tag: &mx},
		{Label: "Upstream", Icon: "ti-arrow-forward-up", Href: "#upstream"},
		{Label: "Recipients", Icon: "ti-address-book", Href: "#recipients", Tag: recipients},
		{Label: "Spam filter", Icon: "ti-shield-check", Href: "#filter", Tag: filterTag(p.filterOn).Tag},
	}}
	menu := SideMenu{Groups: []MenuGroup{here}}
	if p.logHref != "" {
		menu.Groups = append(menu.Groups, MenuGroup{Label: "See also", Items: []MenuItem{
			{Label: "Log for this domain", Icon: "ti-list-details", Href: p.logHref},
		}})
	}
	if p.IsGlobal {
		menu.Groups = append(menu.Groups, MenuGroup{Label: "Rarely changed", Items: []MenuItem{
			{Label: "Delete domain", Icon: "ti-trash", Href: InboundDomainHref(p.id) + "/delete", Danger: true},
		}})
	}
	return menu
}
