package bfl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type recordingTransport struct {
	mu   sync.Mutex
	reqs []string
}

func (r *recordingTransport) RoundTrip(q *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, q.Method+" "+q.URL.Path)
	r.mu.Unlock()
	return http.DefaultTransport.RoundTrip(q)
}

func (r *recordingTransport) saw(want string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.reqs {
		if q == want {
			return true
		}
	}
	return false
}

// Requests to the provider's own configured origin (submit, status poll and the
// result fetch on that origin) go through the caller's HTTPClient (TS fetch).
func TestBFLPollGoesThroughCallerClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"id":"req-1","polling_url":"http://` + r.Host + `/get_result"}`))
		case r.URL.Path == "/get_result":
			_, _ = w.Write([]byte(`{"id":"req-1","status":"Ready","result":{"sample":"http://` + r.Host + `/sample.png","seed":1}}`))
		case r.URL.Path == "/sample.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	rec := &recordingTransport{}
	p := New(Config{APIKey: "k", BaseURL: server.URL, HTTPClient: &http.Client{Transport: rec}})
	if _, err := NewImageModel(p, "flux-pro").DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"POST /flux-pro", "GET /get_result", "GET /sample.png"} {
		if !rec.saw(want) {
			t.Errorf("%q did not go through the caller's HTTPClient: saw %v", want, rec.reqs)
		}
	}
}

// The video model's status poll too.
func TestBFLVideoStatusPollGoesThroughCallerClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"Pending"}`))
	}))
	defer server.Close()
	rec := &recordingTransport{}
	p := New(Config{APIKey: "k", BaseURL: server.URL, HTTPClient: &http.Client{Transport: rec}})
	m := &VideoModel{provider: p}
	if _, _, err := m.fetchStatusJSON(context.Background(), server.URL+"/get_result", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if !rec.saw("GET /get_result") {
		t.Fatalf("the status poll bypassed the caller's HTTPClient: saw %v", rec.reqs)
	}
}
