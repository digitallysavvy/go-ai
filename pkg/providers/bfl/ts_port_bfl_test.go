package bfl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/black-forest-labs/src/black-forest-labs-image-model.test.ts :: BlackForestLabsImageModel > constructor > exposes correct provider and model information
func TestTSPortBFLImageModelInfo(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "k"}), "flux-2-pro")
	if m.Provider() != "black-forest-labs.image" || m.ModelID() != "flux-2-pro" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-image-model.test.ts :: BlackForestLabsImageModel > doGenerate > enforces pollTimeoutMillis while a polling request is pending
func TestTSPortBFLPollTimeoutEnforcedWhilePollPending(t *testing.T) {
	canceled := make(chan struct{})
	var once sync.Once
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/flux-2-pro" {
			_, _ = w.Write([]byte(`{"id":"req-123","polling_url":"` + srv.URL + `/poll"}`))
			return
		}
		<-r.Context().Done()
		once.Do(func() { close(canceled) })
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL, PollIntervalMillis: 10, PollTimeoutMillis: 25}), "flux-2-pro").
		DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", AspectRatio: "1:1"})
	if err == nil || !strings.Contains(err.Error(), "Black Forest Labs generation timed out.") {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(20 * time.Second):
		t.Fatal("the pending poll request was not aborted")
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-provider.test.ts :: BlackForestLabs provider > creates image models via .image and .imageModel
func TestTSPortBFLProviderCreatesImageModels(t *testing.T) {
	p := New(Config{APIKey: "k"})
	a, err := p.ImageModel("flux-pro-1.1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.ImageModel("flux-pro-1.1-ultra")
	if err != nil {
		t.Fatal(err)
	}
	if a.Provider() != "black-forest-labs.image" || a.ModelID() != "flux-pro-1.1" || b.ModelID() != "flux-pro-1.1-ultra" || a.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q %q", a.Provider(), a.ModelID(), b.ModelID(), a.SpecificationVersion())
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-provider.test.ts :: BlackForestLabs provider > creates video models via .video and .videoModel
func TestTSPortBFLProviderCreatesVideoModels(t *testing.T) {
	p := New(Config{APIKey: "k"})
	m, err := p.VideoModel("flux-3-video")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "black-forest-labs.video" || m.ModelID() != "flux-3-video" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
	if max := m.MaxVideosPerCall(); max == nil || *max != 1 {
		t.Fatalf("MaxVideosPerCall = %v", max)
	}
	if _, ok := m.(provider.VideoModelStarter); !ok {
		t.Fatal("video model has no DoStart")
	}
	if _, ok := m.(provider.VideoModelStatusChecker); !ok {
		t.Fatal("video model has no DoStatus")
	}
}

// bflVideoServer serves a submit, a poll and no download.
func bflVideoServer(t *testing.T, poll func(w http.ResponseWriter, n int)) (*httptest.Server, *[]*http.Request, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var reqs []*http.Request
	var bodies []string
	var n int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&b)
		raw, _ := json.Marshal(b)
		mu.Lock()
		reqs = append(reqs, r.Clone(context.Background()))
		bodies = append(bodies, string(raw))
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/flux-3-video":
			_, _ = w.Write([]byte(`{"id":"req-123","polling_url":"` + srv.URL + `/video-poll"}`))
		case "/video-poll":
			poll(w, int(atomic.AddInt32(&n, 1)))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs, &bodies
}

// TS: packages/black-forest-labs/src/black-forest-labs-provider.test.ts :: BlackForestLabs provider > configures baseURL and headers correctly for video models
func TestTSPortBFLProviderVideoBaseURLAndHeaders(t *testing.T) {
	srv, reqs, bodies := bflVideoServer(t, func(w http.ResponseWriter, _ int) {
		_, _ = w.Write([]byte(`{"status":"Ready","result":{"sample":"https://api.example.com/video.mp4"}}`))
	})
	p := New(Config{APIKey: "test-api-key", BaseURL: srv.URL + "/v1", Headers: map[string]string{"x-extra-header": "extra"}, PollIntervalMillis: 1})
	m, err := p.VideoModel("flux-3-video")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "A white kitten chases a butterfly across a sunlit garden."})
	if err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 2 {
		t.Fatalf("%d requests, want submit and poll only", len(*reqs))
	}
	r := (*reqs)[0]
	if r.Method != http.MethodPost || r.URL.Path != "/v1/flux-3-video" || r.Header.Get("x-key") != "test-api-key" || r.Header.Get("x-extra-header") != "extra" || !strings.Contains(r.Header.Get("User-Agent"), "ai-sdk-black-forest-labs/") {
		t.Fatalf("submit = %s %s %v", r.Method, r.URL.Path, r.Header)
	}
	if (*bodies)[0] != `{"mode":"t2v","prompt":"A white kitten chases a butterfly across a sunlit garden."}` {
		t.Fatalf("body = %s", (*bodies)[0])
	}
	if len(res.Videos) != 1 || res.Videos[0].URL != "https://api.example.com/video.mp4" || res.Videos[0].MediaType != "video/mp4" {
		t.Fatalf("videos = %+v", res.Videos)
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-provider.test.ts :: BlackForestLabs provider > uses provider polling options for video timeout behavior
func TestTSPortBFLProviderVideoPollingOptions(t *testing.T) {
	srv, _, _ := bflVideoServer(t, func(w http.ResponseWriter, _ int) { _, _ = w.Write([]byte(`{"status":"Generating"}`)) })
	p := New(Config{APIKey: "k", BaseURL: srv.URL + "/v1", PollIntervalMillis: 10, PollTimeoutMillis: 25})
	m, _ := p.VideoModel("flux-3-video")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "Black Forest Labs video generation timed out after 25ms. Request id: req-123") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-provider.test.ts :: BlackForestLabs provider > throws NoSuchModelError for unsupported model types
func TestTSPortBFLProviderNoSuchModel(t *testing.T) {
	p := New(Config{APIKey: "k"})
	for _, tc := range []struct {
		kind string
		err  error
	}{
		{"languageModel", func() error { _, e := p.LanguageModel("some-id"); return e }()},
		{"embeddingModel", func() error { _, e := p.EmbeddingModel("some-id"); return e }()},
	} {
		var nsm *providererrors.NoSuchModelError
		if !errors.As(tc.err, &nsm) || !strings.Contains(tc.err.Error(), "No such "+tc.kind) {
			t.Fatalf("%s: %v", tc.kind, tc.err)
		}
	}
}

// bflRejectsVideoOptions asserts the options fail before any request.
func bflRejectsVideoOptions(t *testing.T, opts map[string]interface{}, duration *float64) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { atomic.AddInt32(&calls, 1) }))
	defer srv.Close()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL, PollIntervalMillis: 1}).VideoModel("flux-3-video")
	_, err := m.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{
		Prompt: "x", Duration: duration, ProviderOptions: map[string]interface{}{"blackForestLabs": opts},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid blackForestLabs provider options") || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("%v: err = %v, calls = %d", opts, err, calls)
	}
}

// TS: packages/black-forest-labs/src/black-forest-labs-video-model.test.ts :: BlackForestLabsVideoModel > keyframes provider option > should reject more than 10 keyframes
func TestTSPortBFLVideoRejectsMoreThanTenKeyframes(t *testing.T) {
	kf := make([]interface{}, 12)
	for i := range kf {
		kf[i] = "https://cdn.example.com/x.png"
	}
	d := 10.0
	bflRejectsVideoOptions(t, map[string]interface{}{"keyframes": kf}, &d)
}

func TestTSPortBFLVideoRejectsInvalidKeyframes(t *testing.T) {
	// TS: packages/black-forest-labs/src/black-forest-labs-video-model.test.ts :: BlackForestLabsVideoModel > keyframes provider option > should reject %s
	t.Run("invalid keyframes", func(t *testing.T) {
		for name, kf := range map[string][]interface{}{
			"an empty array":                      {},
			"mixed timed and untimed entries":     {"https://cdn.example.com/a.png", []interface{}{3.0, "https://cdn.example.com/b.png"}},
			"out-of-order timed entries":          {[]interface{}{3.0, "https://cdn.example.com/a.png"}, []interface{}{2.0, "https://cdn.example.com/b.png"}},
			"a timestamp outside the video range": {[]interface{}{21.0, "data"}},
		} {
			t.Run(name, func(t *testing.T) { bflRejectsVideoOptions(t, map[string]interface{}{"keyframes": kf}, nil) })
		}
	})
}

// TS: packages/black-forest-labs/src/black-forest-labs-video-model.test.ts :: BlackForestLabsVideoModel > provider options > should reject an unavailable version
func TestTSPortBFLVideoRejectsUnavailableVersion(t *testing.T) {
	bflRejectsVideoOptions(t, map[string]interface{}{"version": "2026-08-01"}, nil)
}
