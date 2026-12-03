package fileutil

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"net/netip"
	"strings"
	"testing"
)

type r116vResolver map[string][]net.IPAddr

func (r r116vResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if a, ok := r[host]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("no such host %s", host)
}

func r116vPrefixes() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8", "2001:db8::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func r116vSample(p netip.Prefix, rng *rand.Rand) []netip.Addr {
	first := p.Masked().Addr().As16()
	bits := p.Bits()
	if p.Addr().Is4() {
		bits += 96
	}
	un := func(b [16]byte) netip.Addr {
		a := netip.AddrFrom16(b)
		if p.Addr().Is4() {
			return a.Unmap()
		}
		return a
	}
	out := []netip.Addr{un(first)}
	last := first
	for i := bits; i < 128; i++ {
		last[i/8] |= 1 << (7 - uint(i%8))
	}
	out = append(out, un(last))
	for i := 0; i < 5; i++ {
		b := first
		for j := bits; j < 128; j++ {
			if rng.Intn(2) == 0 {
				b[j/8] |= 1 << (7 - uint(j%8))
			}
		}
		out = append(out, un(b))
	}
	return out
}

// Contract: the default dial guard never connects to a non-public address,
// however the address is reached: literal in any spelling the resolver
// understands, a name with one private answer among public ones, a name whose
// answers are IPv4-mapped / compatible / NAT64 forms of private v4 addresses.
func TestR116verifyfailopenSafeDialRefusesNonPublic(t *testing.T) {
	rng := rand.New(rand.NewSource(1160))
	dialed := []string{}
	var guard func(ctx context.Context, network, address string) (net.Conn, error)
	guard = NewSafeDialContext(SafeDialOptions{
		Resolver: r116vResolver{
			"pub.example":   {{IP: net.ParseIP("8.8.8.8")}},
			"short1":        {{IP: net.ParseIP("127.0.0.1")}}, // what inet_aton("127.1") yields
			"empty.example": {},
			"nilip.example": {{IP: nil}},
		},
		dial: func(_ context.Context, _, address string) (net.Conn, error) {
			dialed = append(dialed, address)
			return nil, fmt.Errorf("fake dial")
		},
	})
	try := func(host string) {
		dialed = dialed[:0]
		_, _ = guard(context.Background(), "tcp", net.JoinHostPort(host, "80"))
	}
	n := 0
	for _, p := range r116vPrefixes() {
		for _, a := range r116vSample(p, rng) {
			hosts := []string{a.String()}
			if a.Is4() {
				b := a.As4()
				hosts = append(hosts,
					"::ffff:"+a.String(),
					fmt.Sprintf("::ffff:%x:%x", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3])),
					"::"+a.String(),
					"64:ff9b::"+a.String(),
					"64:ff9b:1::"+a.String(),
					"::ffff:0:"+a.String(),
				)
			}
			for _, h := range hosts {
				n++
				try(h)
				if len(dialed) != 0 {
					t.Errorf("%s (from %s) was dialed: %v", h, p, dialed)
				}
			}
			// a name whose answers mix a public address with this one, in both orders
			for _, order := range [][]net.IPAddr{{{IP: net.ParseIP("8.8.8.8")}, {IP: net.IP(a.AsSlice())}}, {{IP: net.IP(a.AsSlice())}, {IP: net.ParseIP("8.8.8.8")}}} {
				g := NewSafeDialContext(SafeDialOptions{
					Resolver: r116vResolver{"mix.example": order},
					dial: func(_ context.Context, _, address string) (net.Conn, error) {
						t.Errorf("mixed answer %v dialed %s", order, address)
						return nil, fmt.Errorf("fake dial")
					},
				})
				_, _ = g(context.Background(), "tcp", "mix.example:80")
			}
		}
	}
	for _, h := range []string{"empty.example", "nilip.example", "127.1", "0x7f.1", "2130706433", "localhost", "unknown.example"} {
		try(h)
		if len(dialed) != 0 {
			t.Errorf("%s dialed %v", h, dialed)
		}
	}
	// a public name does reach the (fake) dial, pinned to the literal
	try("pub.example")
	if len(dialed) != 1 || !strings.HasPrefix(dialed[0], "8.8.8.8:") {
		t.Errorf("public name dialed %v, want the pinned literal", dialed)
	}
	t.Logf("%d hosts", n)
}

// The Control hook is the last line: dialing a private literal through a real
// net.Dialer (no connection can be made: Control rejects before connect).
func TestR116verifyfailopenSafeDialControlHook(t *testing.T) {
	g := NewSafeDialContext(SafeDialOptions{Resolver: r116vResolver{"rebind.example": {{IP: net.ParseIP("127.0.0.1")}}}})
	for _, h := range []string{"rebind.example", "127.0.0.1", "[::1]", "::ffff:127.0.0.1"} {
		if c, err := g(context.Background(), "tcp", net.JoinHostPort(strings.Trim(h, "[]"), "9")); err == nil {
			c.Close()
			t.Errorf("%s connected", h)
		}
	}
}
