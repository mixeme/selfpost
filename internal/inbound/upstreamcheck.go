package inbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// upstreamCheckTimeout is the whole budget of one Test connection click:
// TCP connect, greeting, EHLO, STARTTLS handshake and QUIT share it.
const upstreamCheckTimeout = 10 * time.Second

var tlsModeLabels = map[string]string{
	"may": "Opportunistic", "encrypt": "Required", "secure": "Verified", "none": "Off",
}

// CheckUpstream checks the upstream described by the form fields (host, port
// and TLS mode, which need not be saved yet) the way Postfix would use them,
// from the panel's host. It never sends a message (no MAIL FROM, RCPT or DATA),
// never writes maps or the database, and always closes the connection. ok
// says whether mail to this upstream in this TLS mode can flow; the message
// is complete operator-facing text. roots overrides the trusted roots in
// tests; nil means the system pool (on Debian /etc/ssl/certs/ca-certificates.crt,
// the same bundle smtp_tls_CAfile points at in build/postfix-config.sh; Go
// 1.27 crypto/x509/root_linux.go:11 lists that file first).
func CheckUpstream(ctx context.Context, host, portRaw, tlsMode, ehloName string) (ok bool, message string) {
	return checkUpstream(ctx, host, portRaw, tlsMode, ehloName, upstreamCheckTimeout, nil)
}

func checkUpstream(ctx context.Context, host, portRaw, tlsMode, ehloName string, timeout time.Duration, roots *x509.CertPool) (bool, string) {
	host = normalizeHost(host)
	for _, err := range []error{checkHost(host), checkTLSMode(tlsMode)} {
		if err != nil {
			return false, errText(err) + ". Nothing saved."
		}
	}
	port, err := parsePort(portRaw)
	if err != nil {
		return false, errText(err) + ". Nothing saved."
	}
	if err := checkSecureHost(host, tlsMode); err != nil {
		return false, errText(err) + ". Nothing saved."
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	label := tlsModeLabels[tlsMode]

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false, checkFail(addr, label, "could not connect: "+shortErr(err, ctx, timeout))
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	// Go 1.27 net/smtp (src/net/smtp/smtp.go:64, NewClient): reads the 220
	// banner and sets serverName to host; Hello() (line 98) sends EHLO (or
	// HELO if EHLO is refused); Extension("STARTTLS") (line 382) returns
	// whether EHLO advertised STARTTLS; StartTLS (line 154) sends STARTTLS
	// expecting 220, wraps the socket in tls.Client and runs ehlo() over it,
	// which performs the TLS handshake; TLSConnectionState() (line 171)
	// returns its ConnectionState once c.conn is a *tls.Conn.
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return false, checkFail(addr, label, "SMTP greeting failed: "+shortErr(err, ctx, timeout))
	}
	defer c.Close()
	if strings.TrimSpace(ehloName) == "" {
		ehloName = "localhost"
	}
	if err := c.Hello(ehloName); err != nil {
		return false, checkFail(addr, label, "SMTP EHLO failed: "+shortErr(err, ctx, timeout))
	}
	starttlsOffered, _ := c.Extension("STARTTLS")

	switch tlsMode {
	case "none":
		_ = c.Quit()
		note := "."
		if starttlsOffered {
			note = " (STARTTLS offered, not used)."
		}
		return true, fmt.Sprintf("Connection OK — %s · Off: SMTP greeting and EHLO succeeded%s No mail sent; nothing saved.", addr, note)
	case "may":
		// Postfix 3.10.13 README_FILES/TLS_README, Opportunistic TLS
		// (lines 824-841): at "may" mail is sent in clear when STARTTLS is
		// not offered, continues with an untrusted or wrong-name certificate,
		// and retries without TLS when the STARTTLS handshake fails.
		// smtp_tls_protocols defaults to ">=TLSv1" (src/global/mail_params.h:1609
		// DEF_SMTP_TLS_PROTO).
		if !starttlsOffered {
			_ = c.Quit()
			return true, fmt.Sprintf("Connection OK — %s · Opportunistic TLS: STARTTLS is not offered, so mail goes in clear. No mail sent; nothing saved.", addr)
		}
		cfg := &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS10}
		if err := c.StartTLS(cfg); err != nil {
			return true, fmt.Sprintf("Connection OK — %s · Opportunistic TLS: STARTTLS is offered, but the handshake failed (%s); Postfix retries such mail without TLS. No mail sent; nothing saved.", addr, shortErr(err, ctx, timeout))
		}
		state, _ := c.TLSConnectionState()
		_ = c.Quit()
		return true, fmt.Sprintf("Connection OK — %s · Opportunistic TLS: STARTTLS and handshake succeeded (%s). No mail sent; nothing saved.", addr, tls.VersionName(state.Version))
	default: // "encrypt" and "secure"
		// Postfix 3.10.13 TLS_README, Mandatory TLS encryption (lines 865-871)
		// and build/postfix-config.sh (smtp_tls_mandatory_protocols=>=TLSv1.2;
		// Postfix src/global/mail_params.h DEF_SMTP_TLS_PROTO and proto/
		// postconf.proto smtp_tls_mandatory_protocols applies at encrypt and
		// above).
		if !starttlsOffered {
			_ = c.Quit()
			return false, checkFail(addr, label, "the upstream does not offer STARTTLS; mail in this mode would wait in the queue")
		}
		cfg := &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
		if err := c.StartTLS(cfg); err != nil {
			return false, checkFail(addr, label, "STARTTLS handshake failed: "+shortErr(err, ctx, timeout))
		}
		state, ok := c.TLSConnectionState()
		if !ok || len(state.PeerCertificates) == 0 {
			return false, checkFail(addr, label, "STARTTLS did not establish a TLS connection")
		}
		if tlsMode == "secure" {
			if roots == nil {
				roots, err = x509.SystemCertPool()
				if err != nil {
					return false, checkFail(addr, label, "could not load the trusted CA certificates")
				}
			}
			if err := verifySecureCertificate(state, host, roots); err != nil {
				return false, checkFail(addr, label, errText(err))
			}
			_ = c.Quit()
			return true, fmt.Sprintf("Connection OK — %s · Verified TLS: %s, certificate valid until %s. No mail sent; nothing saved.",
				addr, tls.VersionName(state.Version), state.PeerCertificates[0].NotAfter.UTC().Format("2006-01-02"))
		}
		_ = c.Quit()
		return true, fmt.Sprintf("Connection OK — %s · Required TLS: STARTTLS and handshake succeeded (%s); certificate is not checked in this mode. No mail sent; nothing saved.",
			addr, tls.VersionName(state.Version))
	}
}

// verifySecureCertificate checks chain trust and the nexthop/dot-nexthop name
// rules of Postfix's "secure" level (smtp_tls_secure_cert_match default
// "nexthop, dot-nexthop": Postfix 3.10.13 src/global/mail_params.h:1631
// DEF_SMTP_TLS_SEC_CMATCH, README_FILES/TLS_README:1244 and :1247-1250 — SAN
// DNS names first, CommonName only when there are no DNS SANs; proto/
// postconf.proto:11879-11892 — nexthop is the next-hop host and dot-nexthop
// matches certificate names that are subdomains of it; src/tls/tls_client.c:431-450
// add_namechecks() sets NO_PARTIAL_WILDCARDS (:439) and loads name and "."+name (:446-526)). Go's
// own chain verify runs with DNSName empty so we can apply those exact name
// rules ourselves; PeerCertificates[1:] are its intermediates, as Go's
// crypto/tls handshake verification passes them (src/crypto/tls/handshake_client.go:1139).
func verifySecureCertificate(state tls.ConnectionState, host string, roots *x509.CertPool) error {
	leaf := state.PeerCertificates[0]
	inter := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		inter.AddCert(cert)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter}); err != nil {
		return fmt.Errorf("certificate chain is not trusted (%s)", shortErr(err, nil, 0))
	}
	names := leaf.DNSNames
	if len(names) == 0 && leaf.Subject.CommonName != "" {
		names = []string{leaf.Subject.CommonName}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	shown := make([]string, 0, len(names))
	matched := false
	for _, n := range names {
		cn := strings.ToLower(strings.TrimSuffix(n, "."))
		shown = append(shown, cn)
		if certNameMatches(cn, host) {
			matched = true
		}
	}
	if matched {
		return nil
	}
	if len(shown) == 0 {
		return errors.New("certificate has no DNS names to match " + host)
	}
	list := strings.Join(shown, ", ")
	if len(shown) > 3 {
		list = strings.Join(shown[:3], ", ") + ", …"
	}
	return fmt.Errorf("certificate is for %s, not %s", list, host)
}

// certNameMatches reports whether one presented certificate name matches the
// nexthop or dot-nexthop rule for host: exact name, a leftmost-label wildcard
// (*.host matching one label), or a non-wildcard subdomain name of host
// (dot-nexthop).
func certNameMatches(name, host string) bool {
	if name == host {
		return true
	}
	if strings.HasPrefix(name, "*.") {
		suffix := name[2:]
		rest, ok := strings.CutSuffix(host, "."+suffix)
		return ok && rest != "" && !strings.Contains(rest, ".")
	}
	prefix, ok := strings.CutSuffix(name, "."+host)
	return ok && prefix != "" && !strings.Contains(prefix, "*")
}

func checkFail(addr, label, reason string) string {
	return fmt.Sprintf("Connection failed — %s · %s TLS: %s. Nothing saved.", addr, label, strings.TrimSuffix(reason, "."))
}

func errText(err error) string { return strings.TrimSpace(err.Error()) }

func shortErr(err error, ctx context.Context, timeout time.Duration) string {
	timedOut := (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) || errors.Is(err, context.DeadlineExceeded)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		timedOut = true
	}
	if timedOut {
		if timeout <= 0 {
			timeout = upstreamCheckTimeout
		}
		return fmt.Sprintf("timed out after %s", timeout.Round(time.Millisecond))
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	runes := []rune(s)
	if len(runes) > 180 {
		s = string(runes[:180]) + "…"
	}
	return s
}
