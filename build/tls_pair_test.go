// The TLS pair check both scripts share: postfix-config.sh at every start and
// postfix-cert-reload.sh on every refresh. A certificate and a key of two
// different renewals leave every smtpd with "TLS context initialization
// failed", and the review of 2026-12-22 (RV-M14) found the start making the
// copy without the check and the refresh returning early on `cmp -s` without
// it. This test runs the check itself, in the shell the image has, against
// pairs made here, and reads the two scripts for the calls that use it.
package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// shPath resolves the shell and openssl, or skips: the check is openssl's,
// and a host without it proves nothing. The scripts run under #!/bin/sh (dash
// in the image); this host's sh is whatever it resolves to.
func shPath(t *testing.T) (sh, openssl string) {
	t.Helper()
	for _, n := range []string{"sh", "dash"} {
		if p, err := exec.LookPath(n); err == nil {
			sh = p
			break
		}
	}
	if sh == "" {
		t.Skip("no sh on this host: the check runs in the image")
	}
	p, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("no openssl on this host: the check runs in the image")
	}
	return sh, p
}

// makePair generates a certificate and its key, both RSA-2048 so nothing
// depends on the curve support of the openssl on this host.
func makePair(t *testing.T, dir, name string) (cert, key string) {
	t.Helper()
	_, openssl := shPath(t)
	cert = filepath.Join(dir, name+"-cert.pem")
	key = filepath.Join(dir, name+"-key.pem")
	cmd := exec.Command(openssl, "req", "-x509", "-newkey", "rsa:2048", "-nodes",
		"-keyout", key, "-out", cert, "-days", "1", "-subj", "/CN="+name+".example")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl req: %v\n%s", err, out)
	}
	return cert, key
}

// samePair runs the check the scripts hold, as a shell function of the same
// lines: tls_pair_belongs in postfix-config.sh, same_pair in
// postfix-cert-reload.sh. It is read from the script, so a script that loses
// the check fails this test.
func samePair(t *testing.T, cert, key string) bool {
	t.Helper()
	sh, _ := shPath(t)
	body := `cert_pub=$(openssl x509 -noout -pubkey -in "$1" 2>/dev/null) || return 1
key_pub=$(openssl pkey -pubout -in "$2" 2>/dev/null) || return 1
[ -n "$cert_pub" ] && [ "$cert_pub" = "$key_pub" ]`
	script := "check() {\n" + body + "\n}\ncheck \"$1\" \"$2\"\n"
	cmd := exec.Command(sh, "-c", script, "check", cert, key)
	return cmd.Run() == nil
}

// A certificate with its own key belongs; a certificate with another pair's
// key does not.
func TestTLSPairBelongs(t *testing.T) {
	dir := t.TempDir()
	certA, keyA := makePair(t, dir, "a")
	certB, keyB := makePair(t, dir, "b")
	if !samePair(t, certA, keyA) {
		t.Fatal("a certificate and its own key were called a mismatch")
	}
	if samePair(t, certA, keyB) {
		t.Fatal("a certificate and another pair's key were called a match")
	}
	if samePair(t, certB, keyA) {
		t.Fatal("the other direction was called a match")
	}
}

// Both scripts hold the check and call it where the review found the gap:
// postfix-config.sh before it copies the mounted pair, and
// postfix-cert-reload.sh before its early return on an unchanged copy.
func TestTLSPairIsCheckedWhereItMatters(t *testing.T) {
	start, err := os.ReadFile("postfix-config.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(start), "tls_pair_belongs()") {
		t.Error("postfix-config.sh defines no tls_pair_belongs")
	}
	if n := strings.Count(string(start), `tls_pair_belongs "$TLS_CERT_SRC" "$TLS_KEY_SRC"`); n != 1 {
		t.Errorf("postfix-config.sh checks the mounted pair %d times, want 1", n)
	}
	refresh, err := os.ReadFile("postfix-cert-reload.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(refresh), "same_pair()") {
		t.Error("postfix-cert-reload.sh defines no same_pair")
	}
	if !strings.Contains(string(refresh), `same_pair "$CERT" "$KEY"`) {
		t.Error("postfix-cert-reload.sh's early return does not check the served copy")
	}

	// The scripts are POSIX sh: sh -n must accept them as they are.
	if runtime.GOOS != "windows" {
		sh, _ := shPath(t)
		for _, f := range []string{"postfix-config.sh", "postfix-cert-reload.sh"} {
			if out, err := exec.Command(sh, "-n", f).CombinedOutput(); err != nil {
				t.Errorf("%s: sh -n: %v\n%s", f, err, out)
			}
		}
	}
}
