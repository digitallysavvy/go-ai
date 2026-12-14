package fileutil

import (
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	neturl "net/url"
	"testing"
	"time"
)

// A request to the provider's own origin is made FROM the caller's client:
// its Timeout, its Jar and (after the SDK's rules) its CheckRedirect apply.

func TestTrustedOriginCallerTimeoutApplies(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	opts := TrustedOriginDownloadOptions(srv.URL, &http.Client{Timeout: 50 * time.Millisecond})
	var status pollStatus
	if _, err := PollJSON(t.Context(), srv.URL+"/status", opts, &status); err == nil {
		t.Fatal("the caller's Timeout did not bound the poll")
	}
}

func TestTrustedOriginCallerJarApplies(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	u, _ := neturl.Parse(srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "abc", Path: "/"}})
	opts := TrustedOriginDownloadOptions(srv.URL, &http.Client{Jar: jar})
	var status pollStatus
	if _, err := PollJSON(t.Context(), srv.URL+"/status", opts, &status); err != nil {
		t.Fatal(err)
	}
	if c := <-got; c != "session=abc" {
		t.Fatalf("Cookie = %q, want the jar's cookie", c)
	}
}

// The caller's CheckRedirect runs after the SDK's rules and can refuse a hop
// the SDK allows.
func TestTrustedOriginCallerCheckRedirectCanRefuse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	refuse := errors.New("caller refuses redirects")
	opts := TrustedOriginDownloadOptions(srv.URL, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return refuse }})
	var status pollStatus
	if _, err := PollJSON(t.Context(), srv.URL+"/a", opts, &status); !errors.Is(err, refuse) {
		t.Fatalf("err = %v, want the caller's refusal", err)
	}
	// A caller rule that allows everything does not change the outcome of an allowed hop.
	opts = TrustedOriginDownloadOptions(srv.URL, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }})
	if _, err := PollJSON(t.Context(), srv.URL+"/a", opts, &status); err != nil || status.Status != "ok" {
		t.Fatalf("allowed hop: %v %+v", err, status)
	}
}

// ... and can never allow a hop the SDK refuses: a redirect to an address the
// SDK blocks stays blocked whatever the caller's CheckRedirect returns.
func TestTrustedOriginCallerCheckRedirectCannotAllowWhatSDKRefuses(t *testing.T) {
	hit := make(chan struct{}, 1)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit <- struct{}{}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	opts := TrustedOriginDownloadOptions(srv.URL, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }})
	var status pollStatus
	if _, err := PollJSON(t.Context(), srv.URL+"/a", opts, &status); err == nil {
		t.Fatal("a redirect to another (loopback) origin must stay blocked")
	}
	select {
	case <-hit:
		t.Fatal("the redirect target was requested")
	default:
	}
}
