package fileutil

import (
	"math/rand"
	"net"
	"testing"
)

// r119bits extracts the IPv4 address of an RFC 6052 section 2.2 layout from an
// IPv6 address by BIT positions (not the byte arithmetic of the code): the
// address bits go in order into the listed bit ranges, skipping bits 64..71.
func r119bits(b []byte, ranges [][2]int) [4]byte {
	var out [4]byte
	n := 0
	for _, r := range ranges {
		for bit := r[0]; bit < r[1]; bit++ {
			v := (b[bit/8] >> (7 - uint(bit%8))) & 1
			out[n/8] |= v << (7 - uint(n%8))
			n++
		}
	}
	if n != 32 {
		panic("layout is not 32 bits")
	}
	return out
}

// Round 119: for every address of the NAT64 local-use prefix 64:ff9b:1::/48
// (RFC 8215) the embedded IPv4 addresses judged include EVERY RFC 6052 reading
// (/48, /56, /64, /96), whatever the other bits are (random addresses, zero
// tails, zero encodings), and a literal is refused when any of them is blocked.
func TestR119providersNAT64LocalUseAllReadings(t *testing.T) {
	layouts := map[string][][2]int{
		"/48": {{48, 64}, {72, 88}},
		"/56": {{56, 64}, {72, 96}},
		"/64": {{72, 104}},
		"/96": {{96, 128}},
	}
	rng := rand.New(rand.NewSource(119))
	cells := 0
	for i := 0; i < 20000; i++ {
		b := make([]byte, 16)
		rng.Read(b)
		copy(b, []byte{0, 0x64, 0xff, 0x9b, 0, 1})
		switch i % 4 { // zero some regions: the classic shapes
		case 1:
			for j := 12; j < 16; j++ {
				b[j] = 0
			}
		case 2:
			for j := 6; j < 12; j++ {
				b[j] = 0
			}
		case 3:
			if i%8 == 3 {
				b[8] = 0
			}
		}
		got := map[string]bool{}
		for _, ip := range embeddedIPv4s(net.IP(b)) {
			got[ip.To4().String()] = true
		}
		for name, l := range layouts {
			cells++
			w := r119bits(b, l)
			if !got[net.IPv4(w[0], w[1], w[2], w[3]).String()] {
				t.Fatalf("%x: the %s reading %v is not judged (got %v)", b, name, w, got)
			}
		}
		// a loopback or private reading in ANY position blocks the address
		for name, l := range layouts {
			c := append([]byte(nil), b...)
			// plant 127.0.0.1 where this layout reads, leave the others as random
			bit := 0
			planted := [4]byte{127, 0, 0, 1}
			for _, r := range l {
				for p := r[0]; p < r[1]; p++ {
					v := (planted[bit/8] >> (7 - uint(bit%8))) & 1
					c[p/8] = c[p/8]&^(1<<(7-uint(p%8))) | v<<(7-uint(p%8))
					bit++
				}
			}
			cells++
			if !hasEmbeddedBlockedIPv4(net.IP(c)) {
				t.Fatalf("%x: 127.0.0.1 in the %s reading is not blocked", c, name)
			}
		}
	}
	t.Logf("%d cells", cells)
}
