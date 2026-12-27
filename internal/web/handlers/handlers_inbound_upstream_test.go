package handlers

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixeme/selfpost/internal/store"
	"github.com/mixeme/selfpost/internal/web/auth"
)

// plainSMTPServer is a minimal real TCP SMTP server for none-mode checks:
// 220 banner, 250 EHLO, 221 QUIT (composed fixture per RFC 5321).
func plainSMTPServer(t *testing.T) (host, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = c.Write([]byte("220 mx.test ESMTP ready\r\n"))
				br := bufio.NewReader(c)
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.ToUpper(strings.Fields(line)[0])
					switch cmd {
					case "EHLO":
						_, _ = c.Write([]byte("250-mx.test\r\n250 OK\r\n"))
					case "QUIT":
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 OK\r\n"))
					}
				}
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(ln.Addr().String())
	return h, p
}

func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	return p
}

func TestHandleInboundUpstreamTestChecksUnsavedAndSavesNothing(t *testing.T) {
	h, st := inboundHandlers(t)
	d, err := st.AddInboundDomain("lists.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.inbound.SetTransport(d.ID, "mx.internal", "2525", "encrypt"); err != nil {
		t.Fatal(err)
	}
	id := itoa(d.ID)
	base := "/inbound/domains/" + id

	body := inboundCall(h, http.MethodGet, base, nil, globalPrincipal).Body.String()
	has(t, "page with test button", body, `formaction="`+base+`/upstream/test"`, `<i class="ti ti-plug"></i>Test connection`)

	smtpHost, smtpPort := plainSMTPServer(t)
	before, err := st.GetInboundDomain(d.ID)
	if err != nil {
		t.Fatal(err)
	}

	rec := inboundCall(h, http.MethodPost, base+"/upstream/test", url.Values{
		"host": {smtpHost}, "port": {smtpPort}, "tls_mode": {"none"},
	}, globalPrincipal)
	if rec.Code != http.StatusOK {
		t.Fatalf("test unsaved upstream = %d: %s", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	has(t, "successful test result in upstream box", got,
		`name="host" value="`+smtpHost+`"`, `name="port" inputmode="numeric" value="`+smtpPort+`"`,
		`<option value="none" selected>Off</option>`,
		`<div class="notification is-success is-light">`, `<strong>Connection OK</strong> — `+smtpHost+`:`+smtpPort,
		// The page lead still describes what is saved, not the unsaved test.
		`handed to <span class="sp-mono">mx.internal:2525</span>`)
	if idxNotif, idxTLS := strings.Index(got, `class="notification is-success`), strings.Index(got, `name="tls_mode"`); idxNotif < idxTLS {
		t.Error("the result notification is not inside the Upstream form below TLS")
	}

	after, err := st.GetInboundDomain(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Host != before.Host || after.Port != before.Port || after.TLSMode != before.TLSMode {
		t.Errorf("test changed the saved upstream: before %+v, after %+v", before, after)
	}

	// A failed check keeps what was typed and says why, also unsaved.
	deadPort := closedPort(t)
	rec = inboundCall(h, http.MethodPost, base+"/upstream/test", url.Values{
		"host": {"127.0.0.1"}, "port": {deadPort}, "tls_mode": {"may"},
	}, globalPrincipal)
	got = rec.Body.String()
	has(t, "failed test result", got,
		`name="port" inputmode="numeric" value="`+deadPort+`"`, `<option value="may" selected>Opportunistic</option>`,
		`<div class="notification is-danger is-light">`, `<strong>Connection failed</strong>`, `Nothing saved.`)

	// Invalid input is refused by the same validation as Save and stays visible.
	rec = inboundCall(h, http.MethodPost, base+"/upstream/test", url.Values{
		"host": {smtpHost}, "port": {"99999"}, "tls_mode": {"none"},
	}, globalPrincipal)
	has(t, "invalid port test", rec.Body.String(),
		`value="99999"`, `<div class="notification is-danger is-light">`, `port must be between 1 and 65535`)

	// Verified TLS by address is refused just like saving it.
	rec = inboundCall(h, http.MethodPost, base+"/upstream/test", url.Values{
		"host": {smtpHost}, "port": {smtpPort}, "tls_mode": {"secure"},
	}, globalPrincipal)
	has(t, "secure by IP", rec.Body.String(), `give the upstream by name, not by address`)

	// Unparseable form body is a 400 with the error in the box, not a panic.
	req := httptest.NewRequest(http.MethodPost, base+"/upstream/test", strings.NewReader("host=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", id)
	req = auth.RequestWithPrincipal(req, globalPrincipal)
	rec2 := httptest.NewRecorder()
	h.HandleInboundUpstreamTest(rec2, req)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("bad form encoding = %d, want 400", rec2.Code)
	}
	has(t, "bad form body", rec2.Body.String(), `Invalid form submission.`)
}

func TestHandleInboundUpstreamTestAccessAndLimit(t *testing.T) {
	h, st := inboundHandlers(t)
	d, err := st.AddInboundDomain("lists.example.com")
	if err != nil {
		t.Fatal(err)
	}
	id := itoa(d.ID)
	otherDom, err := st.AddInboundDomain("other.example.com")
	if err != nil {
		t.Fatal(err)
	}
	stranger := userWith(t, st, "other", store.RoleDomain, store.Reach{InboundDomainIDs: []int64{otherDom.ID}})
	if rec := inboundCall(h, http.MethodPost, "/inbound/domains/"+id+"/upstream/test", url.Values{
		"host": {"127.0.0.1"}, "port": {"1"}, "tls_mode": {"none"},
	}, stranger); rec.Code != http.StatusNotFound {
		t.Fatalf("unassigned domain user test = %d, want 404", rec.Code)
	}

	// A user past the per-user allowance gets the red box and no probe runs.
	a := auth.New(h.store, auth.Config{Hostname: "mail.example.org"}, h.view, filepath.Join(t.TempDir(), "setup-token"))
	t.Cleanup(a.Stop)
	h.auth = a
	owner := userWith(t, st, "owner", store.RoleDomain, store.Reach{InboundDomainIDs: []int64{d.ID}})
	form := url.Values{"host": {"127.0.0.1"}, "port": {closedPort(t)}, "tls_mode": {"none"}}
	for i := 0; i < 20; i++ {
		if rec := inboundCall(h, http.MethodPost, "/inbound/domains/"+id+"/upstream/test", form, owner); rec.Code != http.StatusOK {
			t.Fatalf("allowed test %d = %d", i+1, rec.Code)
		}
	}
	rec := inboundCall(h, http.MethodPost, "/inbound/domains/"+id+"/upstream/test", form, owner)
	has(t, "rate-limited test", rec.Body.String(), `Too many connection checks`, `value="`+form.Get("port")+`"`)
	// A global admin's own bucket is separate from the domain user's.
	if rec := inboundCall(h, http.MethodPost, "/inbound/domains/"+id+"/upstream/test", form, globalPrincipal); strings.Contains(rec.Body.String(), `Too many connection checks`) {
		t.Error("one user's limit blocked another user")
	}
}
