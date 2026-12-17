package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// A bare address is one host however it is written; an IPv4-mapped one in
// IPv6 notation used to become ::/32 (audit 2026-10-12, L4).
func TestParseTrustedProxiesTakesABareAddressAsOneHost(t *testing.T) {
	for _, c := range []struct {
		entry   string
		trusts  []string
		refuses []string
	}{
		{"10.0.0.1", []string{"10.0.0.1"}, []string{"10.0.0.2"}},
		{"::ffff:10.0.0.1", []string{"10.0.0.1", "::ffff:10.0.0.1"}, []string{"10.0.0.2", "::1", "0:0:1::1"}},
		{"2001:db8::1", []string{"2001:db8::1"}, []string{"2001:db8::2"}},
		{"10.0.0.0/8", []string{"10.1.2.3"}, []string{"11.0.0.1"}},
	} {
		nets := parseTrustedProxies(c.entry)
		if len(nets) != 1 {
			t.Fatalf("%q parsed as %v", c.entry, nets)
		}
		for _, ip := range c.trusts {
			if !nets[0].Contains(net.ParseIP(ip)) {
				t.Errorf("%q (%v) does not trust %s", c.entry, nets[0], ip)
			}
		}
		for _, ip := range c.refuses {
			if nets[0].Contains(net.ParseIP(ip)) {
				t.Errorf("%q (%v) trusts %s", c.entry, nets[0], ip)
			}
		}
	}
}

// defaultGatewayIPv4 reads only the default route, and reverses the %08X
// __be32 the kernel prints (net/ipv4/fib_trie.c, fib_route_seq_show).
func TestDefaultGatewayIPv4(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "route")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const header = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

	// 172.23.0.0/16 on eth0 (destination AC170000 -> "000017AC",
	// mask FFFF0000 -> "0000FFFF"), and 172.23.0.1 the default gateway.
	p := write(t, header+
		"eth0\t000017AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"+
		"eth0\t00000000\t010017AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n")
	if got, want := defaultGatewayIPv4(p), net.IPv4(172, 23, 0, 1); !got.Equal(want) {
		t.Errorf("gateway = %v, want %v", got, want)
	}

	if got := defaultGatewayIPv4(filepath.Join(t.TempDir(), "absent")); got != nil {
		t.Errorf("missing file: got %v", got)
	}
	p = write(t, header+"eth0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n")
	if got := defaultGatewayIPv4(p); got != nil {
		t.Errorf("zero gateway: got %v", got)
	}
}

// TRUST_PROXY_GATEWAY adds the gateway only when it says "true", and keeps
// whatever TRUSTED_PROXY_CIDR names.
func TestTrustedProxiesFromEnvGateway(t *testing.T) {
	p := filepath.Join(t.TempDir(), "route")
	body := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010017AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	trusts := func(nets []*net.IPNet, ip string) bool {
		for _, n := range nets {
			if n.Contains(net.ParseIP(ip)) {
				return true
			}
		}
		return false
	}

	nets := trustedProxiesFromEnv("", "true", p)
	if len(nets) != 1 || !trusts(nets, "172.23.0.1") || trusts(nets, "172.23.0.2") {
		t.Errorf("TRUST_PROXY_GATEWAY=true: %v", nets)
	}
	for _, raw := range []string{"", "false", "TRUE", "1", "yes"} {
		if nets := trustedProxiesFromEnv("", raw, p); len(nets) != 0 {
			t.Errorf("TRUST_PROXY_GATEWAY=%q must add nothing: %v", raw, nets)
		}
	}
	nets = trustedProxiesFromEnv("10.9.9.9", "true", p)
	if len(nets) != 2 || !trusts(nets, "10.9.9.9") || !trusts(nets, "172.23.0.1") {
		t.Errorf("both settings: %v", nets)
	}
}
