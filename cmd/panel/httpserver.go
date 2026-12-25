package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/mixeme/selfpost/internal/app"
	"github.com/mixeme/selfpost/internal/buildinfo"
	"github.com/mixeme/selfpost/internal/dmarc"
	"github.com/mixeme/selfpost/internal/domain"
	"github.com/mixeme/selfpost/internal/inbound"
	"github.com/mixeme/selfpost/internal/postfix"
	"github.com/mixeme/selfpost/internal/store"
	"github.com/mixeme/selfpost/internal/web"
	"github.com/mixeme/selfpost/internal/web/handlers"
)

// mailStack is the panel's domain and application services plus the on-disk
// mail-path adapters they write through.
type mailStack struct {
	Domains        *domain.Service
	Apps           *app.Service
	Inbound        *inbound.Service
	Lists          *inbound.Lists
	DMARC          *dmarc.Service
	pf             *postfix.Postfix
	inboundEnabled bool
	dmarcEnabled   bool
	// dmarcMessageLimit is DMARC_MESSAGE_SIZE_LIMIT, the size Postfix refuses
	// on port 25; the ingest refuses at the same size (RV-M10).
	dmarcMessageLimit int64
}

func newMailStack(cfg config, st *store.Store) *mailStack {
	pf := postfix.New(cfg.postfixDir)
	apps := app.NewService(st, app.NewSASLDB(cfg.saslDBPath, cfg.saslRealm), pf)
	domains := domain.NewService(st, domain.NewKeys(cfg.dkimDir), apps, cfg.dkimSelectorDef)
	// The panel's notifications are sent as postmaster@ the server's own name,
	// and signed as it.
	domains.SetServerName(cfg.hostname)
	lists := inbound.NewLists(st, cfg.antispamDir)
	inb := inbound.NewService(st, pf, lists)
	dmarcSvc := dmarc.NewService(st, pf, cfg.hostname, cfg.dmarcEnabled)
	return &mailStack{
		Domains: domains, Apps: apps, Inbound: inb, DMARC: dmarcSvc,
		Lists: lists,
		pf:    pf, inboundEnabled: cfg.inboundEnabled, dmarcEnabled: cfg.dmarcEnabled,
		dmarcMessageLimit: cfg.dmarcMessageLimit,
	}
}

// resyncSteps is the one sequence that rebuilds everything the mail path
// reads. The two callers that need it - the first boot after a restore
// (Resync) and Health's Reload configuration (handlers.Config.ReloadSteps) -
// take it from here instead of writing it twice: the two copies had already
// drifted before 2.5.4 (review 2026-12-22, § Architecture, item 2). The order
// is the mail path's: the selector table, then Postfix's sender map, then the
// relay maps and the filter lists, then the DMARC maps.
//
// The steps follow the environment: the inbound ones only with the relay on,
// the DMARC one only with reports on.
func (m *mailStack) resyncSteps() []handlers.RebuildStep {
	steps := []handlers.RebuildStep{
		{Name: "the DKIM selector table", Run: m.Domains.Resync},
		{Name: "the sender map", Run: m.Apps.Resync},
	}
	if m.inboundEnabled {
		steps = append(steps,
			handlers.RebuildStep{Name: "the inbound relay maps", Run: m.Inbound.Resync},
			// The filter's configuration names all six list files; they exist
			// from the first start, empty until an entry is added.
			handlers.RebuildStep{Name: "the filter lists", Run: m.Lists.Sync},
		)
	}
	if m.dmarcEnabled {
		steps = append(steps, handlers.RebuildStep{Name: "the DMARC report maps", Run: m.DMARC.Resync})
	}
	return steps
}

// Resync runs every step, and stops at the first failure, naming it.
// Postfix's reload is the caller's (each rebuild asks it itself when a file
// changed; the Reload button asks it after its last step so that whatever is
// on disk is re-read).
func (m *mailStack) Resync() error {
	for _, s := range m.resyncSteps() {
		if err := s.Run(); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

func (m *mailStack) skipReloadForTest() {
	m.pf.SetReloadHook(func() error { return nil })
}

// newPanel wires the panel's services over the shared database handle and
// builds the HTTP application from cfg. It is the composition of the panel as
// the environment describes it, with nothing bound to a port yet.
func newPanel(cfg config, st *store.Store, ms *mailStack) (*web.Server, error) {
	// postfix-config.sh has already run (entrypoint). postconf -h is the
	// effective config, including a manual override; the panel keeps this
	// snapshot for the process lifetime (architecture.md). Postfix 3.10.13,
	// postconf(1): without -d or -n it shows main.cf's value or the default,
	// and -h drops the "name = " label; values are not $-expanded without -x.
	retryPolicy := postfix.LoadRetryPolicy()
	return web.New(st, ms.Domains, ms.Apps, ms.Inbound, ms.Lists, ms.DMARC, web.Config{
		Hostname:                   cfg.hostname,
		CookieSecure:               cfg.cookieSecure,
		SubmissionEnabled:          cfg.submissionEnabled,
		MailLogPath:                cfg.mailLog,
		DataDir:                    cfg.dataDir,
		DBPath:                     cfg.dbPath,
		DeployRoot:                 cfg.deployRoot,
		Version:                    buildinfo.Version,
		TrustedProxyCIDRs:          cfg.trustedProxies,
		TLSCertFile:                cfg.tlsCertFile,
		TLSServedCertFile:          cfg.tlsServedCert.Path,
		SMTPBanner:                 cfg.smtpBanner,
		TimeZone:                   cfg.timeZone,
		TLSReloadInterval:          cfg.tlsReloadInterval,
		SignSocket:                 cfg.signSocket,
		SignLocalSocket:            cfg.signLocalSocket,
		JournalSocket:              cfg.journalSocket,
		InboundJournalSocket:       cfg.inboundJournalSocket,
		SenderSocket:               cfg.senderSocket,
		SessionIdleDays:            cfg.sessionIdleDays,
		DNSResolvers:               cfg.dnsResolvers,
		Updates:                    cfg.updates,
		RateLimitMessagesPerIP:     cfg.rateLimitMessagesPerIP,
		RateLimitWindowSeconds:     cfg.rateLimitWindowSeconds,
		RetryPolicy:                retryPolicy,
		InboundEnabled:             cfg.inboundEnabled,
		InboundAntispamMilter:      cfg.inboundAntispamMilter,
		InboundAntispamAction:      cfg.inboundAntispamAction,
		DMARCEnabled:               cfg.dmarcEnabled,
		SendLogRetentionEnvDefault: cfg.retentionDays,

		InboundSpamLogRetentionEnvDefault: cfg.inboundSpamLogRetentionDays,
		// The Reload configuration button runs this stack's own sequence, the
		// same one Resync does: one list, not two that can drift.
		ReloadSteps: ms.resyncSteps(),
	}, cfg.setupTokenPath)
}

// newHTTPServer bounds what a client may hold the panel's server for (audit
// 2026-10-12, L14): the request with its body - a form, or a domain export
// of 1 MiB at most - in 30 s; the answer in 60 s, the slowest page being one
// that asks DNS; an idle kept-alive connection 2 min. The full backup moves
// its own write deadline to two hours: it streams for as long as the archive
// takes (handlers.HandleBackup). net/http, Go 1.27: ReadTimeout covers the
// header and the body, WriteTimeout runs from the end of the header's read
// to the end of the response's write, IdleTimeout is the wait for the next
// request on a kept-alive connection.
func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// The net/http default is 1 MiB of header. Every form the panel serves
		// posts a handful of fields; the largest legal request is a domain
		// import read from a file, whose size the handler bounds itself. A
		// stranger with a megabyte of header got a slow parse and an
		// Origin/Host line of that size into the log on a cross-origin
		// refusal (review 2026-12-22, the low findings, "Authentication").
		MaxHeaderBytes: 64 << 10,
	}
}

// serveHTTP runs the control-panel HTTP server until ctx is cancelled, using
// the database handle shared by all roles: setup, login and the authenticated
// panel surface (security.md).
func serveHTTP(ctx context.Context, cfg config, st *store.Store, ms *mailStack) error {
	srvApp, err := newPanel(cfg, st, ms)
	if err != nil {
		return err
	}
	if err := srvApp.Start(); err != nil {
		return err
	}

	srv := newHTTPServer(cfg.httpAddr, srvApp.Handler())

	// Shut the server down cleanly when the process is asked to stop.
	shutDown := make(chan struct{})
	go func() {
		defer close(shutDown)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("http panel listening on %s", cfg.httpAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// ListenAndServe returns at the stop, before its requests have
	// (net/http, Server.Shutdown); Shutdown returns once they have. The links
	// they mail after their answers go on after that, and end before the
	// database closes.
	<-shutDown
	drainCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srvApp.Drain(drainCtx)
	return nil
}
