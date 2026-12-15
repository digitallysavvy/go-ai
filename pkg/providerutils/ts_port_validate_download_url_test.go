package providerutils_test

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS validateDownloadUrl is Go fileutil.ValidateDownloadURL (the SSRF gate the
// download paths call). TS `expect(...).not.toThrow()` is a nil error and
// `toThrow(DownloadError)` is an error that is a *providererrors.DownloadError.
// Each table row is one TS case; its allowed and blocked URLs are the TS
// inputs verbatim.
func TestTSPortValidateDownloadURL(t *testing.T) {
	for _, row := range []struct {
		name    string
		allowed []string
		blocked []string
	}{
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow https URLs
		{name: "allows https URLs", allowed: []string{"https://example.com/image.png"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow http URLs
		{name: "allows http URLs", allowed: []string{"http://example.com/image.png"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow URLs without an .internal hostname suffix: %s
		{name: "allows URLs without an .internal hostname suffix", allowed: []string{
			"https://internal.example.com/file",
			"https://service.internal.example.com/file",
			"https://service.notinternal/file",
			"https://example.com/service.internal",
		}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow public IP addresses
		{name: "allows public IP addresses", allowed: []string{"https://8.8.8.8/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow URLs with ports
		{name: "allows URLs with ports", allowed: []string{"https://example.com:8080/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > allowed URLs > should allow data URLs
		{name: "allows data URLs", allowed: []string{"data:text/plain;base64,aGVsbG8="}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked protocols > should block file:// URLs
		{name: "blocks file URLs", blocked: []string{"file:///etc/passwd"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked protocols > should block ftp:// URLs
		{name: "blocks ftp URLs", blocked: []string{"ftp://example.com/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked protocols > should block javascript: URLs
		{name: "blocks javascript URLs", blocked: []string{"javascript:alert(1)"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > malformed URLs > should block invalid URLs
		{name: "blocks invalid URLs", blocked: []string{"not-a-url"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked hostnames > should block localhost
		{name: "blocks localhost", blocked: []string{"http://localhost/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked hostnames > should block localhost with port
		{name: "blocks localhost with port", blocked: []string{"http://localhost:3000/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked hostnames > should block .local domains
		{name: "blocks .local domains", blocked: []string{"http://myhost.local/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked hostnames > should block .localhost domains
		{name: "blocks .localhost domains", blocked: []string{"http://app.localhost/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked hostnames > should block .internal hostnames: %s
		{name: "blocks .internal hostnames", blocked: []string{
			"http://metadata.google.internal/file",
			"https://service.namespace.internal/file",
			"https://SERVICE.INTERNAL/file",
			"https://service.internal./file",
			"http://service.internal:8080/file",
		}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 127.0.0.1 (loopback)
		{name: "blocks 127.0.0.1 loopback", blocked: []string{"http://127.0.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 127.x.x.x range
		{name: "blocks 127.x.x.x range", blocked: []string{"http://127.255.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 10.x.x.x (private)
		{name: "blocks 10.x.x.x private", blocked: []string{"http://10.0.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 172.16.x.x - 172.31.x.x (private)
		{name: "blocks 172.16-172.31 private", blocked: []string{"http://172.16.0.1/file", "http://172.31.255.255/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should allow 172.15.x.x and 172.32.x.x (public)
		{name: "allows 172.15.x.x and 172.32.x.x public", allowed: []string{"http://172.15.0.1/file", "http://172.32.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 192.168.x.x (private)
		{name: "blocks 192.168.x.x private", blocked: []string{"http://192.168.1.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 169.254.x.x (link-local / cloud metadata)
		{name: "blocks 169.254.x.x link-local metadata", blocked: []string{"http://169.254.169.254/latest/meta-data/"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 0.0.0.0
		{name: "blocks 0.0.0.0", blocked: []string{"http://0.0.0.0/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block 224.0.0.0/4 (multicast)
		{name: "blocks 224.0.0.0/4 multicast", blocked: []string{"http://224.0.0.1/file", "http://239.255.255.250/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv4 addresses > should block the TEST-NET documentation ranges
		{name: "blocks the TEST-NET documentation ranges",
			blocked: []string{"http://192.0.2.1/file", "http://198.51.100.1/file", "http://203.0.113.1/file"},
			allowed: []string{"http://192.0.3.1/file", "http://198.51.101.1/file", "http://203.0.114.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block ::1 (loopback)
		{name: "blocks ::1 loopback", blocked: []string{"http://[::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block :: (unspecified)
		{name: "blocks :: unspecified", blocked: []string{"http://[::]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block fc00::/7 (unique local)
		{name: "blocks fc00::/7 unique local", blocked: []string{"http://[fc00::1]/file", "http://[fd12::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block fe80::/10 (link-local)
		{name: "blocks fe80::/10 link-local", blocked: []string{"http://[fe80::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block 2001:db8::/32 (documentation)
		{name: "blocks 2001:db8::/32 documentation", blocked: []string{"http://[2001:db8::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > blocked IPv6 addresses > should block 3fff::/20 (documentation, RFC 9637)
		{name: "blocks 3fff::/20 documentation",
			blocked: []string{"http://[3fff::1]/file", "http://[3fff:fff::1]/file"},
			allowed: []string{"http://[3fff:1000::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv4-mapped IPv6 addresses > should block ::ffff:127.0.0.1
		{name: "blocks ::ffff:127.0.0.1", blocked: []string{"http://[::ffff:127.0.0.1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv4-mapped IPv6 addresses > should block ::ffff:10.0.0.1
		{name: "blocks ::ffff:10.0.0.1", blocked: []string{"http://[::ffff:10.0.0.1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv4-mapped IPv6 addresses > should block ::ffff:169.254.169.254
		{name: "blocks ::ffff:169.254.169.254", blocked: []string{"http://[::ffff:169.254.169.254]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv4-mapped IPv6 addresses > should allow ::ffff: with public IP
		{name: "allows ::ffff: with public IP", allowed: []string{"http://[::ffff:8.8.8.8]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > trailing-dot hostnames > should block localhost. (trailing dot)
		{name: "blocks localhost. trailing dot", blocked: []string{"http://localhost./file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > trailing-dot hostnames > should block .local. (trailing dot)
		{name: "blocks .local. trailing dot", blocked: []string{"http://myhost.local./file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > trailing-dot hostnames > should block .localhost. (trailing dot)
		{name: "blocks .localhost. trailing dot", blocked: []string{"http://app.localhost./file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > trailing-dot hostnames > should still allow public hosts with a trailing dot
		{name: "allows public hosts with a trailing dot", allowed: []string{"https://example.com./image.png"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > non-dotted IPv4 notations > should block decimal 2130706433 (127.0.0.1)
		{name: "blocks decimal 2130706433", blocked: []string{"http://2130706433/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > non-dotted IPv4 notations > should block hex 0x7f000001 (127.0.0.1)
		{name: "blocks hex 0x7f000001", blocked: []string{"http://0x7f000001/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > non-dotted IPv4 notations > should block octal 0177.0.0.1 (127.0.0.1)
		{name: "blocks octal 0177.0.0.1", blocked: []string{"http://0177.0.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should block IPv4-compatible ::127.0.0.1
		{name: "blocks IPv4-compatible ::127.0.0.1", blocked: []string{"http://[::127.0.0.1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should block IPv4-translated ::ffff:0:127.0.0.1
		{name: "blocks IPv4-translated ::ffff:0:127.0.0.1", blocked: []string{"http://[::ffff:0:127.0.0.1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should block NAT64 64:ff9b::127.0.0.1
		{name: "blocks NAT64 64:ff9b::127.0.0.1", blocked: []string{"http://[64:ff9b::127.0.0.1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should block NAT64 64:ff9b::169.254.169.254 (metadata)
		{name: "blocks NAT64 64:ff9b::169.254.169.254", blocked: []string{"http://[64:ff9b::169.254.169.254]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should block NAT64 local-use 64:ff9b:1::169.254.169.254
		{name: "blocks NAT64 local-use 64:ff9b:1::169.254.169.254", blocked: []string{"http://[64:ff9b:1::169.254.169.254]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should allow NAT64 with a public embedded IPv4
		{name: "allows NAT64 with a public embedded IPv4", allowed: []string{"http://[64:ff9b::8.8.8.8]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > IPv6 with embedded IPv4 > should allow a regular public IPv6 address
		{name: "allows a regular public IPv6 address", allowed: []string{"http://[2606:4700::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv4 ranges > should block 100.64.0.0/10 (CGNAT)
		{name: "blocks 100.64.0.0/10 CGNAT", blocked: []string{"http://100.64.0.1/file", "http://100.127.255.255/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv4 ranges > should allow 100.63.x.x and 100.128.x.x (public)
		{name: "allows 100.63.x.x and 100.128.x.x public", allowed: []string{"http://100.63.0.1/file", "http://100.128.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv4 ranges > should block 198.18.0.0/15 (benchmarking)
		{name: "blocks 198.18.0.0/15 benchmarking", blocked: []string{"http://198.18.0.1/file", "http://198.19.255.255/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv4 ranges > should block 192.0.0.0/24 (IETF protocol assignments)
		{name: "blocks 192.0.0.0/24 IETF protocol assignments", blocked: []string{"http://192.0.0.1/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv4 ranges > should block 240.0.0.0/4 (reserved) and the broadcast address
		{name: "blocks 240.0.0.0/4 reserved and broadcast", blocked: []string{"http://240.0.0.1/file", "http://255.255.255.255/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv6 ranges > should block fec0::/10 (site-local)
		{name: "blocks fec0::/10 site-local", blocked: []string{"http://[fec0::1]/file"}},
		// TS: packages/provider-utils/src/validate-download-url.test.ts :: validateDownloadUrl > additional reserved IPv6 ranges > should block ff00::/8 (multicast)
		{name: "blocks ff00::/8 multicast", blocked: []string{"http://[ff02::1]/file"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, u := range row.allowed {
				if err := fileutil.ValidateDownloadURL(u); err != nil {
					t.Errorf("ValidateDownloadURL(%q) = %v, want nil", u, err)
				}
			}
			for _, u := range row.blocked {
				err := fileutil.ValidateDownloadURL(u)
				var de *providererrors.DownloadError
				if !errors.As(err, &de) {
					t.Errorf("ValidateDownloadURL(%q) = %v, want a DownloadError", u, err)
				}
			}
		})
	}
}
