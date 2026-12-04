package fileutil

// Round 117 core2 (coordinator ruling): an IPv6 address that embeds an IPv4
// address (IPv4-mapped, IPv4-compatible, SIIT, NAT64 well-known and local-use,
// 6to4, Teredo, ISATAP) is judged by the embedded IPv4 address: a private,
// loopback or link-local one is blocked, a public one passes. Generated from
// the RFC layouts (independently of embeddedIPv4s): every embedding form x
// IPv4 class x spelling, against the address check and the dial guard (a
// literal host and a DNS answer).

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

type r117c2Embed struct {
	form string
	v6   [16]byte
	// blockedBy: the IPv4 addresses carried, whose class decides
	carried []net.IP
}

var r117c2V4Private = []string{"10.0.0.5", "10.255.255.255", "172.16.0.1", "172.31.255.254", "192.168.1.1", "192.168.255.255"}
var r117c2V4Loopback = []string{"127.0.0.1", "127.255.255.254", "127.1.2.3"}
var r117c2V4LinkLocal = []string{"169.254.169.254", "169.254.0.1"}
var r117c2V4Public = []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "172.32.0.1", "11.0.0.1", "192.169.0.1"}

// r117c2Forms builds the addresses carrying v4 (and, for Teredo, a public
// partner so only one side decides) from the RFC layouts.
func r117c2Forms(v4 net.IP, pub net.IP) []r117c2Embed {
	a := v4.To4()
	p := pub.To4()
	var out []r117c2Embed
	mk := func(form string, f func(b *[16]byte), carried ...net.IP) {
		var b [16]byte
		f(&b)
		out = append(out, r117c2Embed{form, b, carried})
	}
	mk("compat ::/96", func(b *[16]byte) { copy(b[12:], a) }, v4)
	mk("mapped ::ffff:0:0/96", func(b *[16]byte) { b[10], b[11] = 0xff, 0xff; copy(b[12:], a) }, v4)
	mk("siit ::ffff:0:0:0/96", func(b *[16]byte) { b[8], b[9] = 0xff, 0xff; copy(b[12:], a) }, v4)
	mk("nat64 64:ff9b::/96", func(b *[16]byte) { b[1], b[2], b[3] = 0x64, 0xff, 0x9b; copy(b[12:], a) }, v4)
	// RFC 6052 /48: IPv4 in bytes 6,7,9,10 (byte 8 is the zero u octet)
	mk("nat64-local /48 rfc6052", func(b *[16]byte) {
		b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
		b[6], b[7], b[9], b[10] = a[0], a[1], a[2], a[3]
	}, v4)
	mk("nat64-local /96 suffix", func(b *[16]byte) { b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1; copy(b[12:], a) }, v4)
	mk("6to4 2002::/16", func(b *[16]byte) { b[0], b[1] = 0x20, 0x02; copy(b[2:], a); b[8], b[15] = 0x12, 0x34 }, v4)
	// Teredo: the server (cleartext) and the client (inverted) both carried
	mk("teredo client", func(b *[16]byte) {
		b[0], b[1] = 0x20, 0x01
		copy(b[4:], p) // server public
		b[8], b[9], b[10], b[11] = 0x80, 0, 0x12, 0x34
		for i := 0; i < 4; i++ {
			b[12+i] = ^a[i]
		}
	}, pub, v4)
	mk("teredo server", func(b *[16]byte) {
		b[0], b[1] = 0x20, 0x01
		copy(b[4:], a) // server decides
		b[8], b[9], b[10], b[11] = 0x80, 0, 0x12, 0x34
		for i := 0; i < 4; i++ {
			b[12+i] = ^p[i] // client public
		}
	}, v4, pub)
	mk("isatap 0000:5efe", func(b *[16]byte) {
		b[0], b[1], b[2], b[3] = 0x2a, 0x00, 0x14, 0x50
		b[10], b[11] = 0x5e, 0xfe
		copy(b[12:], a)
	}, v4)
	mk("isatap 0200:5efe", func(b *[16]byte) {
		b[0], b[1], b[2], b[3] = 0x26, 0x06, 0x47, 0x00
		b[8], b[10], b[11] = 0x02, 0x5e, 0xfe
		copy(b[12:], a)
	}, v4)
	return out
}

func r117c2Spell(b [16]byte) []string {
	ip := net.IP(b[:])
	full := make([]string, 8)
	for i := 0; i < 8; i++ {
		full[i] = fmt.Sprintf("%02x%02x", b[2*i], b[2*i+1])
	}
	nolead := make([]string, 8)
	for i := 0; i < 8; i++ {
		nolead[i] = fmt.Sprintf("%x", uint16(b[2*i])<<8|uint16(b[2*i+1]))
	}
	canon := ip.String()
	if !strings.Contains(canon, ":") {
		canon = "::ffff:" + canon // net.IP prints a mapped address as dotted IPv4
	}
	out := []string{canon, strings.Join(full, ":"), strings.ToUpper(strings.Join(full, ":")), strings.Join(nolead, ":")}
	// mixed notation: the last 32 bits as a dotted quad
	out = append(out, strings.Join(nolead[:6], ":")+fmt.Sprintf(":%d.%d.%d.%d", b[12], b[13], b[14], b[15]))
	return out
}

type r117c2Class struct {
	name  string
	v4    []string
	block bool
}

func r117c2Classes() []r117c2Class {
	return []r117c2Class{
		{"private", r117c2V4Private, true},
		{"loopback", r117c2V4Loopback, true},
		{"linklocal", r117c2V4LinkLocal, true},
		{"public", r117c2V4Public, false},
	}
}

func TestR117core2EmbeddedIPv4Matrix(t *testing.T) {
	cases := 0
	for _, cl := range r117c2Classes() {
		for _, s := range cl.v4 {
			for _, e := range r117c2Forms(net.ParseIP(s), net.ParseIP("8.8.8.8")) {
				want := r117c2Want(cl, e)
				for _, sp := range r117c2Spell(e.v6) {
					ip := net.ParseIP(sp)
					if ip == nil {
						t.Fatalf("%s %s: spelling %q does not parse", e.form, s, sp)
					}
					cases++
					// a form with a partner (teredo): the blocked class decides; the
					// partner is public.
					if got := IsBlockedIP(ip); got != want {
						t.Errorf("%s carrying %s (%s) spelled %s: IsBlockedIP=%v want %v", e.form, s, cl.name, sp, got, want)
					}
					if err := ValidateDownloadAddress("h", ip); (err != nil) != want {
						t.Errorf("%s carrying %s spelled %s: ValidateDownloadAddress err=%v want blocked=%v", e.form, s, sp, err, want)
					}
				}
			}
		}
	}
	if cases < 900 {
		t.Fatalf("only %d cases", cases)
	}
	t.Logf("%d cases", cases)
}

type r117c2Resolver map[string][]string

func (r r117c2Resolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	var out []net.IPAddr
	for _, a := range r[host] {
		out = append(out, net.IPAddr{IP: net.ParseIP(a)})
	}
	return out, nil
}

// the dial guard: a literal host and a DNS answer; a blocked embedded address
// is never dialled, a public one is.
func TestR117core2EmbeddedIPv4DialGuard(t *testing.T) {
	cases := 0
	for _, cl := range r117c2Classes() {
		for _, s := range cl.v4 {
			for _, e := range r117c2Forms(net.ParseIP(s), net.ParseIP("8.8.8.8")) {
				want := r117c2Want(cl, e)
				addr := net.IP(e.v6[:]).String()
				for _, mode := range []string{"literal", "dns", "dns-mixed"} {
					dialed := 0
					opts := SafeDialOptions{
						Resolver: r117c2Resolver{"h.example": {addr}, "m.example": {"8.8.8.8", addr}},
						dial: func(ctx context.Context, network, address string) (net.Conn, error) {
							dialed++
							return nil, fmt.Errorf("stub")
						},
					}
					host := map[string]string{"literal": addr, "dns": "h.example", "dns-mixed": "m.example"}[mode]
					_, err := NewSafeDialContext(opts)(context.Background(), "tcp", net.JoinHostPort(host, "443"))
					cases++
					if want && dialed != 0 {
						t.Errorf("%s carrying %s via %s: dialled a blocked address", e.form, s, mode)
					}
					if want && err == nil {
						t.Errorf("%s carrying %s via %s: no error", e.form, s, mode)
					}
					if !want && mode != "dns-mixed" && dialed != 1 {
						t.Errorf("%s carrying public %s via %s: dialled %d times (err %v)", e.form, s, mode, dialed, err)
					}
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}

// Round 118 ruling: the local-use NAT64 prefix is judged by every RFC 6052
// reading (/48, /56, /64, /96); a public IPv4 address whose other reading is
// blocked is refused (over-blocking accepted).
func r117c2Want(cl r117c2Class, e r117c2Embed) bool {
	return cl.block || strings.HasPrefix(e.form, "nat64-local")
}
