package inbound

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mixeme/selfpost/internal/atomicfile"
	"github.com/mixeme/selfpost/internal/configsafe"
	"github.com/mixeme/selfpost/internal/store"
)

// ListStore is the slice of the store the filter lists need. *store.Store
// satisfies it.
type ListStore interface {
	AddSpamListEntry(list, kind, value, note string, domainID int64) (store.SpamListEntry, error)
	ListSpamListEntries() ([]store.SpamListEntry, error)
	DeleteSpamListEntry(id int64) error
	RestoreSpamListEntry(store.SpamListEntry) error
	ListSpamListHits(marks ...string) ([]store.SpamListHit, error)
	ListInboundDomains() ([]store.InboundDomain, error)
}

// Lists owns the allow and deny lists of the external spam filter: the rows in
// SQLite and the map files the filter reads. SelfPost does not consult the
// lists itself - it writes them out, six files in one directory, one entry a
// line, and the filter (rspamd, deploy/antispam/rspamd/multimap.conf) rereads
// a file when it changes. Which list wins when both match is the filter's
// configuration: deny.
//
// rspamd 4.2.2 (as 3.11.1), src/libserver/maps/map.c: a file map is watched with libev's
// ev_stat (inotify, or a stat poll every map_watch_interval x
// map_file_watch_multiplier = 30 s, conf/options.inc), so a change takes
// effect within that, not at once; docs.rspamd.com/configuration/maps asks
// for the atomic rename atomicfile.Write does.
type Lists struct {
	store ListStore
	dir   string
	// mu makes a change of the table and the rewrite of the files one step.
	// Two requests at once could otherwise write the files in the other order
	// than they changed the table - the first to read the entries being the
	// last to write them - and leave the filter with an entry the page no
	// longer lists. One Lists serves the panel, so a mutex is enough.
	mu sync.Mutex
}

// NewLists builds the filter lists over the store and the map directory
// (/data/antispam).
func NewLists(st ListStore, dir string) *Lists {
	return &Lists{store: st, dir: dir}
}

// noteMaxRunes caps the operator's comment on an entry.
const noteMaxRunes = 200

// mapFiles names the file of every (list, kind). An IP map and a sender map
// are different things to the filter, and a domain entry is matched against
// another part of the sender than an address, so each has its own file.
// The ip files are regexp maps and the other four are hash maps: a network
// entry has no one string to look up, so its line is a regexp over the key
// (see sync), while an address or a domain entry is looked up whole.
var mapFiles = map[[2]string]string{
	{store.SpamListAllow, store.SpamEntryIP}:      "allow_ip.map",
	{store.SpamListAllow, store.SpamEntryAddress}: "allow_from.map",
	{store.SpamListAllow, store.SpamEntryDomain}:  "allow_domain.map",
	{store.SpamListDeny, store.SpamEntryIP}:       "deny_ip.map",
	{store.SpamListDeny, store.SpamEntryAddress}:  "deny_from.map",
	{store.SpamListDeny, store.SpamEntryDomain}:   "deny_domain.map",
}

// filterOffFile is the map of the inbound domains whose spam filter switch is
// off - not a list file, beside the six and like filter.key. The filter reads
// it to pass those domains' mail on unfiltered (deploy/antispam/rspamd/
// multimap.conf, SELFPOST_FILTER_OFF); it holds the domains left OUT, so a
// domain added between two writes is filtered, the switch's default.
const filterOffFile = "filter_off.map"

// pairSep joins an entry's value and the domain it is bound to in a map key:
// "billing@vendor.example|lists.example.org" is that entry, and the bare
// "billing@vendor.example" is one that applies to every domain. No value can
// hold the separator (normalizeListValue) and no inbound domain can, so one
// key is one entry and the two shapes cannot be confused: a value with a
// separator in it would make "a|b" both the bare entry a|b and the entry a at
// domain b. The filter side builds the same key from the message (multimap.conf).
const pairSep = "|"

// Entries returns every entry of both lists.
func (l *Lists) Entries() ([]store.SpamListEntry, error) {
	return l.store.ListSpamListEntries()
}

// Add validates an entry, stores it normalised and rewrites the maps. A
// refusal is a *ValidationError; an entry already on that list is
// store.ErrSpamListEntryExists. domainID is the inbound domain the entry
// applies to, or 0 for every domain (owner, 2026-12-24).
func (l *Lists) Add(list, kind, rawValue, rawNote string, domainID int64) (store.SpamListEntry, error) {
	if list != store.SpamListAllow && list != store.SpamListDeny {
		return store.SpamListEntry{}, invalid("choose the allow or the deny list")
	}
	value, err := normalizeListValue(kind, rawValue)
	if err != nil {
		return store.SpamListEntry{}, err
	}
	note, err := normalizeNote(rawNote)
	if err != nil {
		return store.SpamListEntry{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e, err := l.store.AddSpamListEntry(list, kind, value, note, domainID)
	if err != nil {
		return store.SpamListEntry{}, err
	}
	if err := l.sync(); err != nil {
		// An entry the filter never got is worse than no entry: the page
		// would show a rule that does nothing. The files are written again
		// after the row is taken back, since some of the six may already
		// hold it; if that fails too, the next change or start puts it right.
		_ = l.store.DeleteSpamListEntry(e.ID)
		_ = l.sync()
		return store.SpamListEntry{}, err
	}
	return e, nil
}

// Delete removes an entry and rewrites the maps. If the maps cannot be
// written the entry is put back: an entry that is gone from the page and
// still in the filter's file could not even be removed a second time.
func (l *Lists) Delete(id int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := l.store.ListSpamListEntries()
	if err != nil {
		return err
	}
	var gone *store.SpamListEntry
	for i := range entries {
		if entries[i].ID == id {
			gone = &entries[i]
		}
	}
	if err := l.store.DeleteSpamListEntry(id); err != nil {
		return err
	}
	if err := l.sync(); err != nil {
		// The entry goes back exactly as it was, not under a new id: re-added
		// through AddSpamListEntry it used to come back with a new id and a
		// new "added" stamp — the page showed it as another one, and the
		// operator's next delete aimed at an id that no longer existed
		// (review 2026-11-05, FT8). The files are written again after the row
		// is back, since some of the six may already be missing it; if that
		// fails too, the next change or start puts it right.
		if gone != nil {
			_ = l.store.RestoreSpamListEntry(*gone)
		}
		_ = l.sync()
		return err
	}
	return nil
}

// Sync writes all six map files from SQLite, each atomically, so the filter
// reads a whole old file or a whole new one. Every file is written even when
// empty: the filter's configuration names all six.
func (l *Lists) Sync() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sync()
}

// sync is Sync for a caller that holds mu.
func (l *Lists) sync() error {
	entries, err := l.store.ListSpamListEntries()
	if err != nil {
		return err
	}
	domains, err := l.store.ListInboundDomains()
	if err != nil {
		return err
	}
	names := make(map[int64]string, len(domains))
	for _, d := range domains {
		names[d.ID] = d.Name
	}
	off := filterOff(domains)
	lines := make(map[string][]string, len(mapFiles))
	for _, name := range mapFiles {
		lines[name] = nil
	}
	for _, e := range entries {
		name, ok := mapFiles[[2]string{e.List, e.Kind}]
		if !ok {
			return fmt.Errorf("filter list entry %d: unknown list %q or kind %q", e.ID, e.List, e.Kind)
		}
		domain := ""
		if e.DomainID != 0 {
			domain = names[e.DomainID]
			if domain == "" {
				return fmt.Errorf("filter list entry %d: no inbound domain %d", e.ID, e.DomainID)
			}
		}
		line, err := mapLine(e.Kind, e.Value, domain)
		if err != nil {
			return fmt.Errorf("filter list entry %d: %w", e.ID, err)
		}
		lines[name] = append(lines[name], line)
	}
	// The filter runs under another user in another container: the directory
	// and the files are readable by anyone. They hold addresses, not secrets.
	// (The rspamd image runs as uid 11333: rspamd-docker v4.2.2+0 (as v3.11.1+3),
	// Dockerfile, USER 11333:11333.)
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", l.dir, err)
	}
	for name, vals := range lines {
		sort.Strings(vals)
		if err := atomicfile.Write(filepath.Join(l.dir, name), []byte(writtenBy(vals)), 0o644); err != nil {
			return err
		}
	}
	sort.Strings(off)
	return atomicfile.Write(filepath.Join(l.dir, filterOffFile), []byte(writtenBy(off)), 0o644)
}

// writtenBy is a map file's text: the header and one entry a line.
func writtenBy(vals []string) string {
	var b strings.Builder
	b.WriteString("# Written by SelfPost (Inbound > Filter lists). Do not edit: the next change in the panel replaces this file.\n")
	for _, v := range vals {
		b.WriteString(v)
		b.WriteByte('\n')
	}
	return b.String()
}

// filterOff is the domains whose spam filter switch is off, the text of
// filterOffFile's lines.
func filterOff(domains []store.InboundDomain) []string {
	var off []string
	for _, d := range domains {
		if !d.InboundAntispam {
			off = append(off, d.Name)
		}
	}
	sort.Strings(off)
	return off
}

// SyncFilterOff rewrites just the map of the domains left out of the spam
// filter - what a change of a switch or of the domain list means to the
// filter. The list files are written only when a list changes: LastWritten
// speaks of them.
func (l *Lists) SyncFilterOff() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	domains, err := l.store.ListInboundDomains()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", l.dir, err)
	}
	return atomicfile.Write(filepath.Join(l.dir, filterOffFile), []byte(writtenBy(filterOff(domains))), 0o644)
}

// mapLine is the line one entry takes in its map file. The key the filter
// looks up is the value, or the value and the domain it is bound to (see
// pairSep); an entry bound to every domain is the bare value, and the ip maps
// hold a regexp over that key instead of a key of their own.
//
// Values were validated on the way in; this is the writer's own guard against a
// row that got into the table some other way. In a map file a newline ends the
// entry, whitespace starts its value and # a comment (rspamd 4.2.2 (as
// 3.11.1), src/libserver/maps/map_helpers.c, rspamd_parse_kv_list()); pairSep
// is forbidden for the reason pairSep's comment gives.
func mapLine(kind, value, domain string) (string, error) {
	if err := configsafe.Token("filter list entry", value, " \t\r\n#"+pairSep); err != nil {
		return "", err
	}
	if domain != "" {
		if err := configsafe.Token("inbound domain", domain, " \t\r\n#"+pairSep); err != nil {
			return "", err
		}
	}
	if kind == store.SpamEntryIP {
		re, err := ipEntryPattern(value)
		if err != nil {
			return "", err
		}
		if domain == "" {
			// Every recipient domain: the key ends "|<domain>" and no domain
			// holds the separator.
			return "^" + re + `\|[^` + pairSep + `]*$`, nil
		}
		return "^" + re + `\|` + regexp.QuoteMeta(domain) + "$", nil
	}
	if domain == "" {
		return value, nil
	}
	return value + pairSep + domain, nil
}

// ipEntryPattern is the regexp matching the client's form of every address of
// one IP entry - the whole of one map key, before the "|<domain>" the rule
// appends. The form is the one the rule reads the address in: the octets the
// ip object reports, which for an IPv4 address are its four decimal octets and
// for an IPv6 one its sixteen bytes as thirty-two hex digits (rspamd 4.2.2 (as
// 3.11.1), src/lua/lua_ip.c, lua_ip_str_octets(): "%d" per v4 byte, "%xd" per
// v6 nibble), joined with dots on the rule's side (multimap.conf).
//
// A bare address is those octets whole. A network is a regexp over them: the
// octets the prefix fixes are literal, the one the prefix cuts is a range of
// the decimal (or hex) numbers it allows, and the rest take anything that
// shape can be - a key is always a real address, so "any octet" cannot admit
// one the entry does not cover.
func ipEntryPattern(value string) (string, error) {
	if strings.Contains(value, "/") {
		p, err := netip.ParsePrefix(value)
		if err != nil {
			return "", invalid("%q is not a network in CIDR form", value)
		}
		return prefixPattern(p), nil
	}
	a, err := netip.ParseAddr(value)
	if err != nil {
		return "", invalid("%q is not an IP address or a network in CIDR form", value)
	}
	return prefixPattern(netip.PrefixFrom(a, a.BitLen())), nil
}

// prefixPattern is the octet regexp of every address of p.
func prefixPattern(p netip.Prefix) string {
	a := p.Addr()
	bits := p.Bits()
	var parts []string
	if a.Is4() {
		o := a.As4()
		for i := range o {
			fixed := 8
			if s := bits - 8*i; s < fixed {
				fixed = max(s, 0)
			}
			parts = append(parts, octetPattern(int(o[i]), fixed))
		}
	} else {
		n := a.As16()
		for i := 0; i < 32; i++ {
			shift := 4 * (1 - i%2)
			v := int(n[i/2]>>shift) & 0xf
			fixed := 4
			if s := bits - 4*i; s < fixed {
				fixed = max(s, 0)
			}
			parts = append(parts, nibblePattern(v, fixed))
		}
	}
	return strings.Join(parts, `\.`)
}

// octetPattern is the regexp of one decimal octet of the client's key: the
// octet's own text when the prefix fixes all eight bits, the numbers it allows
// when it cuts the octet, and any octet when the prefix has passed it.
func octetPattern(value, fixed int) string {
	switch fixed {
	case 8:
		return strconv.Itoa(value)
	case 0:
		return `[0-9]{1,3}`
	default:
		base := value &^ ((1 << (8 - fixed)) - 1)
		return decimalRangeRe(base, base+(1<<(8-fixed))-1)
	}
}

// nibblePattern is the same for one hex digit of an IPv6 key.
func nibblePattern(value, fixed int) string {
	switch fixed {
	case 4:
		return string("0123456789abcdef"[value])
	case 0:
		return `[0-9a-f]`
	default:
		base := value &^ ((1 << (4 - fixed)) - 1)
		return hexRangeRe(byte(base), byte(base+(1<<(4-fixed))-1))
	}
}

// decimalRangeRe is the regexp of the decimal writing of every integer of
// [lo, hi] - no leading zeros, the form an octet takes in a key.
func decimalRangeRe(lo, hi int) string {
	if lo == hi {
		return strconv.Itoa(lo)
	}
	if lo > hi {
		return ""
	}
	loS, hiS := strconv.Itoa(lo), strconv.Itoa(hi)
	if len(loS) != len(hiS) {
		// lo to the last number of its length, and the first number of hi's
		// length to hi.
		return "(?:" + decimalRangeRe(lo, int(math.Pow10(len(loS)))-1) + "|" +
			decimalRangeRe(int(math.Pow10(len(hiS)-1)), hi) + ")"
	}
	return digitRangeRe(loS, hiS)
}

// digitRangeRe is decimalRangeRe for two numbers of the same length, leading
// zeros of the shorter tail included (a tail is the rest of one number).
func digitRangeRe(loS, hiS string) string {
	if loS == hiS {
		return loS
	}
	if len(loS) == 1 {
		return "[" + loS + "-" + hiS + "]"
	}
	if loS[0] == hiS[0] {
		return loS[0:1] + groupTail(digitRangeRe(loS[1:], hiS[1:]))
	}
	nine := strings.Repeat("9", len(loS)-1)
	zero := strings.Repeat("0", len(loS)-1)
	var alts []string
	alts = append(alts, loS[0:1]+groupTail(digitRangeRe(loS[1:], nine)))
	if hiS[0]-loS[0] > 1 {
		if hiS[0]-loS[0] == 2 {
			alts = append(alts, "["+string(loS[0]+1)+"]"+strings.Repeat("[0-9]", len(loS)-1))
		} else {
			alts = append(alts, "["+string(loS[0]+1)+"-"+string(hiS[0]-1)+"]"+strings.Repeat("[0-9]", len(loS)-1))
		}
	}
	alts = append(alts, hiS[0:1]+groupTail(digitRangeRe(zero, hiS[1:])))
	return "(?:" + strings.Join(alts, "|") + ")"
}

// groupTail keeps a tail's alternation from bleeding into the digit before it.
func groupTail(tail string) string {
	if tail == "" {
		return ""
	}
	if strings.Contains(tail, "|") {
		return "(?:" + tail + ")"
	}
	return tail
}

// hexRangeRe is the regexp of the hex digits from lo to hi (both 0..15).
func hexRangeRe(lo, hi byte) string {
	const digits = "0123456789abcdef"
	if lo == hi {
		return string(digits[lo])
	}
	return "[" + digits[lo:hi+1] + "]"
}

// LastWritten is when the maps were last written: the newest modification
// time of the six files, the zero time while none exists (the filter lists
// have never been touched, or the directory is gone).
func (l *Lists) LastWritten() time.Time {
	var newest time.Time
	for _, name := range mapFiles {
		if fi, err := os.Stat(filepath.Join(l.dir, name)); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// Listable reports whether value could be added to a list as an entry of kind.
// The Inbound log asks before it offers a row's sender to the lists: an
// envelope sender may be spelt in ways the lists do not take.
func Listable(kind, value string) bool {
	_, err := normalizeListValue(kind, value)
	return err == nil
}

// normalizeListValue validates one entry and returns the form it is stored and
// written in: lower case for an address or a domain, the canonical text of an
// address or a network for an IP.
func normalizeListValue(kind, raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch kind {
	case store.SpamEntryAddress:
		if v == "" {
			return "", invalid("sender address is required")
		}
		if len(v) > 254 {
			return "", invalid("sender address must be at most 254 characters")
		}
		at := strings.LastIndexByte(v, '@')
		if at <= 0 || at >= len(v)-1 {
			return "", invalid("%q is not a valid email address", v)
		}
		local, domain := v[:at], v[at+1:]
		if local[0] == '.' || local[len(local)-1] == '.' || len(local) > 64 {
			return "", invalid("%q: invalid local part", v)
		}
		for i := 0; i < len(local); i++ {
			c := local[i]
			lower := c >= 'a' && c <= 'z'
			digit := c >= '0' && c <= '9'
			// '=' for the rewritten senders of forwarders (SRS0=…).
			if !lower && !digit && !strings.ContainsRune("._+-=", rune(c)) {
				return "", invalid("%q: local part contains invalid characters", v)
			}
		}
		if err := checkDomain(domain); err != nil {
			return "", err
		}
		return v, nil
	case store.SpamEntryDomain:
		// "@example.com" is how a domain is often written in such a list.
		v = strings.TrimPrefix(v, "@")
		if err := checkDomain(v); err != nil {
			return "", err
		}
		return v, nil
	case store.SpamEntryIP:
		if v == "" {
			return "", invalid("address or network is required")
		}
		if strings.Contains(v, "/") {
			p, err := netip.ParsePrefix(v)
			if err != nil {
				return "", invalid("%q is not a network in CIDR form (e.g. 192.0.2.0/24)", v)
			}
			if p.Addr().Is4In6() {
				return "", invalid("%q: write an IPv4 network as IPv4 (e.g. 192.0.2.0/24)", v)
			}
			if p.Bits() == 0 {
				return "", invalid("%q is every address there is", v)
			}
			// A network of one address is that address: 192.0.2.7/32 and
			// 192.0.2.7 are one entry, not two that look different.
			if p.Bits() == p.Addr().BitLen() {
				return p.Addr().String(), nil
			}
			return p.Masked().String(), nil
		}
		a, err := netip.ParseAddr(v)
		if err != nil || a.Zone() != "" {
			return "", invalid("%q is not an IP address or a network in CIDR form", v)
		}
		return a.Unmap().String(), nil
	default:
		return "", invalid("choose what the entry is: a sender address, a sender domain or a client address")
	}
}

// normalizeNote trims the operator's comment and refuses what a single line of
// text cannot be.
func normalizeNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if utf8.RuneCountInString(note) > noteMaxRunes {
		return "", invalid("note must be at most %d characters", noteMaxRunes)
	}
	for _, r := range note {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return "", invalid("note must be one line of plain text")
		}
	}
	return note, nil
}

// What a list leaves in the journal when it decides a message - the two ends
// of deploy/antispam/rspamd/multimap.conf this package depends on. A deny rule
// refuses with a message, which the log tailer files as the reply of a
// rejected row. An allow rule adds a symbol named after the kind of entry,
// which the journal milter keeps in the verdict of an accepted row.
//
// rspamd 4.2.2 (as 3.11.1): the deny message reaches Postfix as the milter reply "554
// 5.7.1 <message>" (src/libserver/milter.c, rspamd_milter_send_task_results());
// src/plugins/lua/milter_headers.lua, routine x-spamd-result, writes each
// symbol as "%s(%.2f)[%s]" - name, score, options.
const (
	denyReplyMark = "this server's deny list"
	allowMark     = "SELFPOST_ALLOW_"
)

var allowSymbol = map[string]string{
	store.SpamEntryIP:      "SELFPOST_ALLOW_IP(",
	store.SpamEntryAddress: "SELFPOST_ALLOW_FROM(",
	store.SpamEntryDomain:  "SELFPOST_ALLOW_DOMAIN(",
}

// Usage is how often an entry decided a message, as far back as the journal
// reaches, and when it last did. The zero value is an entry that never did.
type Usage struct {
	Hits int
	Last time.Time
}

// Usage counts, for every entry, the journal rows it decided. Nothing is
// stored for this: the journal already says which list decided a message, who
// the message was from and which inbound domain it came to, and an entry is
// matched against that the way the filter matches it - an address whole, a
// domain as the sender's domain, an address or network against the client's,
// and the entry's own domain against the row's. So the count reaches back as
// far as the journal does (its retention, or less when it is full), and a row
// counts for every entry of the deciding list that fits it: the journal does
// not say which of two fitting entries the filter met first.
//
// A counter kept with each entry would not depend on the journal;
// docs/architecture.md (the antispam filter lists) says when that is worth a
// migration.
func (l *Lists) Usage() (map[int64]Usage, error) {
	entries, err := l.store.ListSpamListEntries()
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Usage, len(entries))
	if len(entries) == 0 {
		return out, nil
	}
	domains, err := l.store.ListInboundDomains()
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(domains))
	for _, d := range domains {
		names[d.ID] = d.Name
	}
	hits, err := l.store.ListSpamListHits(denyReplyMark, allowMark)
	if err != nil {
		return nil, err
	}
	type matcher struct {
		id       int64
		list     string
		kind     string
		value    string
		bound    string
		prefix   netip.Prefix
	}
	matchers := make([]matcher, 0, len(entries))
	for _, e := range entries {
		m := matcher{id: e.ID, list: e.List, kind: e.Kind, value: e.Value}
		if e.DomainID != 0 {
			m.bound = names[e.DomainID]
		}
		if e.Kind == store.SpamEntryIP {
			if p, err := netip.ParsePrefix(e.Value); err == nil {
				m.prefix = p
			} else if a, err := netip.ParseAddr(e.Value); err == nil {
				m.prefix = netip.PrefixFrom(a, a.BitLen())
			} else {
				continue // not an entry this package wrote
			}
		}
		matchers = append(matchers, m)
	}
	for _, h := range hits {
		from := strings.ToLower(h.From)
		domain := ""
		if i := strings.LastIndexByte(from, '@'); i >= 0 {
			domain = from[i+1:]
		}
		client, clientErr := netip.ParseAddr(h.ClientIP)
		client = client.Unmap()
		denied := h.Decision != store.SpamDecisionAccept && strings.Contains(h.Detail, denyReplyMark)
		for _, m := range matchers {
			switch m.list {
			case store.SpamListDeny:
				if !denied {
					continue
				}
			case store.SpamListAllow:
				if h.Decision != store.SpamDecisionAccept || !strings.Contains(h.Detail, allowSymbol[m.kind]) {
					continue
				}
			}
			fits := false
			switch m.kind {
			case store.SpamEntryAddress:
				fits = from == m.value
			case store.SpamEntryDomain:
				fits = domain == m.value
			case store.SpamEntryIP:
				fits = clientErr == nil && m.prefix.Contains(client)
			}
			// An entry bound to one domain decided only the rows of that
			// domain; an entry for every domain decided them all.
			if fits && m.bound != "" && m.bound != h.Domain {
				fits = false
			}
			if !fits {
				continue
			}
			u := out[m.id]
			u.Hits++
			if h.CreatedAt.After(u.Last) {
				u.Last = h.CreatedAt
			}
			out[m.id] = u
		}
	}
	return out, nil
}

// FilterKeyFile is the file, beside the list files, that holds the key the
// spam filter signs messages with.
const FilterKeyFile = "filter.key"

// FilterKey returns the key the spam filter signs each message with, creating
// it on first use: 32 random bytes as 64 hex characters on one line, in the
// directory the filter's container mounts.
//
// The filter is attached so that mail flows when it is down. Then nothing
// removes verdict headers a sender wrote himself, and the inbound journal
// would record his verdict as the filter's. So the filter signs each message
// with this key and the journal reads a verdict only next to a signature it
// can recompute (internal/milter, FilterSignature).
//
// The file is readable by anyone on the host, like the list files and for the
// same reason: the filter is another user in another container. What the key
// protects is the truth of a monitoring page, against senders on the internet;
// someone with a shell on the host is not who it is kept from.
func FilterKey(dir string) (string, error) {
	path := filepath.Join(dir, FilterKeyFile)
	if raw, err := os.ReadFile(path); err == nil {
		if key := strings.TrimSpace(string(raw)); len(key) >= 32 && !strings.ContainsAny(key, " \t\r\n") {
			return key, nil
		}
		// Empty or cut short: not a key anyone should sign with. Replaced below.
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate the filter key: %w", err)
	}
	key := hex.EncodeToString(buf)
	if err := atomicfile.Write(path, []byte(key+"\n"), 0o644); err != nil {
		return "", err
	}
	return key, nil
}
