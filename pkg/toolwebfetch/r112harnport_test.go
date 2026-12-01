package toolwebfetch

import (
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providerrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// r112harnportChain serves a redirect chain: hop i answers 302 with
// Location targets[i]; the answer after the last target is a 200 document.
// It records every URL the transport was asked for.
func r112harnportChain(targets ...string) (*fakeTransport, *[]string) {
	var urls []string
	n := 0
	ft := &fakeTransport{}
	ft.handler = func(req *http.Request) (*http.Response, error) {
		ft.mu.Lock()
		urls = append(urls, req.URL.String())
		i := n
		n++
		ft.mu.Unlock()
		if i < len(targets) {
			return response(302, "", "Location", targets[i]), nil
		}
		return response(200, "final", "Content-Type", "text/plain"), nil
	}
	return ft, &urls
}

// Every redirect hop, not only the first, goes through the domain filter and
// the private-address validation before it is requested (doc comment of
// Options.RequireURLInUserMessage; TS 89d5413edc). The hop that escapes is
// never sent to the transport.
func TestR112harnportEveryRedirectHopIsValidatedBeforeItIsRequested(t *testing.T) {
	bad := []struct{ name, target string }{
		{"loopback", "http://127.0.0.1/"},
		{"loopback short form", "http://127.1/"},
		{"decimal loopback", "http://2130706433/"},
		{"hex loopback", "http://0x7f000001/"},
		{"cloud metadata", "http://169.254.169.254/latest/meta-data/"},
		{"private 10/8", "http://10.0.0.1/"},
		{"private 192.168", "https://192.168.1.1/"},
		{"unspecified", "http://0.0.0.0/"},
		{"ipv6 loopback", "http://[::1]/"},
		{"ipv4-mapped ipv6 loopback", "http://[::ffff:127.0.0.1]/"},
		{"ipv6 unique local", "http://[fd00::1]/"},
		{"localhost", "http://localhost/"},
		{"localhost subdomain", "http://app.localhost/"},
		{"internal suffix", "http://db.internal/"},
		{"local suffix", "http://printer.local/"},
		{"protocol-relative metadata", "//169.254.169.254/"},
		{"percent-encoded localhost", "http://%6c%6f%63%61%6c%68%6f%73%74/"},
		{"trailing-dot localhost", "http://localhost./"},
		{"file scheme", "file:///etc/passwd"},
		{"ftp scheme", "ftp://example.net/x"},
		{"javascript scheme", "javascript:alert(1)"},
		{"octal loopback", "http://0177.0.0.1/"},
		{"ipv4-mapped ipv6 hex", "http://[::ffff:7f00:1]/"},
		{"trailing-dot ipv4 loopback", "http://127.0.0.1./"},
		{"userinfo hides loopback", "http://example.com@127.0.0.1/"},
	}
	for _, depth := range []int{0, 1, 3} {
		for _, c := range bad {
			// depth public hops, then the bad hop: the public ones are
			// requested, the bad one and everything after it never is.
			targets := make([]string, 0, depth+1)
			for i := 0; i < depth; i++ {
				targets = append(targets, "https://example.com/hop"+string(rune('a'+i)))
			}
			targets = append(targets, c.target)
			ft, urls := r112harnportChain(targets...)
			tool := newTool(t, Options{Transport: ft})
			out := run(t, tool, "https://example.com/start", 0)
			if _, isDoc := out.(DocumentOutput); isDoc {
				t.Errorf("depth %d %s: the redirect to %q was followed: %#v", depth, c.name, c.target, out)
				continue
			}
			if got, want := len(*urls), depth+1; got != want {
				t.Errorf("depth %d %s: %d requests %q, want %d (the bad hop must not be requested)", depth, c.name, got, *urls, want)
			}
		}
	}
}

// The domain filter judges each hop; a later hop that leaves AllowedDomains,
// or enters BlockedDomains, stops the fetch there with the redirect message.
func TestR112harnportRedirectHopsFollowTheDomainFilter(t *testing.T) {
	t.Run("allowed list, second hop leaves it", func(t *testing.T) {
		ft, urls := r112harnportChain("https://docs.example.com/a", "https://evil.example.net/b", "https://example.com/c")
		tool := newTool(t, Options{Transport: ft, AllowedDomains: []string{"example.com"}})
		e := errOut(t, run(t, tool, "https://example.com/start", 0), "url_not_allowed")
		if e.Message != "The URL redirected to a domain that is not allowed." || len(*urls) != 2 {
			t.Fatalf("message %q, requests %q", e.Message, *urls)
		}
	})
	t.Run("blocked list, third hop enters it", func(t *testing.T) {
		ft, urls := r112harnportChain("https://a.example.org/", "https://b.example.org/", "https://tracker.bad.test/x")
		tool := newTool(t, Options{Transport: ft, BlockedDomains: []string{"bad.test"}})
		e := errOut(t, run(t, tool, "https://example.com/start", 0), "url_not_allowed")
		if e.Message != "The URL redirected to a domain that is not allowed." || len(*urls) != 3 {
			t.Fatalf("message %q, requests %q", e.Message, *urls)
		}
	})
	t.Run("a hop that stays allowed is followed to the end", func(t *testing.T) {
		ft, _ := r112harnportChain("https://docs.example.com/a", "/b")
		tool := newTool(t, Options{Transport: ft, AllowedDomains: []string{"example.com"}})
		d := doc(t, run(t, tool, "https://example.com/start", 0))
		if d.FinalURL != "https://docs.example.com/b" {
			t.Fatalf("final = %q", d.FinalURL)
		}
	})
	t.Run("host case and trailing dot do not slip past the allowed list", func(t *testing.T) {
		for _, target := range []string{"https://EVIL.test/", "https://evil.test./", "https://example.com.evil.test/", "https://notexample.com/"} {
			ft, urls := r112harnportChain(target)
			tool := newTool(t, Options{Transport: ft, AllowedDomains: []string{"example.com"}})
			errOut(t, run(t, tool, "https://example.com/start", 0), "url_not_allowed")
			if len(*urls) != 1 {
				t.Errorf("%s: requests %q", target, *urls)
			}
		}
	})
}

// A hop whose host resolves to a private address is rejected by the
// transport at connect time (DownloadError) on every hop, not only the first.
func TestR112harnportLaterHopResolvingPrivateIsNotAllowed(t *testing.T) {
	ft := &fakeTransport{}
	ft.handler = func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "rebind.example.net" {
			return nil, providerrors.NewDownloadError("rebind.example.net", 0, "", "Hostname rebind.example.net resolved to disallowed IP address 10.0.0.1", nil)
		}
		return response(302, "", "Location", "https://rebind.example.net/x"), nil
	}
	errOut(t, run(t, newTool(t, Options{Transport: ft}), "https://example.com/start", 0), "url_not_allowed")
}

// The hop limit: five redirects are followed, the sixth is too_many_redirects
// and nothing further is requested. A chain of exactly five redirects still
// succeeds.
func TestR112harnportRedirectHopLimit(t *testing.T) {
	five := []string{"/1", "/2", "/3", "/4", "/5"}
	ft, urls := r112harnportChain(five...)
	d := doc(t, run(t, newTool(t, Options{Transport: ft}), "https://example.com/start", 0))
	if d.FinalURL != "https://example.com/5" || len(*urls) != 6 {
		t.Fatalf("final %q, requests %d", d.FinalURL, len(*urls))
	}
	ft, urls = r112harnportChain(append(five, "/6")...)
	e := errOut(t, run(t, newTool(t, Options{Transport: ft}), "https://example.com/start", 0), "too_many_redirects")
	if len(*urls) != 6 || !strings.Contains(e.Message, "5 redirects") {
		t.Fatalf("requests %d, message %q", len(*urls), e.Message)
	}
	// A loop never ends the process: the limit stops it.
	loop := &fakeTransport{handler: func(*http.Request) (*http.Response, error) {
		return response(302, "", "Location", "https://example.com/start"), nil
	}}
	errOut(t, run(t, newTool(t, Options{Transport: loop}), "https://example.com/start", 0), "too_many_redirects")
	if loop.count() != 6 {
		t.Fatalf("loop requests = %d", loop.count())
	}
}

// requireUrlInUserMessage checks only the URL the model requested: an allowed
// user-message URL that redirects to a URL absent from the user messages is
// still followed (the redirect target is bound by the domain filter and the
// address validation only). The doc comment says exactly this.
func TestR112harnportRequireURLInUserMessageChecksOnlyTheFirstURL(t *testing.T) {
	ft, urls := r112harnportChain("https://other.example.org/page")
	tool := newTool(t, Options{Transport: ft, RequireURLInUserMessage: true})
	d := doc(t, run(t, tool, "https://example.com/start", 0, userMessage("read https://example.com/start")))
	if d.FinalURL != "https://other.example.org/page" || len(*urls) != 2 {
		t.Fatalf("final %q, requests %q", d.FinalURL, *urls)
	}
	// The requested URL itself must still be in a user message.
	ft2, urls2 := r112harnportChain()
	tool2 := newTool(t, Options{Transport: ft2, RequireURLInUserMessage: true})
	errOut(t, run(t, tool2, "https://example.com/start", 0, userMessage("read https://other.example.org/")), "url_not_in_user_message")
	if len(*urls2) != 0 {
		t.Fatalf("requests = %q, want none", *urls2)
	}
	// With AllowedDomains the redirect target is restricted as well.
	ft3, _ := r112harnportChain("https://other.example.org/page")
	tool3 := newTool(t, Options{Transport: ft3, RequireURLInUserMessage: true, AllowedDomains: []string{"example.com"}})
	errOut(t, run(t, tool3, "https://example.com/start", 0, userMessage("read https://example.com/start")), "url_not_allowed")
}

// WHATWG reads "\\" as "/" in a special-scheme URL, so a backslash cannot move
// the host to what follows it: the host stays example.com and the request is
// the public one (the same reading TS new URL gives).
func TestR112harnportBackslashRedirectKeepsTheHostBeforeIt(t *testing.T) {
	ft, urls := r112harnportChain("http://example.com\\@127.0.0.1/")
	d := doc(t, run(t, newTool(t, Options{Transport: ft}), "https://example.com/start", 0))
	if d.FinalURL != "http://example.com/@127.0.0.1/" || len(*urls) != 2 || (*urls)[1] != "http://example.com/@127.0.0.1/" {
		t.Fatalf("final %q requests %q", d.FinalURL, *urls)
	}
}

// A data: hop passes the address validation (no network), as in TS, but it
// is never a way around the domain filter or onto the network: with a domain
// filter it is rejected, and the default transport cannot fetch it.
func TestR112harnportDataRedirectHop(t *testing.T) {
	ft, _ := r112harnportChain("data:text/plain,hello")
	tool := newTool(t, Options{Transport: ft, AllowedDomains: []string{"example.com"}})
	errOut(t, run(t, tool, "https://example.com/start", 0), "url_not_allowed")
	tool = newTool(t, Options{Transport: ft, BlockedDomains: []string{"bad.test"}})
	_ = run(t, tool, "https://example.com/start", 0)

	req, err := http.NewRequest(http.MethodGet, "data:text/plain,hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := fileutil.SafeTransport().RoundTrip(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the default transport fetched a data: URL: %v", resp.Status)
	}
}
