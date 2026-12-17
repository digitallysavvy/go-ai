package groq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS withoutTrailingSlash(baseURL): a trailing slash must not produce "//".
func TestBaseURLTrailingSlashTrimmed(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL + "/"})
	if _, err := p.Client().Do(context.Background(), internalhttp.Request{Method: http.MethodPost, Path: "/chat/completions", Body: map[string]interface{}{}}); err != nil {
		t.Fatal(err)
	}
	if path != "/chat/completions" {
		t.Fatalf("path = %q", path)
	}
}

// Ruling 19: the base URL is used as given (TS): the default carries /v1,
// request paths do not, and nothing is added or stripped.
func TestBaseURLIsUsedAsGiven(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	for base, want := range map[string]string{
		srv.URL + "/v1":       "/v1/chat/completions",
		srv.URL + "/v1/":      "/v1/chat/completions",
		srv.URL + "/proxy/v2": "/proxy/v2/chat/completions",
		srv.URL:               "/chat/completions",
	} {
		p := New(Config{APIKey: "k", BaseURL: base})
		m, _ := p.LanguageModel("m")
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if path != want {
			t.Fatalf("base %q: path = %q, want %q", base, path, want)
		}
	}
}

// The default URL is unchanged on the wire.
func TestDefaultBaseURLOnTheWire(t *testing.T) {
	var urls []string
	rt := http.RoundTripper(rtFunc(func(r *http.Request) (*http.Response, error) {
		urls = append(urls, r.URL.String())
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	}))
	p := New(Config{APIKey: "k", HTTPClient: &http.Client{Transport: rt}})
	m, _ := p.LanguageModel("m")
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	tm := NewTranscriptionModel(p, "whisper-large-v3")
	_, _ = tm.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
	want := []string{"https://api.groq.com/openai/v1/chat/completions", "https://api.groq.com/openai/v1/audio/transcriptions"}
	if len(urls) != 2 || urls[0] != want[0] || urls[1] != want[1] {
		t.Fatalf("urls = %v, want %v", urls, want)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
