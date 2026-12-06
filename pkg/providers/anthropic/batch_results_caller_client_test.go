package anthropic

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The results download of the provider's own origin runs through the caller's
// HTTPClient: its Transport, and its CheckRedirect, Jar and Timeout, as for the
// other result downloads of the SDK (fileutil.TrustedOriginDownloadOptions).
func batchResultsServer(t *testing.T, onResults func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/messages/batches/b1/results":
			onResults(w, r)
		case "/v1/final":
			_, _ = w.Write([]byte(`{"custom_id":"req-1","result":{"type":"canceled"}}` + "\n"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"b1","type":"message_batch","processing_status":"ended","request_counts":{"processing":0,"succeeded":0,"errored":0,"canceled":1,"expired":0},"created_at":"2024-01-01T00:00:00Z","expires_at":"2024-01-02T00:00:00Z","results_url":"` + srvURL + `/v1/messages/batches/b1/results"}`))
		}
	}))
	t.Cleanup(srv.Close)
	srvURL = srv.URL
	return srv
}

func getBatchResults(t *testing.T, srv *httptest.Server, client *http.Client) error {
	t.Helper()
	p := New(Config{APIKey: "k", BaseURL: srv.URL + "/v1", HTTPClient: client})
	stream, err := p.ExperimentalBatch().DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "b1"})
	if err == nil {
		_, err = stream.Next()
		_ = stream.Close()
	}
	return err
}

func TestAnthropicBatchResultsHonourCallerCheckRedirect(t *testing.T) {
	var hops atomic.Int32
	srv := batchResultsServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/v1/final", http.StatusFound) })
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { hops.Add(1); return http.ErrUseLastResponse }}
	err := getBatchResults(t, srv, client)
	if hops.Load() == 0 {
		t.Fatalf("the caller's CheckRedirect never ran on the results download (err=%v)", err)
	}
}

func TestAnthropicBatchResultsHonourCallerJar(t *testing.T) {
	var gotCookie atomic.Value
	srv := batchResultsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("session"); err == nil {
			gotCookie.Store(c.Value)
		}
		_, _ = w.Write([]byte(`{"custom_id":"req-1","result":{"type":"canceled"}}` + "\n"))
	})
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "from-the-callers-jar", Path: "/"}})
	_ = getBatchResults(t, srv, &http.Client{Jar: jar})
	if v, _ := gotCookie.Load().(string); v != "from-the-callers-jar" {
		t.Fatalf("the caller's Jar cookie did not reach the results download: %q", v)
	}
}

func TestAnthropicBatchResultsHonourCallerTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := batchResultsServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	t.Cleanup(func() { close(release) })
	start := time.Now()
	err := getBatchResults(t, srv, &http.Client{Timeout: 200 * time.Millisecond})
	if err == nil {
		t.Fatal("the results download outlived the caller's client Timeout")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("the caller's client Timeout was not applied (took %v, err=%v)", time.Since(start), err)
	}
}
