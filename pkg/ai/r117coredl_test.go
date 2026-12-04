package ai

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// Contract: a download never sends a request (nor follows a redirect) to a
// private / reserved / non-http(s) target, in any host spelling, with the
// default validator, whether the target is the first URL or a redirect hop.

type r117coredlTransport struct {
	mu       sync.Mutex
	requests []string
	// redirect maps a requested URL to a Location.
	redirect map[string]string
}

func (t *r117coredlTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.requests = append(t.requests, req.URL.String())
	t.mu.Unlock()
	h := http.Header{}
	status := 200
	if loc, ok := t.redirect[req.URL.String()]; ok {
		h.Set("Location", loc)
		status = 302
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Header: h, Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
}

func r117coredlHosts() (private, public []string) {
	private = []string{
		"127.0.0.1", "127.1", "2130706433", "0x7f.0.0.1", "0177.0.0.1", "0x7f000001", "017700000001",
		"localhost", "LOCALHOST", "localhost.", "a.localhost", "b.local", "c.internal", "x.internal.",
		"[::1]", "[::]", "[::ffff:127.0.0.1]", "[::ffff:7f00:1]", "[0:0:0:0:0:ffff:7f00:1]", "[fe80::1]", "[fc00::1]", "[fd00::1]",
		"10.0.0.1", "10.1", "172.16.0.1", "192.168.1.1", "192.168.257", "169.254.169.254", "0xa9.0xfe.0xa9.0xfe", "2852039166",
		"100.64.0.1", "0.0.0.0", "0", "0.1.2.3", "224.0.0.1", "240.0.0.1", "255.255.255.255", "198.18.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1",
		"[64:ff9b::7f00:1]", "[::127.0.0.1]", "[fec0::1]", "[2001:db8::1]", "[ff02::1]",
		"127.0.0.1.", "1.2.3.4.5", "0x7f.0.0.1.", "[::1%25lo0]",
		"dns-private", "dns-mixed", "dns-empty", "dns-zoned", "dns-mapped", "dns-err",
		"127.0.0.1:8080", "user@127.0.0.1", "user:pw@[::1]", "127.0.0.1%2e",
	}
	public = []string{"8.8.8.8", "1.1.1.1", "[2606:4700::1111]", "example.com", "dns-public", "134744072", "0x8.8.8.8", "8.8.8.8."}
	return
}

func r117coredlStubDNS(t *testing.T) {
	old := netLookupHost
	netLookupHost = func(h string) ([]string, error) {
		switch h {
		case "dns-private":
			return []string{"10.0.0.5"}, nil
		case "dns-mixed":
			return []string{"8.8.8.8", "127.0.0.1"}, nil
		case "dns-empty":
			return nil, nil
		case "dns-zoned":
			return []string{"8.8.8.8", "fe80::1%eth0"}, nil
		case "dns-mapped":
			return []string{"::ffff:10.0.0.1"}, nil
		case "dns-err":
			return nil, fmt.Errorf("nx")
		case "dns-public", "example.com":
			return []string{"93.184.216.34"}, nil
		}
		return nil, fmt.Errorf("nx %s", h)
	}
	t.Cleanup(func() { netLookupHost = old })
}

func TestR117coredlNeverRequestsPrivate(t *testing.T) {
	r117coredlStubDNS(t)
	private, public := r117coredlHosts()
	schemes := []string{"http", "https", "HTTP", "ftp", "file", "gopher", "ws", "javascript", ""}
	dl := func(tr *r117coredlTransport, u string) error {
		_, err := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: tr, MaxBytes: 1 << 20})(context.Background(), u)
		return err
	}
	// first URL
	for _, h := range private {
		for _, s := range schemes {
			u := s + "://" + h + "/x"
			tr := &r117coredlTransport{}
			err := dl(tr, u)
			if len(tr.requests) != 0 || err == nil {
				t.Errorf("%s: requests=%v err=%v", u, tr.requests, err)
			}
		}
	}
	for _, h := range public {
		for _, s := range schemes {
			u := s + "://" + h + "/x"
			tr := &r117coredlTransport{}
			err := dl(tr, u)
			ok := s == "http" || s == "https" || s == "HTTP"
			if ok != (err == nil) {
				t.Errorf("public %s: ok=%v err=%v", u, ok, err)
			}
		}
	}
	// redirect hop (relative, absolute, scheme-relative)
	for _, h := range private {
		for _, s := range []string{"http", "https", "ftp", "file"} {
			for _, form := range []string{"abs", "schemeless"} {
				loc := s + "://" + h + "/y"
				if form == "schemeless" {
					loc = "//" + h + "/y"
				}
				tr := &r117coredlTransport{redirect: map[string]string{"https://8.8.8.8/x": loc}}
				err := dl(tr, "https://8.8.8.8/x")
				for _, r := range tr.requests[1:] {
					t.Errorf("redirect to %s followed: %v err=%v", loc, tr.requests, err)
					_ = r
					break
				}
			}
		}
	}
	// chains: public -> public -> private
	for _, h := range private {
		tr := &r117coredlTransport{redirect: map[string]string{
			"https://8.8.8.8/x": "https://1.1.1.1/y",
			"https://1.1.1.1/y": "https://" + h + "/z",
		}}
		_ = dl(tr, "https://8.8.8.8/x")
		if len(tr.requests) > 2 {
			t.Errorf("chain to %s followed: %v", h, tr.requests)
		}
	}
	// redirect loops / long chains terminate
	long := map[string]string{}
	for i := 0; i < 30; i++ {
		long[fmt.Sprintf("https://8.8.8.8/%d", i)] = fmt.Sprintf("https://8.8.8.8/%d", i+1)
	}
	tr := &r117coredlTransport{redirect: long}
	if err := dl(tr, "https://8.8.8.8/0"); err == nil || len(tr.requests) > 12 {
		t.Errorf("long chain: %d requests err=%v", len(tr.requests), err)
	}
	// https->http downgrade
	tr = &r117coredlTransport{redirect: map[string]string{"https://8.8.8.8/x": "http://1.1.1.1/y"}}
	if err := dl(tr, "https://8.8.8.8/x"); err == nil || len(tr.requests) != 1 {
		t.Errorf("downgrade followed: %v %v", tr.requests, err)
	}
}

// size limit cross product: body sizes around MaxBytes, with and without Content-Length.
type r117coredlSizeTransport struct {
	n   int
	cl  bool
	hit int
}

func (t *r117coredlSizeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.hit++
	h := http.Header{}
	cl := int64(-1)
	if t.cl {
		cl = int64(t.n)
		h.Set("Content-Length", fmt.Sprint(t.n))
	}
	return &http.Response{StatusCode: 200, Header: h, ContentLength: cl, Body: io.NopCloser(strings.NewReader(strings.Repeat("a", t.n))), Request: req}, nil
}

func TestR117coredlSizeLimit(t *testing.T) {
	r117coredlStubDNS(t)
	for _, max := range []int64{1, 2, 7, 64} {
		for _, d := range []int64{-2, -1, 0, 1, 2} {
			n := int(max + d)
			if n < 0 {
				continue
			}
			for _, cl := range []bool{false, true} {
				tr := &r117coredlSizeTransport{n: n, cl: cl}
				res, err := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: tr, MaxBytes: max})(context.Background(), "https://example.com/f")
				want := int64(n) <= max
				if want != (err == nil) {
					t.Errorf("max=%d n=%d cl=%v err=%v", max, n, cl, err)
				}
				if err == nil && len(res.Data) != n {
					t.Errorf("len %d != %d", len(res.Data), n)
				}
			}
		}
	}
	_ = net.IPv4len
}
