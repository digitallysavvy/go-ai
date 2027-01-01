package mistral

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
// request paths do not, nothing is added or stripped, and a base that
// already ends in /v1 keeps working.
func TestBaseURLIsUsedAsGiven(t *testing.T) {
	endpoints := map[string]func(p *Provider){
		"/chat/completions": func(p *Provider) {
			m, _ := p.LanguageModel("m")
			_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		},
		"/conversations": func(p *Provider) {
			_, _ = p.ConversationModel("m").DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		},
		"/embeddings": func(p *Provider) {
			m, _ := p.EmbeddingModel("m")
			_, _ = m.DoEmbed(context.Background(), "x", nil)
		},
		"/audio/speech": func(p *Provider) {
			m, _ := p.SpeechModel("m")
			_, _ = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "x"})
		},
		"/audio/transcriptions": func(p *Provider) {
			m, _ := p.TranscriptionModel("m")
			_, _ = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
		},
	}
	for name, base := range map[string]struct{ base, prefix string }{
		"default":        {"", "https://api.mistral.ai/v1"},
		"custom version": {"https://proxy.test/proxy/v2", "https://proxy.test/proxy/v2"},
		"trailing slash": {"https://proxy.test/proxy/v2/", "https://proxy.test/proxy/v2"},
		"host only":      {"https://proxy.test", "https://proxy.test"},
		"ends in v1":     {"https://proxy.test/v1", "https://proxy.test/v1"},
	} {
		for path, call := range endpoints {
			t.Run(name+path, func(t *testing.T) {
				var urls []string
				rt := rtFunc(func(r *http.Request) (*http.Response, error) {
					urls = append(urls, r.URL.String())
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
				})
				call(New(Config{APIKey: "k", BaseURL: base.base, HTTPClient: &http.Client{Transport: rt}}))
				if len(urls) == 0 || strings.SplitN(urls[0], "?", 2)[0] != base.prefix+path {
					t.Fatalf("urls = %v, want %s%s", urls, base.prefix, path)
				}
			})
		}
	}
}

// Ruling 19 for the voice session endpoints: POST /audio/sessions and
// DELETE /audio/sessions/{id} use the base URL as given.
func TestRealtimeSessionsUseBaseAsGiven(t *testing.T) {
	for name, base := range map[string]struct{ base, prefix string }{
		"default":        {"", "https://api.mistral.ai/v1"},
		"custom version": {"https://proxy.test/proxy/v2", "https://proxy.test/proxy/v2"},
		"trailing slash": {"https://proxy.test/proxy/v2/", "https://proxy.test/proxy/v2"},
		"host only":      {"https://proxy.test", "https://proxy.test"},
		"ends in v1":     {"https://proxy.test/v1", "https://proxy.test/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			var reqs []string
			rt := rtFunc(func(r *http.Request) (*http.Response, error) {
				reqs = append(reqs, r.Method+" "+r.URL.String())
				body := `{"id":"s1","participant_token":"t","server_url":"wss://x"}`
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			rs := New(Config{APIKey: "k", BaseURL: base.base, HTTPClient: &http.Client{Transport: rt}}).ExperimentalRealtime()
			if _, err := rs.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "m"}); err != nil {
				t.Fatal(err)
			}
			if err := rs.CloseSession(context.Background(), "s1"); err != nil {
				t.Fatal(err)
			}
			want := []string{"POST " + base.prefix + "/audio/sessions", "DELETE " + base.prefix + "/audio/sessions/s1"}
			if len(reqs) != 2 || reqs[0] != want[0] || reqs[1] != want[1] {
				t.Fatalf("requests = %v, want %v", reqs, want)
			}
		})
	}
}

// The realtime transcription WebSocket URL uses the base URL as given.
func TestRealtimeTranscriptionURLUsesBaseAsGiven(t *testing.T) {
	for base, want := range map[string]string{
		"https://api.mistral.ai/v1":   "wss://api.mistral.ai/v1/audio/transcriptions/realtime?model=m",
		"https://proxy.test/proxy/v2": "wss://proxy.test/proxy/v2/audio/transcriptions/realtime?model=m",
		"https://proxy.test":          "wss://proxy.test/audio/transcriptions/realtime?model=m",
	} {
		if got, err := mistralRealtimeTranscriptionURL(base, "m"); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", base, got, err, want)
		}
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
