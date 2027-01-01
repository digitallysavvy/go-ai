package replicate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// tsCancelRecorder records the requests of a prediction and signals each
// cancel request on a channel (the cancel is fire-and-forget).
type tsCancelRecorder struct {
	mu       sync.Mutex
	requests []string
	cancels  chan *http.Request
}

func newTSCancelServer(t *testing.T, id string, cancelStatus int) (*httptest.Server, *tsCancelRecorder) {
	t.Helper()
	rec := &tsCancelRecorder{cancels: make(chan *http.Request, 4)}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rec.mu.Lock()
		rec.requests = append(rec.requests, r.Method+" "+r.URL.EscapedPath())
		rec.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			rec.cancels <- r.Clone(context.Background())
			w.WriteHeader(cancelStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + id + `","status":"processing","output":null,"error":null,"urls":{"get":"` + srv.URL + `/predictions/` + id + `"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func tsWaitCancel(t *testing.T, rec *tsCancelRecorder) *http.Request {
	t.Helper()
	select {
	case r := <-rec.cancels:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("no cancel request arrived")
		return nil
	}
}

// TS: packages/replicate/src/cancel-prediction.test.ts :: cancelReplicatePrediction > posts to the prediction cancel endpoint with the configured headers
func TestTSPortCancelPostsToTheCancelEndpoint(t *testing.T) {
	srv, rec := newTSCancelServer(t, "s7x1e3dcmhrmc0cm8rbatcneec", 200)
	m := NewImageModel(New(Config{APIKey: "test-api-token", BaseURL: srv.URL}), "black-forest-labs/flux-schnell")
	m.cancelPrediction(context.Background(), "s7x1e3dcmhrmc0cm8rbatcneec")
	r := tsWaitCancel(t, rec)
	if r.Method != http.MethodPost || r.URL.EscapedPath() != "/predictions/s7x1e3dcmhrmc0cm8rbatcneec/cancel" {
		t.Fatalf("cancel = %s %s", r.Method, r.URL.EscapedPath())
	}
	if r.Header.Get("Authorization") != "Bearer test-api-token" || r.Header.Get("Idempotency-Key") != "" {
		t.Fatalf("headers = %v", r.Header)
	}
}

// TS: packages/replicate/src/cancel-prediction.test.ts :: cancelReplicatePrediction > swallows the error when $name
func TestTSPortCancelSwallowsErrors(t *testing.T) {
	// The API answers the cancel request with an error status, and the transport fails:
	// the timeout error of the generate call wins in both cases.
	generate := func(baseURL string, client *http.Client) error {
		m := NewImageModel(New(Config{APIKey: "test-api-token", BaseURL: baseURL, HTTPClient: client}), "black-forest-labs/flux-schnell")
		_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
			Prompt:          "a cat",
			ProviderOptions: map[string]interface{}{"replicate": map[string]interface{}{"pollIntervalMillis": 1, "maxPollAttempts": 1}},
		})
		return err
	}
	want := "Replicate image generation did not complete after 1 polling attempts."
	t.Run("the API responds with an error status", func(t *testing.T) {
		srv, rec := newTSCancelServer(t, "p1", 500)
		if err := generate(srv.URL, nil); err == nil || err.Error() != want {
			t.Fatalf("err = %v", err)
		}
		tsWaitCancel(t, rec)
	})
	t.Run("the network request fails", func(t *testing.T) {
		cancelled := make(chan struct{}, 1)
		srv, _ := newTSCancelServer(t, "p2", 200)
		client := &http.Client{Transport: roundTripFn(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/cancel") {
				cancelled <- struct{}{}
				return nil, errors.New("fetch failed")
			}
			return http.DefaultTransport.RoundTrip(r)
		})}
		if err := generate(srv.URL, client); err == nil || err.Error() != want {
			t.Fatalf("err = %v", err)
		}
		select {
		case <-cancelled:
		case <-time.After(10 * time.Second):
			t.Fatal("no cancel request was attempted")
		}
	})
}

type roundTripFn func(*http.Request) (*http.Response, error)

func (f roundTripFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TS: packages/replicate/src/replicate-image-model.test.ts :: doGenerate > should stop when the maximum polling attempts are reached
func TestTSPortImageStopsAtMaxPollAttempts(t *testing.T) {
	srv, rec := newTSCancelServer(t, "pending-prediction", 200)
	m := NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL}), "black-forest-labs/flux-schnell")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:          "a cat",
		ProviderOptions: map[string]interface{}{"replicate": map[string]interface{}{"pollIntervalMillis": 1, "maxPollAttempts": 2}},
	})
	if err == nil || err.Error() != "Replicate image generation did not complete after 2 polling attempts." {
		t.Fatalf("err = %v", err)
	}
	tsWaitCancel(t, rec)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	want := []string{"POST /models/black-forest-labs/flux-schnell/predictions", "GET /predictions/pending-prediction", "GET /predictions/pending-prediction", "POST /predictions/pending-prediction/cancel"}
	if !reflect.DeepEqual(rec.requests, want) {
		t.Fatalf("requests = %v, want %v", rec.requests, want)
	}
}

// TS: packages/replicate/src/replicate-image-model.test.ts :: doGenerate > Flux-2 Models > should report maxImagesPerCall as 8 for Flux-2 models
func TestTSPortImageFlux2MaxImagesPerCall(t *testing.T) {
	if got := NewImageModel(New(Config{APIKey: "k"}), "black-forest-labs/flux-2-pro").MaxImagesPerCall(); got != 8 {
		t.Fatalf("MaxImagesPerCall() = %d, want 8", got)
	}
}

// TS: packages/replicate/src/replicate-image-model.test.ts :: doGenerate > Flux-2 Models > should report maxImagesPerCall as 1 for non-Flux-2 models
func TestTSPortImageNonFlux2MaxImagesPerCall(t *testing.T) {
	if got := NewImageModel(New(Config{APIKey: "k"}), "black-forest-labs/flux-schnell").MaxImagesPerCall(); got != 1 {
		t.Fatalf("MaxImagesPerCall() = %d, want 1", got)
	}
}

// TS: packages/replicate/src/replicate-image-model.test.ts :: capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortImageCapabilities(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		id         string
		file, mask *bool
	}{
		{"black-forest-labs/flux-fill-pro", &yes, &yes},
		{"black-forest-labs/flux-2-pro", &yes, &no},
		{"custom/image-model", nil, nil},
		{"black-forest-labs/flux-2-custom", nil, nil},
		{"black-forest-labs/flux-2-dev", &yes, &no},
	} {
		m := NewImageModel(New(Config{APIKey: "k"}), tc.id)
		if !reflect.DeepEqual(m.SupportsFileInputs(), tc.file) || !reflect.DeepEqual(m.SupportsMaskInputs(), tc.mask) {
			t.Errorf("%s: file %v mask %v", tc.id, m.SupportsFileInputs(), m.SupportsMaskInputs())
		}
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate > creates a provider with required settings
func TestTSPortReplicateProviderRequiredSettings(t *testing.T) {
	m, err := New(Config{APIKey: "test-token"}).ImageModel("black-forest-labs/flux-schnell")
	if err != nil || m == nil {
		t.Fatalf("model %v err %v", m, err)
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate > creates a provider with custom settings
func TestTSPortReplicateProviderCustomSettings(t *testing.T) {
	p := New(Config{APIKey: "test-token", BaseURL: "https://custom.replicate.com"})
	if p.baseURL() != "https://custom.replicate.com" {
		t.Fatalf("base URL = %q", p.baseURL())
	}
	if m, err := p.ImageModel("black-forest-labs/flux-schnell"); err != nil || m == nil {
		t.Fatalf("model %v err %v", m, err)
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate > creates an image model instance
func TestTSPortReplicateProviderImageModelInstance(t *testing.T) {
	m, err := New(Config{APIKey: "test-token"}).ImageModel("black-forest-labs/flux-schnell")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*ImageModel); !ok {
		t.Fatalf("model = %T", m)
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate - video > creates a video model instance
func TestTSPortReplicateProviderVideoModelInstance(t *testing.T) {
	p := New(Config{APIKey: "test-token"})
	m, err := p.VideoModel("stability-ai/stable-video-diffusion:abc123")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "replicate.video" || m.ModelID() != "stability-ai/stable-video-diffusion:abc123" || p.baseURL() != "https://api.replicate.com/v1" {
		t.Fatalf("provider %q model %q base %q", m.Provider(), m.ModelID(), p.baseURL())
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate - video > uses custom baseURL for video model when provided
func TestTSPortReplicateProviderVideoCustomBaseURL(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		path = r.URL.Path
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "test-token", BaseURL: srv.URL + "/v1"}).VideoModel("minimax/video-01")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.(provider.VideoModelStarter).DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "x"}})
	if path != "/v1/models/minimax/video-01/predictions" {
		t.Fatalf("path = %q", path)
	}
}

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate - video > passes custom fetch to video model
func TestTSPortReplicateProviderVideoCustomHTTPClient(t *testing.T) {
	used := make(chan struct{}, 1)
	client := &http.Client{Transport: roundTripFn(func(r *http.Request) (*http.Response, error) {
		select {
		case used <- struct{}{}:
		default:
		}
		return nil, errors.New("stop")
	})}
	m, err := New(Config{APIKey: "test-token", HTTPClient: client}).VideoModel("minimax/video-01")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.(provider.VideoModelStarter).DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "x"}})
	select {
	case <-used:
	default:
		t.Fatal("the custom HTTP client was not used")
	}
}

// TS: packages/replicate/src/replicate-video-model.test.ts :: ReplicateVideoModel > constructor > should expose correct provider and model information
func TestTSPortReplicateVideoModelMetadata(t *testing.T) {
	m := NewVideoModel(New(Config{APIKey: "k"}), "minimax/video-01")
	if got := m.MaxVideosPerCall(); m.Provider() != "replicate.video" || m.ModelID() != "minimax/video-01" || m.SpecificationVersion() != "v4" || got == nil || *got != 1 {
		t.Fatalf("provider %q model %q spec %q max %v", m.Provider(), m.ModelID(), m.SpecificationVersion(), got)
	}
}

// TS: packages/replicate/src/replicate-video-model.test.ts :: ReplicateVideoModel > constructor > should support model IDs with versions
func TestTSPortReplicateVideoModelVersionedID(t *testing.T) {
	m := NewVideoModel(New(Config{APIKey: "k"}), "stability-ai/stable-video-diffusion:abc123")
	if m.ModelID() != "stability-ai/stable-video-diffusion:abc123" {
		t.Fatalf("ModelID() = %q", m.ModelID())
	}
}
