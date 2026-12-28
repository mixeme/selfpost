// Package dnscheck performs the read-only DNS lookups behind the panel's
// deliverability checks: forward-confirmed reverse DNS (FCrDNS) for the
// server's own hostname, and the DKIM/SPF/DMARC records published for each
// sending domain.
//
// Every lookup is bounded by a timeout and results are cached, because DNS is
// the one part of the status page that talks to the network: a slow or dead
// resolver must degrade a single card to "could not check", never hang the
// page. Nothing here changes state — the panel only reports what the world can
// see about this server.
package dnscheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/mixeme/selfpost/internal/health"
)

const (
	// lookupTimeout bounds all the lookups of a single check together, so a
	// dead resolver costs one wait and not one per record type.
	lookupTimeout = 5 * time.Second
	// serverTTL/domainTTL are how long a cached result stays fresh. The
	// server's own hostname/PTR is cheap and rarely changes; a domain's
	// records are three lookups, and the operator has just published them, so
	// a few minutes plus an explicit Re-check button is the right trade.
	serverTTL = time.Minute
	domainTTL = 5 * time.Minute
)

// Result is the outcome of one published-record check.
type Result struct {
	Status health.Status
	// Detail is a full sentence for the operator: what was found and, when
	// something is wrong, what to do about it.
	Detail string
	// Records is what was actually found in DNS, shown verbatim so the
	// operator can compare it with what they published.
	Records []string

	// InboundMX role fields (only InboundMX fills them): MXRole is "primary"
	// when an MX pointing at this server has the lowest preference published
	// for the domain (alone or tied), "backup" when a lower number belongs to
	// another MX, and "" when no MX points at this server. MXSelfPref is this
	// server's lowest preference among its own MX records, MXMinPref the
	// domain's lowest preference overall, and MXPrimary one lowest-preference
	// record as "pref host." (what ValueHelp cites when this server is backup).
	MXRole     string
	MXSelfPref uint16
	MXMinPref  uint16
	MXPrimary  string
}

// Server is the state of the server's own name in DNS: the addresses
// SELFPOST_HOSTNAME resolves to, and whether their PTR records point back at
// it. Receiving servers weigh this heavily, so a mismatch is an error.
type Server struct {
	Hostname  string
	IPs       []string // forward-resolved addresses, reused for the SPF check
	PTR       Result
	CheckedAt time.Time
}

// Domain is the published-DNS state of one sending domain.
type Domain struct {
	Name            string
	DKIM            Result
	SPF             Result
	DMARC           Result
	DMARCReportAuth Result // zero when external rua= is not used
	Overall         health.Status
	CheckedAt       time.Time
}

// Query describes the domain to check. ExpectedDKIM is the TXT value the panel
// tells the operator to publish (domain.DKIMRecord.Value), so the check
// compares DNS against the key this server actually signs with. Hostname and
// ServerIPs identify this server and come from a preceding Server check.
type Query struct {
	Name             string
	Selector         string
	ExpectedDKIM     string
	Hostname         string
	ServerIPs        []string
	DMARCReportEmail string // resolved rua= destination; empty = policy-only template
}

// resolver is the slice of *net.Resolver this package uses, as an interface so
// tests can drive the checks without touching the network.
type resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// Checker runs the checks and caches their results. The zero value is not
// usable; call New.
type Checker struct {
	resolver  resolver
	timeout   time.Duration
	serverTTL time.Duration
	domainTTL time.Duration

	mu      sync.Mutex
	servers map[string]cached[Server]
	domains map[string]cached[Domain]
	inbound map[string]cached[Result]
	mail    map[string]cached[Mail]
}

type cached[T any] struct {
	value   T
	expires time.Time
}

// New returns a Checker querying the given recursive resolvers (empty means
// DefaultResolvers) with the package's default timeout and cache lifetimes.
// The lookups deliberately bypass the system resolver — see externalResolver.
func New(resolvers []string) *Checker {
	return newChecker(newExternalResolver(resolvers), lookupTimeout, serverTTL, domainTTL)
}

func newChecker(r resolver, timeout, srvTTL, domTTL time.Duration) *Checker {
	return &Checker{
		resolver:  r,
		timeout:   timeout,
		serverTTL: srvTTL,
		domainTTL: domTTL,
		servers:   make(map[string]cached[Server]),
		domains:   make(map[string]cached[Domain]),
		inbound:   make(map[string]cached[Result]),
		mail:      make(map[string]cached[Mail]),
	}
}

// Server checks the server's own hostname. force skips the cache, for the
// Re-check button.
func (c *Checker) Server(hostname string, force bool) Server {
	if !force {
		c.mu.Lock()
		entry, ok := c.servers[hostname]
		c.mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			return entry.value
		}
	}

	// Uncached lookups here and below deliberately do not inherit the HTTP
	// request's context: each is bounded by c.timeout, and its answer fills the
	// cache for the next caller even if this caller goes away.
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	srv := c.checkServer(ctx, hostname)

	c.mu.Lock()
	// A lookup the resolvers did not answer finds no addresses; the server
	// still has the ones the last answer gave, and the SPF check of a domain
	// asks for them - without them it went Unknown in the same minute
	// (audit 2026-10-12, M15).
	if len(srv.IPs) == 0 && srv.PTR.Status == health.StatusUnknown {
		if prev, ok := c.servers[hostname]; ok {
			srv.IPs = prev.value.IPs
		}
	}
	c.servers[hostname] = cached[Server]{value: srv, expires: srv.CheckedAt.Add(c.serverTTL)}
	c.mu.Unlock()
	return srv
}

// Domain checks one sending domain's published records. force skips the cache,
// for the Re-check button on the domain page.
func (c *Checker) Domain(q Query, force bool) Domain {
	if !force {
		c.mu.Lock()
		entry, ok := c.domains[q.Name]
		c.mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			return entry.value
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	d := c.checkDomain(ctx, q)

	c.mu.Lock()
	c.domains[q.Name] = cached[Domain]{value: d, expires: d.CheckedAt.Add(c.domainTTL)}
	c.mu.Unlock()
	return d
}

// Mail is the published-DNS state of the server's own name as a sender: the
// panel's notifications go out from postmaster@ the hostname, signed with a
// key of that name.
type Mail struct {
	Name      string
	DKIM      Result
	SPF       Result
	DMARC     Result
	Overall   health.Status
	CheckedAt time.Time
}

// ServerMailSPF is the SPF record to publish for the server's own name: its
// address record is the one sender.
const ServerMailSPF = "v=spf1 a -all"

// ServerMailDMARC is the DMARC record to publish for the server's own name
// (server-dmarc-hint; security audit 2026-10-17, S3). Only the panel sends as
// that name - from postmaster@ it, signed with the name's own key, from the
// address its SPF names - so every genuine message aligns and reject costs
// nothing; without a record a receiver does not refuse mail forged in the
// server's name, a false password-reset message among it.
const ServerMailDMARC = "v=DMARC1; p=reject"

// ServerMail checks the DKIM, SPF and DMARC records of the server's own name.
// q is as for a domain, with Name the hostname. Cached like a domain; force
// skips the cache.
func (c *Checker) ServerMail(q Query, force bool) Mail {
	key := "\x00mail\x00" + q.Name
	if !force {
		c.mu.Lock()
		entry, ok := c.mail[key]
		c.mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			return entry.value
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	m := Mail{Name: q.Name, CheckedAt: time.Now()}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); m.DKIM = c.checkDKIM(ctx, q) }()
	go func() { defer wg.Done(); m.SPF = c.checkSPF(ctx, q) }()
	go func() { defer wg.Done(); m.DMARC = c.checkServerDMARC(ctx, q.Name) }()
	wg.Wait()
	// checkSPF words a missing record for a sending domain; for the server's
	// own name the record to publish is a different one.
	if m.SPF.Status == health.StatusError && len(m.SPF.Records) == 0 {
		m.SPF.Detail = fmt.Sprintf("No SPF record is published for %s. Publish the TXT record %q - without it a receiver has nothing authorising this server to send as its own name.", q.Name, ServerMailSPF) + justPublished
	}
	m.Overall = health.Worst(m.DKIM.Status, m.SPF.Status, m.DMARC.Status)

	c.mu.Lock()
	c.mail[key] = cached[Mail]{value: m, expires: m.CheckedAt.Add(c.domainTTL)}
	c.mu.Unlock()
	return m
}

// Forget drops a domain's cached results, so the next page view re-checks
// them. Used when a domain is removed or re-imported.
//
// The inbound cache is keyed by name and hostname together (the same domain
// forwarded to this server by name may be asked about another hostname
// elsewhere), so it is dropped by prefix: deleting the bare name left every
// inbound result in place, and a re-imported domain answered from before its
// deletion (review 2026-12-22, the low findings: dnscheck.Forget does not
// clear the InboundMX cache). The server's own name's mail check is keyed
// separately and has no domain to forget; a re-check forces it.
func (c *Checker) Forget(domainName string) {
	prefix := domainName + "\x00"
	c.mu.Lock()
	delete(c.domains, domainName)
	for k := range c.inbound {
		if strings.HasPrefix(k, prefix) {
			delete(c.inbound, k)
		}
	}
	c.mu.Unlock()
}

// InboundMX reports whether any MX for name points at this server's hostname
// (the inbound-relay check) and which role that MX plays by preference: lowest
// number (alone or tied) is primary, a higher number is backup (RFC 5321 § 5.1).
// Other MX values are not an error either way. force skips the cache.
func (c *Checker) InboundMX(name, hostname string, force bool) Result {
	key := name + "\x00" + hostname
	if !force {
		c.mu.Lock()
		entry, ok := c.inbound[key]
		c.mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			return entry.value
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	result := c.checkInboundMX(ctx, name, hostname)

	c.mu.Lock()
	c.inbound[key] = cached[Result]{value: result, expires: time.Now().Add(c.domainTTL)}
	c.mu.Unlock()
	return result
}

// InboundMXCheckedAt is when the MX of name was last looked up for
// hostname, zero when it has not been: the cache is filled when it is, and
// keeps the result domainTTL.
func (c *Checker) InboundMXCheckedAt(name, hostname string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.inbound[name+"\x00"+hostname]
	if !ok {
		return time.Time{}
	}
	return entry.expires.Add(-c.domainTTL)
}

func (c *Checker) checkInboundMX(ctx context.Context, name, hostname string) Result {
	mxs, err := c.resolver.LookupMX(ctx, name)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return Result{
				Status: health.StatusError,
				Detail: fmt.Sprintf("No MX record is published at %s. Publish an MX pointing at %s — until then the internet will not deliver here.", name, hostname),
			}
		}
		return lookupFailed("the MX record", err)
	}
	if len(mxs) == 0 {
		return Result{
			Status: health.StatusError,
			Detail: fmt.Sprintf("No MX record is published at %s. Publish an MX pointing at %s — until then the internet will not deliver here.", name, hostname),
		}
	}

	want := normalizeName(hostname)
	var records []string
	var minPref, selfMinPref uint16
	var minHost string
	var haveMin, selfMatched bool
	for _, mx := range mxs {
		host := normalizeName(mx.Host)
		records = append(records, fmt.Sprintf("%d %s.", mx.Pref, host))
		if !haveMin || mx.Pref < minPref {
			haveMin, minPref, minHost = true, mx.Pref, host
		}
		if host == want {
			if !selfMatched || mx.Pref < selfMinPref {
				selfMinPref = mx.Pref
			}
			selfMatched = true
		}
	}
	if selfMatched {
		role := "primary"
		if selfMinPref > minPref {
			role = "backup"
		}
		return Result{
			Status:     health.StatusOK,
			Detail:     fmt.Sprintf("An MX points at %s (this server). Other MX records are not an error.", hostname),
			Records:    records,
			MXRole:     role,
			MXSelfPref: selfMinPref,
			MXMinPref:  minPref,
			MXPrimary:  fmt.Sprintf("%d %s.", minPref, minHost),
		}
	}
	return Result{
		Status:  health.StatusError,
		Detail:  fmt.Sprintf("No MX points at %s (this server). Publish the record below, or wait for DNS to propagate and Re-check.", hostname),
		Records: records,
	}
}

// checkDomain runs the three record checks concurrently: they are independent,
// and in series three timeouts would stack up into a page that looks hung.
func (c *Checker) checkDomain(ctx context.Context, q Query) Domain {
	d := Domain{Name: q.Name, CheckedAt: time.Now()}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); d.DKIM = c.checkDKIM(ctx, q) }()
	go func() { defer wg.Done(); d.SPF = c.checkSPF(ctx, q) }()
	go func() { defer wg.Done(); d.DMARC = c.checkDMARC(ctx, q) }()
	go func() {
		defer wg.Done()
		hub := EmailDomain(q.DMARCReportEmail)
		if hub != "" && !strings.EqualFold(hub, q.Name) {
			d.DMARCReportAuth = c.checkReportAuth(ctx, q.Name, hub)
		}
	}()
	wg.Wait()
	d.Overall = health.Worst(d.DKIM.Status, d.SPF.Status, d.DMARC.Status, d.DMARCReportAuth.Status)
	return d
}

// lookupTXT wraps the resolver's TXT lookup, separating "the name does not
// exist / has no TXT records" (a finding to report) from "the lookup failed"
// (nothing was learned).
func (c *Checker) lookupTXT(ctx context.Context, name string) (records []string, found bool, err error) {
	txt, err := c.resolver.LookupTXT(ctx, name)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(txt) == 0 {
		return nil, false, nil
	}
	return txt, true, nil
}

// justPublished closes every "no such record" detail. A resolver asked before
// the record existed keeps that answer for the zone's negative-caching time
// (RFC 2308: the smaller of the SOA's TTL and minimum, an hour for many
// zones), and Re-check asks the same resolvers. Measured 2026-10-26: an SPF
// record published minutes after its domain was added still read as missing
// on 1.1.1.1, whose first answer the panel had drawn at the add.
const justPublished = ` Published it a moment ago? A resolver asked before it existed may answer "no record" for up to the zone's negative-caching time, often an hour - Re-check after that.`

// lookupFailed is the shared shape for "the resolver did not answer": unknown,
// not an accusation against the domain's configuration.
func lookupFailed(what string, err error) Result {
	return Result{
		Status: health.StatusUnknown,
		Detail: "Could not check " + what + ": the DNS lookup failed (" + dnsErrorText(err) + "). Try Re-check in a moment.",
	}
}

// dnsErrorText reduces a resolver error to its message, without the internals
// (Go wraps the name and server into the string form).
func dnsErrorText(err error) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return "timed out"
		}
		return dnsErr.Err
	}
	return err.Error()
}

// normalizeName lowercases a DNS name and drops the root label, so a PTR answer
// ("mail.example.com.") compares equal to a configured hostname.
func normalizeName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}
