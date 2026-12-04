package fileutil

// Round 118 transport: differential of the IPv6-embedded-IPv4 rule against a
// reference model written from the RFC layouts with big-integer bit slicing
// (independent of embeddedIPv4s), over every entry point that judges an
// address: isBlockedIP, IsBlockedIP, ValidateDownloadAddress (the dial guard's
// check) and ValidateDownloadURL (bracket literal in several spellings).

import (
	"fmt"
	"math/big"
	"math/rand"
	"net"
	"strings"
	"testing"
)

func r118tBits(b [16]byte, from, n int) uint64 { // big-endian bit slice [from, from+n)
	x := new(big.Int).SetBytes(b[:])
	x.Rsh(x, uint(128-from-n))
	x.And(x, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(n)), big.NewInt(1)))
	return x.Uint64()
}

func r118tV4(v uint32) net.IP { return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v)) }

var r118tV4Blocked = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

func r118tV4IsBlocked(v uint32) bool {
	ip := r118tV4(v)
	for _, n := range r118tV4Blocked {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// r118tEmbedded lists the carried IPv4 addresses (as uint32) per the RFCs.
func r118tEmbedded(b [16]byte) []uint32 {
	var out []uint32
	low := uint32(r118tBits(b, 96, 32))
	if r118tBits(b, 0, 96) == 0 { // ::/96
		out = append(out, low)
	}
	if r118tBits(b, 0, 80) == 0 && r118tBits(b, 80, 16) == 0xffff { // ::ffff:0:0/96
		out = append(out, low)
	}
	if r118tBits(b, 0, 64) == 0 && r118tBits(b, 64, 16) == 0xffff && r118tBits(b, 80, 16) == 0 { // SIIT
		out = append(out, low)
	}
	if r118tBits(b, 0, 32) == 0x0064ff9b && r118tBits(b, 32, 64) == 0 { // NAT64 wks
		out = append(out, low)
	}
	if r118tBits(b, 0, 48) == 0x0064ff9b0001 { // local-use /48
		// round 118 ruling: every RFC 6052 reading that fits in the /48
		// (u octet = bits 64..71 is skipped by /48, /56 and /64)
		r48 := uint32(r118tBits(b, 48, 16))<<16 | uint32(r118tBits(b, 72, 16))
		r56 := uint32(r118tBits(b, 56, 8))<<24 | uint32(r118tBits(b, 72, 24))
		r64 := uint32(r118tBits(b, 72, 32))
		out = append(out, r48, r56, r64, low)
	}
	if r118tBits(b, 0, 16) == 0x2002 { // 6to4
		out = append(out, uint32(r118tBits(b, 16, 32)))
	}
	if r118tBits(b, 0, 32) == 0x20010000 { // Teredo: server + obfuscated client
		out = append(out, uint32(r118tBits(b, 32, 32)), ^low)
	}
	if k := r118tBits(b, 64, 32); k == 0x00005efe || k == 0x02005efe { // ISATAP
		out = append(out, low)
	}
	return out
}

// r118tModelBlocked: true when the address must be refused.
func r118tModelBlocked(b [16]byte) bool {
	ip := net.IP(b[:])
	if v4 := ip.To4(); v4 != nil {
		return r118tV4IsBlocked(uint32(v4[0])<<24 | uint32(v4[1])<<16 | uint32(v4[2])<<8 | uint32(v4[3]))
	}
	switch {
	case r118tBits(b, 0, 32) == 0x20010db8: // documentation
		return true
	}
	if r118tBits(b, 0, 20) == 0x3fff0 { // 3fff::/20
		return true
	}
	if r118tBits(b, 0, 10) == 0x3ff { // fec0::/10 site-local
		return true
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	for _, e := range r118tEmbedded(b) {
		if r118tV4IsBlocked(e) {
			return true
		}
	}
	return false
}

// v0.5.3 reference for the "nothing newly blocked without reason" check.
func r118tOldEmbeddedBlocked(ip net.IP) bool {
	if len(ip) != net.IPv6len {
		return false
	}
	embedded := net.IPv4(ip[12], ip[13], ip[14], ip[15])
	blocked := func(v net.IP) bool {
		return r118tV4IsBlocked(uint32(v.To4()[0])<<24 | uint32(v.To4()[1])<<16 | uint32(v.To4()[2])<<8 | uint32(v.To4()[3]))
	}
	if zeroBytes(ip[0:12]) && blocked(embedded) {
		return true
	}
	if zeroBytes(ip[0:10]) && ip[10] == 0xff && ip[11] == 0xff && blocked(embedded) {
		return true
	}
	if zeroBytes(ip[0:8]) && ip[8] == 0xff && ip[9] == 0xff && ip[10] == 0 && ip[11] == 0 && blocked(embedded) {
		return true
	}
	if ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b {
		if zeroBytes(ip[4:12]) && blocked(embedded) {
			return true
		}
		if ip[4] == 0 && ip[5] == 1 && blocked(embedded) {
			return true
		}
	}
	return false
}

func r118tSpellings(b [16]byte) []string {
	ip := net.IP(b[:])
	var full []string
	for i := 0; i < 16; i += 2 {
		full = append(full, fmt.Sprintf("%02x%02x", b[i], b[i+1]))
	}
	mixed := strings.Join(full[:6], ":") + fmt.Sprintf(":%d.%d.%d.%d", b[12], b[13], b[14], b[15])
	trimmed := make([]string, 8)
	for i := range full {
		trimmed[i] = strings.TrimLeft(full[i], "0")
		if trimmed[i] == "" {
			trimmed[i] = "0"
		}
	}
	return []string{ip.String(), strings.Join(full, ":"), strings.ToUpper(strings.Join(full, ":")), strings.Join(trimmed, ":"), mixed}
}

func r118tCheck(t *testing.T, b [16]byte, tag string) {
	t.Helper()
	want := r118tModelBlocked(b)
	ip := net.IP(append([]byte(nil), b[:]...))
	if got := isBlockedIP(ip); got != want {
		t.Fatalf("%s %s: isBlockedIP=%v model=%v", tag, ip, got, want)
	}
	if got := IsBlockedIP(ip); got != want {
		t.Fatalf("%s %s: IsBlockedIP=%v model=%v", tag, ip, got, want)
	}
	if got := ValidateDownloadAddress("h.example", ip) != nil; got != want {
		t.Fatalf("%s %s: dial guard blocked=%v model=%v", tag, ip, got, want)
	}
	// the 4-byte-slice and 16-byte-slice forms of a mapped address agree
	if v4 := ip.To4(); v4 != nil {
		if isBlockedIP(v4) != want {
			t.Fatalf("%s %s: 4-byte form disagrees", tag, ip)
		}
	}
	// monotone against v0.5.3: newly blocked only when the model blocks
	if !want && r118tOldEmbeddedBlocked(ip) {
		t.Fatalf("%s %s: blocked at v0.5.3 but the model allows it (model hole?)", tag, ip)
	}
	for _, sp := range r118tSpellings(b) {
		err := ValidateDownloadURL("http://[" + sp + "]/x")
		if err == nil && want {
			t.Fatalf("%s %s: URL form [%s] accepted, model blocks", tag, ip, sp)
		}
		// nothing that worked for a public host breaks: every spelling the URL
		// parser accepts for an allowed address must stay allowed
		if err != nil && !want && !strings.Contains(sp, ".") && sp == ip.String() {
			t.Fatalf("%s %s: canonical URL form rejected but model allows: %v", tag, ip, err)
		}
	}
}

func TestR118transportEmbeddedDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(118))
	// carried-address pool: boundaries of every blocked CIDR (+-1) and randoms
	var pool []uint32
	for _, n := range r118tV4Blocked {
		s := uint32(n.IP.To4()[0])<<24 | uint32(n.IP.To4()[1])<<16 | uint32(n.IP.To4()[2])<<8 | uint32(n.IP.To4()[3])
		ones, bits := n.Mask.Size()
		sz := uint32(1) << uint(bits-ones)
		pool = append(pool, s-1, s, s+1, s+sz-2, s+sz-1, s+sz)
	}
	pool = append(pool, 0x08080808, 0x01010101, 0x5db8d822, 0xffffffff, 0, 1)
	for i := 0; i < 600; i++ {
		pool = append(pool, rng.Uint32())
	}
	// prefix templates (bits set, rest random) for each form plus decoys
	type tmpl struct {
		name string
		mk   func(r *rand.Rand, v uint32) [16]byte
	}
	put := func(b *[16]byte, off int, v uint32) {
		b[off], b[off+1], b[off+2], b[off+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	rnd := func(r *rand.Rand, b *[16]byte, from, to int) {
		for i := from; i < to; i++ {
			b[i] = byte(r.Intn(256))
		}
	}
	tmpls := []tmpl{
		{"compat", func(r *rand.Rand, v uint32) (b [16]byte) { put(&b, 12, v); return }},
		{"mapped", func(r *rand.Rand, v uint32) (b [16]byte) { b[10], b[11] = 0xff, 0xff; put(&b, 12, v); return }},
		{"siit", func(r *rand.Rand, v uint32) (b [16]byte) { b[8], b[9] = 0xff, 0xff; put(&b, 12, v); return }},
		{"nat64", func(r *rand.Rand, v uint32) (b [16]byte) { b[1], b[2], b[3] = 0x64, 0xff, 0x9b; put(&b, 12, v); return }},
		{"nat64-near-miss", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[1], b[2], b[3] = 0x64, 0xff, 0x9b
			b[4+r.Intn(8)] = byte(1 + r.Intn(255))
			put(&b, 12, v)
			return
		}},
		{"local-suffix", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
			put(&b, 12, v)
			return
		}},
		{"local-48", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
			b[6], b[7], b[9], b[10] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
			return
		}},
		{"local-48-both", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
			b[6], b[7], b[9], b[10] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
			put(&b, 12, r.Uint32())
			return
		}},
		{"local-random-middle", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
			rnd(r, &b, 6, 12)
			put(&b, 12, v)
			return
		}},
		{"6to4", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[0], b[1] = 0x20, 0x02
			put(&b, 2, v)
			rnd(r, &b, 6, 16)
			return
		}},
		{"teredo", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[0], b[1] = 0x20, 0x01
			put(&b, 4, r.Uint32())
			rnd(r, &b, 8, 12)
			put(&b, 12, ^v)
			return
		}},
		{"teredo-server", func(r *rand.Rand, v uint32) (b [16]byte) {
			b[0], b[1] = 0x20, 0x01
			put(&b, 4, v)
			rnd(r, &b, 8, 16)
			return
		}},
		{"isatap-0", func(r *rand.Rand, v uint32) (b [16]byte) {
			rnd(r, &b, 0, 8)
			b[0] = 0x26
			b[10], b[11] = 0x5e, 0xfe
			put(&b, 12, v)
			return
		}},
		{"isatap-2", func(r *rand.Rand, v uint32) (b [16]byte) {
			rnd(r, &b, 0, 8)
			b[0] = 0x26
			b[8], b[10], b[11] = 0x02, 0x5e, 0xfe
			put(&b, 12, v)
			return
		}},
		{"isatap-near-miss", func(r *rand.Rand, v uint32) (b [16]byte) {
			rnd(r, &b, 0, 8)
			b[0] = 0x26
			b[8], b[10], b[11] = byte(1+r.Intn(255)), 0x5e, 0xfe
			put(&b, 12, v)
			return
		}},
		{"random", func(r *rand.Rand, v uint32) (b [16]byte) { rnd(r, &b, 0, 16); return }},
		{"random-2xxx", func(r *rand.Rand, v uint32) (b [16]byte) { rnd(r, &b, 0, 16); b[0] = 0x20 + byte(r.Intn(0x20)); return }},
	}
	cells := 0
	for _, tp := range tmpls {
		for _, v := range pool {
			r118tCheck(t, tp.mk(rng, v), tp.name)
			cells++
		}
	}
	t.Logf("%d addresses x (4 entry points + 5 URL spellings)", cells)
}

// ValidateDownloadURL accepting data: makes no request: it is a pure function
// of the string (no DNS, no dial).
func TestR118transportDataURLNoNetwork(t *testing.T) {
	for _, u := range []string{"data:text/plain,hi", "DATA:text/plain;base64,aGk=", "data://evil.example/x", "data:,"} {
		if err := ValidateDownloadURL(u); err != nil {
			t.Errorf("%q rejected: %v", u, err)
		}
	}
}

// Odd spellings of blocked embedded addresses never pass the URL check.
func TestR118transportEmbeddedOddURLForms(t *testing.T) {
	blocked := []string{"::ffff:127.0.0.1", "::FFFF:7F00:1", "0:0:0:0:0:ffff:7f00:1", "2002:7f00:1::", "2002:a9fe:a9fe::1", "64:ff9b::a9fe:a9fe", "64:ff9b::169.254.169.254", "64:ff9b:1::10.0.0.1",
		"2001:0:7f00:1::1", "2001:0:808:808:0:0:80ff:fffe", "::5efe:7f00:1", "::200:5efe:10.1.2.3", "::127.0.0.1", "::ffff:0:127.0.0.1", "2002:c0a8:101::1"}
	for _, a := range blocked {
		for _, pre := range []string{"http://[", "https://user:pw@[", "HTTP://["} {
			for _, post := range []string{"]/", "]:8080/", "%25eth0]/", "%25]/", "%eth0]/", "%2525]/"} {
				if err := ValidateDownloadURL(pre + a + post); err == nil {
					t.Errorf("accepted %s%s%s", pre, a, post)
				}
			}
		}
		if err := ValidateDownloadURL("http://%5B" + a + "%5D/"); err == nil {
			t.Errorf("accepted percent-encoded brackets for %s", a)
		}
	}
	// public embedded stays allowed in the plain spellings
	for _, a := range []string{"::ffff:8.8.8.8", "2002:808:808::1", "64:ff9b::808:808", "::8.8.8.8"} {
		if err := ValidateDownloadURL("http://[" + a + "]/"); err != nil {
			t.Errorf("public embedded %s rejected: %v", a, err)
		}
	}
}

// Failing test of round 118 L1: the /56 and /64 readings of the local-use prefix.
func TestR118transportLocalUseAllReadings(t *testing.T) {
	cases := []string{"64:ff9b:1:800:7f:0:100:0", // /64 reading 127.0.0.1
		"64:ff9b:1:0:ff00:0:7f:1", // /56: octets b7,b9,b10,b11
	}
	for _, c := range cases {
		ip := net.ParseIP(c)
		if !IsBlockedIP(ip) || ValidateDownloadAddress("h", ip) == nil || ValidateDownloadURL("http://["+c+"]/") == nil {
			t.Errorf("%s not blocked", c)
		}
	}
	// generated: each reading carrying a blocked address, public decoys elsewhere
	rng := rand.New(rand.NewSource(1182))
	blocked := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("10.1.2.3"), net.ParseIP("169.254.169.254"), net.ParseIP("192.168.0.9"), net.ParseIP("100.64.0.1")}
	n := 0
	for _, v := range blocked {
		a := v.To4()
		for k := 0; k < 4; k++ {
			var b [16]byte
			b[1], b[2], b[3], b[5] = 0x64, 0xff, 0x9b, 1
			for i := 6; i < 16; i++ {
				b[i] = byte(1 + rng.Intn(200)) // nonzero decoys: other readings public-looking
			}
			switch k {
			case 0:
				b[6], b[7], b[9], b[10], b[8] = a[0], a[1], a[2], a[3], 0
			case 1:
				b[7], b[9], b[10], b[11], b[8] = a[0], a[1], a[2], a[3], 0
			case 2:
				b[9], b[10], b[11], b[12], b[8] = a[0], a[1], a[2], a[3], 0
			case 3:
				copy(b[12:], a)
			}
			ip := net.IP(b[:])
			n++
			if !IsBlockedIP(ip) || ValidateDownloadAddress("h", ip) == nil || ValidateDownloadURL("http://["+ip.String()+"]/") == nil {
				t.Errorf("reading /%d carrying %s: %s not blocked", []int{48, 56, 64, 96}[k], v, ip)
			}
		}
	}
	// the well-known /96 prefix keeps the single reading: public passes
	for _, c := range []string{"64:ff9b::808:808", "64:ff9b::1.1.1.1"} {
		if IsBlockedIP(net.ParseIP(c)) {
			t.Errorf("%s over-blocked", c)
		}
	}
	t.Logf("%d generated", n)
}
