// Package auth implements the panel's login sessions, one-time setup flow,
// and authentication middleware.
package auth

import (
	"context"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mixeme/selfpost/internal/store"
	"github.com/mixeme/selfpost/internal/web/view"
)

// Config holds auth-specific panel configuration.
type Config struct {
	CookieSecure      bool
	Hostname          string
	SessionIdleDays   int
	TrustedProxyCIDRs []*net.IPNet
}

// Module handles login, logout, setup, and session middleware.
type Module struct {
	store    *store.Store
	cfg      Config
	view     *view.Engine
	sessions *sessionStore
	setup    *setupManager

	// loginLimiter counts failed sign-ins per address and username,
	// loginAddrLimiter per address alone at ten times that; setupLimiter
	// counts setup requests per address. The per-name bucket is one a
	// stranger behind the same proxy cannot fill for everyone; the address
	// buckets he can spend for everyone while the proxy is unnamed - an
	// accepted risk (security.md, review 2026-12-22 RV-H1).
	loginLimiter     *rateLimiter
	loginAddrLimiter *rateLimiter
	setupLimiter     *rateLimiter
	passwordLimiter  *rateLimiter
	// resetLimiter counts the requests for a reset link per address and
	// username, resetAddrLimiter per address alone; linkLimiter the requests
	// a link's page gets per link, linkAddrLimiter per address at a high
	// ceiling; mailLimiter the links mailed to one user's address (links.go).
	resetLimiter     *rateLimiter
	resetAddrLimiter *rateLimiter
	linkLimiter      *rateLimiter
	linkAddrLimiter  *rateLimiter
	mailLimiter      *rateLimiter
	// resetDayLimiter counts the reset links mailed to one account in a
	// day, resetNoticeLimiter the one notice that further requests are
	// ignored (links.go, sendReset).
	resetDayLimiter    *rateLimiter
	resetNoticeLimiter *rateLimiter
	// recheckLimiter counts the DNS re-checks a user forces (AllowDNSRecheck).
	recheckLimiter *rateLimiter
	// upstreamTestLimiter counts the Inbound upstream connection tests a user
	// asks for (AllowUpstreamTest); each may open one outbound TCP/TLS session.
	upstreamTestLimiter *rateLimiter

	proxyWatch proxyWatch
	refusals   *refusalLog
	mailer     Mailer
	// mailing counts the links being mailed after their answer, so a stop
	// waits for them (Wait) before the database closes.
	mailing sync.WaitGroup
	// mailCtx ends the mail a stop gives up on: cancelled by stopMail at Stop,
	// after Drain's budget has run out, so a sendmail in progress is killed
	// rather than left running (review 2026-12-22, RV-M13).
	mailCtx  context.Context
	stopMail context.CancelFunc
	// sweeperStop ends the limiters' ticker goroutines (Stop). The sweepers
	// are the only goroutines in the tree with no reason of their own to end
	// — the process's life is theirs — but the stop exists so a test that
	// builds many modules does not quietly accumulate them (review
	// 2026-11-05, FT10).
	sweeperStop    chan struct{}
	stopSweepers   sync.Once
	trustedProxies []*net.IPNet
}

// New builds the auth module. setupTokenPath is where the current setup token
// is mirrored on disk (security.md).
func New(st *store.Store, cfg Config, v *view.Engine, setupTokenPath string) *Module {
	idleDays := cfg.SessionIdleDays
	if idleDays <= 0 {
		idleDays = 7
	}
	mailCtx, cancelMail := context.WithCancel(context.Background())
	m := &Module{
		store:            st,
		cfg:              cfg,
		view:             v,
		sessions:         newSessionStore(st, time.Duration(idleDays)*24*time.Hour),
		mailCtx:          mailCtx,
		stopMail:         cancelMail,
		setupLimiter:     newRateLimiter(10, time.Minute),
		loginLimiter:     newRateLimiter(10, 15*time.Minute),
		loginAddrLimiter: newRateLimiter(100, 15*time.Minute),
		// The Account form's current-password check has a bucket of its
		// own, per user: ten wrong guesses there used to lock the address
		// out of signing in (audit 2026-10-12, L15), and the one guessing
		// is whoever holds that user's session, wherever from.
		passwordLimiter:  newRateLimiter(10, 15*time.Minute),
		resetLimiter:     newRateLimiter(5, 15*time.Minute),
		resetAddrLimiter: newRateLimiter(50, 15*time.Minute),
		linkLimiter:      newRateLimiter(30, 15*time.Minute),
		linkAddrLimiter:  newRateLimiter(300, 15*time.Minute),
		refusals:         newRefusalLog(),
		// Five links an hour to one address, of either kind: three resets
		// asked for and a couple of confirmations is ordinary use, a mailbox
		// full of them is not.
		mailLimiter: newRateLimiter(5, time.Hour),
		// Five reset links a day to one account, then one notice and
		// silence for the rest of the day (security audit 2026-10-17, A3).
		resetDayLimiter:     newRateLimiter(resetsPerDay, 24*time.Hour),
		resetNoticeLimiter:  newRateLimiter(1, 24*time.Hour),
		recheckLimiter:      newRateLimiter(20, 15*time.Minute),
		upstreamTestLimiter: newRateLimiter(20, 15*time.Minute),
		trustedProxies:      cfg.TrustedProxyCIDRs,
	}
	m.sweeperStop = make(chan struct{})
	m.setupLimiter.startSweeper(m.sweeperStop)
	m.loginLimiter.startSweeper(m.sweeperStop)
	m.loginAddrLimiter.startSweeper(m.sweeperStop)
	m.resetAddrLimiter.startSweeper(m.sweeperStop)
	m.linkAddrLimiter.startSweeper(m.sweeperStop)
	m.refusals.limiter.startSweeper(m.sweeperStop)
	m.passwordLimiter.startSweeper(m.sweeperStop)
	m.resetLimiter.startSweeper(m.sweeperStop)
	m.linkLimiter.startSweeper(m.sweeperStop)
	m.mailLimiter.startSweeper(m.sweeperStop)
	m.resetDayLimiter.startSweeper(m.sweeperStop)
	m.resetNoticeLimiter.startSweeper(m.sweeperStop)
	m.recheckLimiter.startSweeper(m.sweeperStop)
	m.upstreamTestLimiter.startSweeper(m.sweeperStop)
	// Made now rather than at the first unknown name, which would otherwise
	// pay for two bcrypt runs (review of audit stage 4).
	go noSuchUserHash()
	m.setup = newSetupManager(st, cfg.Hostname, setupTokenPath)
	return m
}

// Stop ends the limiters' sweeper goroutines. The panel runs one module for
// the process's life and never calls this but at the stop; it exists so a test
// that builds many modules ends their tickers with the test instead of
// accumulating goroutines for the rest of the binary's run (review 2026-11-05,
// FT10). Safe to call more than once.
//
// It also cancels the mail a link send is still doing: Drain waits for it first
// and gives up at its own budget, and this is what makes that give-up real
// instead of leaving a sendmail running to be killed (review 2026-12-22,
// RV-M13).
func (m *Module) Stop() {
	m.stopSweepers.Do(func() {
		close(m.sweeperStop)
		m.stopMail()
	})
}

// Bootstrap runs once at startup. If setup is not complete it mints and
// announces the first setup token (security.md).
func (m *Module) Bootstrap() error {
	return m.setup.bootstrap()
}

// AllowPasswordChange reports whether another current-password check on the
// Account form is within the user's rate limit (security.md).
func (m *Module) AllowPasswordChange(userID int64) bool {
	return m.passwordLimiter.Allow("user:" + strconv.FormatInt(userID, 10))
}

// AllowDNSRecheck is whether a user may make the DNS checks again, past the
// five-minute cache: each re-check is up to fourteen resolver queries, and a
// domain user could press it without end (security audit 2026-10-17, M9).
// Twenty in fifteen minutes per user.
func (m *Module) AllowDNSRecheck(userID int64) bool {
	return m.recheckLimiter.Allow("user:" + strconv.FormatInt(userID, 10))
}

// AllowUpstreamTest is whether a user may run another Inbound upstream
// connection test: unlike a cached DNS check each one opens a real TCP/TLS
// connection to a host of the user's choice. Twenty in fifteen minutes per
// user, in its own bucket so testing never eats the DNS re-check allowance.
func (m *Module) AllowUpstreamTest(userID int64) bool {
	return m.upstreamTestLimiter.Allow("user:" + strconv.FormatInt(userID, 10))
}

// PasswordCheckPassed gives back the attempt AllowPasswordChange took for a
// check that found the right password: only wrong guesses count, so an
// administrator who adds ten users in a quarter of an hour is not locked out
// of the next backup (review of audit 2026-10-17 stage 0).
func (m *Module) PasswordCheckPassed(userID int64) {
	m.passwordLimiter.Refund("user:" + strconv.FormatInt(userID, 10))
}

// SessionToken returns the session token the request carries, if exactly one
// cookie of that name is present.
func (m *Module) SessionToken(r *http.Request) (string, bool) {
	return m.sessionToken(r)
}

// DestroyOtherSessions invalidates every session of the user except keep.
func (m *Module) DestroyOtherSessions(userID int64, keep string) {
	m.sessions.DestroyOthers(userID, keep)
}

// ChangePassword sets the user's password and, in the same transaction, ends
// every session (the one making the change gets a new token, returned to be
// set as the cookie) and every reset link: a stolen copy of the old cookie
// stops at once, not at the end of its sliding lifetime (review 2026-12-22,
// RV-M1, RV-M2).
func (m *Module) ChangePassword(userID int64, passwordHash string) (string, error) {
	token := randomToken(32)
	err := m.store.ChangePassword(userID, passwordHash, hashToken(token), time.Now().Add(m.sessions.IDLE()))
	if err != nil {
		return "", err
	}
	return token, nil
}

// SetSessionCookie hands the browser a session cookie, after ChangePassword.
func (m *Module) SetSessionCookie(w http.ResponseWriter, token string) {
	m.setSessionCookie(w, token)
}

// DestroyUserSessions invalidates every session of the user.
func (m *Module) DestroyUserSessions(userID int64) {
	m.sessions.DestroyAll(userID)
}

func logf(format string, args ...any) {
	log.Printf(format, args...)
}

// clientIP extracts the peer IP for rate-limiting. By default it is the
// transport peer (RemoteAddr), which cannot be spoofed. If RemoteAddr matches
// one of trustedProxies, the last entry of X-Forwarded-For is used instead —
// that is the address the trusted proxy itself appended, so a client can't
// forge it by sending its own XFF header.
func clientIP(r *http.Request, trustedProxies []*net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}

	if len(trustedProxies) > 0 {
		if peer := net.ParseIP(host); peer != nil && ipInAny(peer, trustedProxies) {
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
					return ip.String()
				}
			}
		}
	}

	return host
}

// SeenAddress is how the panel sees a request's address, for Health: the
// address it counts sign-ins against (Client), the transport peer (Peer),
// and whether Client came from X-Forwarded-For (FromHeader) or the header
// was there and left unread because the peer is not a trusted proxy
// (HeaderIgnored) - the case where every visitor shares the proxy's address
// and one sign-in limit.
type SeenAddress struct {
	Client        string
	Peer          string
	FromHeader    bool
	HeaderIgnored bool
}

// Seen reads a request's address as clientIP does.
func (m *Module) Seen(r *http.Request) SeenAddress {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	s := SeenAddress{Client: clientIP(r, m.trustedProxies), Peer: peer}
	hasHeader := r.Header.Get("X-Forwarded-For") != ""
	s.FromHeader = hasHeader && s.Client != peer
	s.HeaderIgnored = hasHeader && !s.FromHeader
	return s
}

func ipInAny(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
