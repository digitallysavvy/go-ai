package ai

// Round 117 core2 (coordinator ruling): an IPv6 address that embeds an IPv4
// address is judged by the embedded IPv4 address in the URL check, as the
// first URL, as a redirect hop and as a DNS answer: a private, loopback or
// link-local embedded address never gets a request; a public one still
// passes. Forms x IPv4 classes x spellings x URL shapes.

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

var r117c2V4Private = []string{"10.0.0.5", "10.255.255.255", "172.16.0.1", "172.31.255.254", "192.168.1.1", "192.168.255.255"}
var r117c2V4Loopback = []string{"127.0.0.1", "127.255.255.254", "127.1.2.3"}
var r117c2V4LinkLocal = []string{"169.254.169.254", "169.254.0.1"}
var r117c2V4Public = []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "172.32.0.1", "11.0.0.1", "192.169.0.1"}

type r117c2Embed struct {
	form string
	v6   [16]byte
	// blockedBy: the IPv4 addresses carried, whose class decides
	carried []net.IP
}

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

type r117c2UClass struct {
	name  string
	v4    []string
	block bool
}

func TestR117core2EmbeddedIPv4URLs(t *testing.T) {
	// DNS answers: host "emb.example" resolves to the address under test
	var answer string
	old := netLookupHost
	netLookupHost = func(h string) ([]string, error) {
		if h == "emb.example" {
			return []string{answer}, nil
		}
		return nil, fmt.Errorf("nx %s", h)
	}
	t.Cleanup(func() { netLookupHost = old })
	classes := []r117c2UClass{
		{"private", r117c2V4Private, true}, {"loopback", r117c2V4Loopback, true},
		{"linklocal", r117c2V4LinkLocal, true}, {"public", r117c2V4Public, false},
	}
	n := 0
	for _, cl := range classes {
		for _, s := range cl.v4 {
			for _, e := range r117c2Forms(net.ParseIP(s), net.ParseIP("8.8.8.8")) {
				cl := cl
				if strings.HasPrefix(e.form, "nat64-local") {
					// Round 118 transport ruling: 64:ff9b:1::/48 is judged by
					// every RFC 6052 reading (/48 /56 /64 /96) and one blocked
					// reading blocks it. These zero-padded layouts always
					// carry 0.0.0.0 in another reading (the /96 reading of
					// the /48 layout, the /48 reading of the /96 layout), so
					// they are blocked whatever v4 they put in their own
					// slot. Per-reading cells: pkg/internal/fileutil
					// r118transport_embedded_test.go.
					cl.block = true
				}
				for _, sp := range r117c2Spell(e.v6) {
					for _, shape := range []string{"http://[%s]/x", "https://[%s]:8443/x", "http://user:pw@[%s]/x", "HTTP://[%s]"} {
						u := fmt.Sprintf(shape, sp)
						n++
						// URL check
						err := validateDownloadURL(u)
						if (err != nil) != cl.block {
							t.Errorf("%s carrying %s (%s): validateDownloadURL(%s) err=%v want blocked=%v", e.form, s, cl.name, u, err, cl.block)
						}
						// first URL: no request for a blocked one
						tr := &r117coredlTransport{}
						_, derr := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: tr, MaxBytes: 1 << 20})(context.Background(), u)
						if cl.block && (len(tr.requests) != 0 || derr == nil) {
							t.Errorf("%s carrying %s: first URL %s requests=%v err=%v", e.form, s, u, tr.requests, derr)
						}
						if !cl.block && (len(tr.requests) != 1 || derr != nil) {
							t.Errorf("%s carrying public %s: first URL %s requests=%v err=%v", e.form, s, u, tr.requests, derr)
						}
						// redirect hop, absolute and scheme-relative
						for _, loc := range []string{u, "//" + strings.SplitN(strings.SplitN(u, "://", 2)[1], "/", 2)[0] + "/y"} {
							tr := &r117coredlTransport{redirect: map[string]string{"https://8.8.8.8/x": loc}}
							_, _ = CreateURLDownloadWithMetadata(&DownloadOptions{Transport: tr, MaxBytes: 1 << 20})(context.Background(), "https://8.8.8.8/x")
							if cl.block && len(tr.requests) != 1 {
								t.Errorf("%s carrying %s: redirect to %s followed: %v", e.form, s, loc, tr.requests)
							}
						}
					}
					// DNS answer
					answer = net.IP(e.v6[:]).String()
					if sp != answer {
						continue
					}
					err := validateDownloadURL("https://emb.example/x")
					if (err != nil) != cl.block {
						t.Errorf("%s carrying %s: DNS answer %s: err=%v want blocked=%v", e.form, s, answer, err, cl.block)
					}
				}
			}
		}
	}
	if n < 3000 {
		t.Fatalf("only %d cases", n)
	}
	t.Logf("%d URL cases", n)
}
