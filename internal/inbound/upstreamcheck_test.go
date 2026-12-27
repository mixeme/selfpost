package inbound

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// Composed SMTP fixtures for testing CheckUpstream against a live socket: the
// replies follow RFC 5321 and STARTTLS per RFC 3207, not a real server's log.

type fakeSMTP struct {
	ln        net.Listener
	port      string
	starttls  bool
	breakTLS  bool
	noEHLO    bool
	badBanner bool
	silent    bool
	cert      tls.Certificate

	mu   sync.Mutex
	cmds []string
}

func startFakeSMTP(t *testing.T, f *fakeSMTP) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.ln = ln
	_, f.port, _ = net.SplitHostPort(ln.Addr().String())
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeSMTP) record(line string) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return
	}
	f.mu.Lock()
	f.cmds = append(f.cmds, strings.ToUpper(fields[0]))
	f.mu.Unlock()
}

func (f *fakeSMTP) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var out io.Writer = conn
	write := func(s string) bool {
		_, err := out.Write([]byte(s))
		return err == nil
	}
	if f.silent {
		<-time.After(400 * time.Millisecond)
		return
	}
	if f.badBanner {
		write("554 5.5.1 ESMTP required\r\n")
		return
	}
	if !write("220 mx.test ESMTP ready\r\n") {
		return
	}
	offerTLS := f.starttls
	br := bufio.NewReader(conn)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		trim := strings.TrimSpace(line)
		f.record(trim)
		cmd, _, _ := strings.Cut(strings.ToUpper(trim), " ")
		switch cmd {
		case "EHLO":
			if f.noEHLO {
				write("502 5.5.2 EHLO not supported\r\n")
				continue
			}
			if offerTLS {
				write("250-mx.test\r\n250-STARTTLS\r\n250 8BITMIME\r\n")
			} else {
				write("250-mx.test\r\n250 8BITMIME\r\n")
			}
		case "HELO":
			write("250 mx.test\r\n")
		case "STARTTLS":
			if !offerTLS {
				write("454 4.7.0 TLS not available\r\n")
				continue
			}
			if !write("220 2.0.0 Ready to start TLS\r\n") {
				return
			}
			offerTLS = false
			if f.breakTLS {
				// An HTTP proxy answering instead of TLS: makes the TLS record parser fail at once.
				write("HTTP/1.0 400 Bad Request\r\n\r\n")
				return
			}
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{f.cert}, MinVersion: tls.VersionTLS10})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn = tc
			out = tc
			br = bufio.NewReader(tc)
		case "QUIT":
			write("221 2.0.0 Bye\r\n")
			return
		default:
			// MAIL, RCPT, DATA and anything else a checker must never send.
			write("250 recorded\r\n")
		}
	}
}

// makeTestCA makes a root CA and an intermediate CA signed by it, returning the
// intermediate's cert/key to sign leaves with, and a pool trusting ONLY the root
// — so a passing chain check proves intermediates were passed to x509.Verify.
func makeTestCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, *x509.CertPool) {
	t.Helper()
	rootKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rootTpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTpl, rootTpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, _ := x509.ParseCertificate(rootDER)

	intKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	intTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Intermediate CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(12 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	intDER, err := x509.CreateCertificate(rand.Reader, intTpl, rootCert, &intKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	intCert, _ := x509.ParseCertificate(intDER)
	pool := x509.NewCertPool()
	pool.AddCert(rootCert)
	return intCert, intKey, pool
}

func makeLeafCert(t *testing.T, issuer *x509.Certificate, issuerKey *ecdsa.PrivateKey, dnsNames []string, cn string) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		DNSNames:  dnsNames,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(72 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, issuer, &key.PublicKey, issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	// Chain served by the server: leaf then its intermediate (root is a trust anchor).
	return tls.Certificate{Certificate: [][]byte{der, issuer.Raw}, PrivateKey: key}
}

func runCheck(t *testing.T, f *fakeSMTP, host, mode string, timeout time.Duration, roots *x509.CertPool) (bool, string) {
	t.Helper()
	return checkUpstream(context.Background(), host, f.port, mode, "selfpost.example.org", timeout, roots)
}

func TestCheckUpstreamModes(t *testing.T) {
	issuer, key, roots := makeTestCA(t)
	cert := makeLeafCert(t, issuer, key, []string{"localhost"}, "")

	t.Run("off plain SMTP ignores offered STARTTLS", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: true})
		ok, msg := runCheck(t, f, "127.0.0.1", "none", 3*time.Second, nil)
		if !ok || !strings.Contains(msg, "Off: SMTP greeting and EHLO succeeded (STARTTLS offered, not used). No mail sent; nothing saved.") {
			t.Fatalf("none: ok=%v msg=%s", ok, msg)
		}
		for _, c := range f.commands() {
			if c == "STARTTLS" || c == "MAIL" || c == "RCPT" || c == "DATA" {
				t.Errorf("off mode sent forbidden command %s (all: %v)", c, f.commands())
			}
		}
	})

	t.Run("off tolerates EHLO refusal through HELO", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{noEHLO: true})
		ok, msg := runCheck(t, f, "127.0.0.1", "none", 3*time.Second, nil)
		if !ok || !strings.Contains(msg, "Connection OK") {
			t.Fatalf("none HELO fallback: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("may without STARTTLS succeeds in clear", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: false})
		ok, msg := runCheck(t, f, "127.0.0.1", "may", 3*time.Second, nil)
		if !ok || !strings.Contains(msg, "STARTTLS is not offered, so mail goes in clear") {
			t.Fatalf("may clear: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("may with untrusted certificate still succeeds", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: cert})
		ok, msg := runCheck(t, f, "localhost", "may", 3*time.Second, nil)
		if !ok || !strings.Contains(msg, "STARTTLS and handshake succeeded (TLS 1.3)") {
			t.Fatalf("may TLS: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("may broken handshake falls back like Postfix", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, breakTLS: true})
		ok, msg := runCheck(t, f, "127.0.0.1", "may", 3*time.Second, nil)
		if !ok || !strings.Contains(msg, "handshake failed") || !strings.Contains(msg, "Postfix retries such mail without TLS") {
			t.Fatalf("may broken TLS: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("encrypt requires STARTTLS", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: false})
		ok, msg := runCheck(t, f, "127.0.0.1", "encrypt", 3*time.Second, nil)
		if ok || !strings.Contains(msg, "does not offer STARTTLS") || !strings.HasSuffix(msg, "Nothing saved.") {
			t.Fatalf("encrypt no STARTTLS: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("encrypt succeeds with self-signed certificate", func(t *testing.T) {
		untrustedCA, untrustedKey, _ := makeTestCA(t)
		untrustedCert := makeLeafCert(t, untrustedCA, untrustedKey, []string{"mx.other.example"}, "") // another root AND wrong name
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: untrustedCert})
		ok, msg := runCheck(t, f, "localhost", "encrypt", 3*time.Second, roots)
		if !ok || !strings.Contains(msg, "Required TLS: STARTTLS and handshake succeeded") || !strings.Contains(msg, "certificate is not checked") {
			t.Fatalf("encrypt untrusted cert: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("secure refuses an IP address before connecting", func(t *testing.T) {
		ok, msg := checkUpstream(context.Background(), "127.0.0.1", "25", "secure", "selfpost.example.org", time.Second, roots)
		if ok || !strings.Contains(msg, "give the upstream by name, not by address") {
			t.Fatalf("secure IP: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("secure trusts chain and hostname", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: cert})
		ok, msg := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if !ok || !strings.Contains(msg, "Verified TLS: TLS 1.3, certificate valid until ") || !strings.HasSuffix(msg, "No mail sent; nothing saved.") {
			t.Fatalf("secure ok: ok=%v msg=%s", ok, msg)
		}
		for _, c := range f.commands() {
			if c == "MAIL" || c == "RCPT" || c == "DATA" {
				t.Errorf("secure check sent %s", c)
			}
		}
	})

	t.Run("secure rejects wrong certificate name", func(t *testing.T) {
		other := makeLeafCert(t, issuer, key, []string{"mail.other.example"}, "")
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: other})
		ok, msg := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if ok || !strings.Contains(msg, "certificate is for mail.other.example, not localhost") {
			t.Fatalf("secure wrong name: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("secure rejects untrusted chain", func(t *testing.T) {
		otherIssuer, otherKey, _ := makeTestCA(t)
		selfLeaf := makeLeafCert(t, otherIssuer, otherKey, []string{"localhost"}, "")
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: selfLeaf})
		ok, msg := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if ok || !strings.Contains(msg, "certificate chain is not trusted") {
			t.Fatalf("secure untrusted: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("secure dot-nexthop accepts subdomain certificate name", func(t *testing.T) {
		sub := makeLeafCert(t, issuer, key, []string{"mail.localhost"}, "")
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: sub})
		ok, msg := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if !ok {
			t.Fatalf("dot-nexthop should match Postfix default: %s", msg)
		}
	})

	t.Run("secure CN fallback when certificate has no SAN", func(t *testing.T) {
		cnOnly := makeLeafCert(t, issuer, key, nil, "localhost")
		f := startFakeSMTP(t, &fakeSMTP{starttls: true, cert: cnOnly})
		ok, msg := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if !ok {
			t.Fatalf("CN fallback should match Postfix: %s", msg)
		}
	})

	t.Run("secure requires STARTTLS", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{starttls: false})
		ok, _ := runCheck(t, f, "localhost", "secure", 3*time.Second, roots)
		if ok {
			t.Fatal("secure without STARTTLS passed")
		}
	})

	t.Run("timeout is reported in plain words", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{silent: true})
		ok, msg := runCheck(t, f, "127.0.0.1", "none", 150*time.Millisecond, nil)
		if ok || !strings.Contains(msg, "timed out after 150ms") {
			t.Fatalf("timeout: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("connection refused is reported", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		ln.Close()
		ok, msg := checkUpstream(context.Background(), "127.0.0.1", port, "none", "selfpost.example.org", 2*time.Second, nil)
		if ok || !strings.Contains(msg, "could not connect") {
			t.Fatalf("refused: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("bad greeting is a failed check", func(t *testing.T) {
		f := startFakeSMTP(t, &fakeSMTP{badBanner: true})
		ok, msg := runCheck(t, f, "127.0.0.1", "none", 3*time.Second, nil)
		if ok || !strings.Contains(msg, "SMTP greeting failed") {
			t.Fatalf("bad banner: ok=%v msg=%s", ok, msg)
		}
	})

	t.Run("invalid port and mode never dial", func(t *testing.T) {
		ok, msg := checkUpstream(context.Background(), "localhost", "99999", "may", "selfpost.example.org", time.Second, nil)
		if ok || !strings.Contains(msg, "port must be between 1 and 65535") {
			t.Fatalf("bad port: ok=%v msg=%s", ok, msg)
		}
		ok, msg = checkUpstream(context.Background(), "localhost", "25", "sometimes", "selfpost.example.org", time.Second, nil)
		if ok || !strings.Contains(msg, "invalid TLS mode") {
			t.Fatalf("bad mode: ok=%v msg=%s", ok, msg)
		}
	})
}

func TestCertNameMatches(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		want       bool
	}{
		{"mx.example.com", "mx.example.com", true},
		{"*.example.com", "mx.example.com", true},
		{"*.example.com", "a.b.example.com", false},
		{"*.example.com", "example.com", false},
		{"mail.mx.example.com", "mx.example.com", true}, // dot-nexthop
		{"a.b.mx.example.com", "mx.example.com", true},  // dot-nexthop allows several labels
		{"*.mx.example.com", "mx.example.com", false},   // wildcard string is not a subdomain SAN
		{"mxother.example.com", "mx.example.com", false},
	} {
		if got := certNameMatches(tc.name, tc.host); got != tc.want {
			t.Errorf("certNameMatches(%q, %q) = %v, want %v", tc.name, tc.host, got, tc.want)
		}
	}
}
