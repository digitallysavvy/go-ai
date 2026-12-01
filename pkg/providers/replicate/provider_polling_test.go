package replicate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestReplicateProviderSurfaceAndClient(t *testing.T) {
	p := New(Config{APIKey: "k"})
	if p.Name() != "replicate" {
		t.Fatalf("name mismatch: %s", p.Name())
	}
	if p.Client() == nil {
		t.Fatal("expected client")
	}
	if _, err := p.LanguageModel(""); err == nil {
		t.Fatal("expected language model ID error")
	}
	if _, err := p.EmbeddingModel("x"); err == nil {
		t.Fatal("expected unsupported embeddings")
	}
	if _, err := p.VideoModel(""); err == nil {
		t.Fatal("expected video model ID error")
	}
	if _, err := p.SpeechModel("x"); err == nil {
		t.Fatal("expected unsupported speech")
	}
	if _, err := p.TranscriptionModel("x"); err == nil {
		t.Fatal("expected unsupported transcription")
	}
	if _, err := p.RerankingModel("x"); err == nil {
		t.Fatal("expected unsupported reranking")
	}
}

func TestReplicateLanguageDoGenerateWithPolling(t *testing.T) {
	var postBody map[string]interface{}
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			_ = json.NewDecoder(r.Body).Decode(&postBody)
			return replicateJSONResponse(200, `{"id":"pred1","status":"starting","urls":{"get":"https://replicate.example/predictions/pred1"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred1" {
			return replicateJSONResponse(200, `{"id":"pred1","status":"succeeded","output":["hello ","world"],"urls":{"get":"https://replicate.example/predictions/pred1"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})

	lm := NewLanguageModel(p, "ver-1")
	if lm.SpecificationVersion() != "v4" || lm.Provider() != "replicate" || lm.ModelID() != "ver-1" {
		t.Fatalf("metadata mismatch")
	}
	if lm.SupportsTools() || lm.SupportsStructuredOutput() || lm.SupportsImageInput() {
		t.Fatalf("capability mismatch")
	}
	out, err := lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatalf("DoGenerate error = %v", err)
	}
	if postBody["version"] != "ver-1" || out.Text != "hello world" || out.FinishReason != types.FinishReasonStop {
		t.Fatalf("result mismatch postBody=%#v out=%#v", postBody, out)
	}
}

func TestReplicateImageDoGeneratePollingAndNoURLError(t *testing.T) {
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred2","status":"processing","urls":{"get":"https://replicate.example/predictions/pred2"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred2" {
			return replicateJSONResponse(200, `{"id":"pred2","status":"succeeded","output":[],"urls":{"get":"https://replicate.example/predictions/pred2"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	im := NewImageModel(p, "img-ver:v1")
	if im.SpecificationVersion() != "v4" || im.Provider() != "replicate" || im.ModelID() != "img-ver:v1" {
		t.Fatalf("metadata mismatch")
	}
	// TS returns the empty output as no images (r98: core reports
	// NoImageGeneratedError); it is not a provider error.
	res, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "cat"})
	if err != nil || len(res.Images) != 0 {
		t.Fatalf("expected no images, got %v, %v", res, err)
	}
}

func TestReplicateVideoDoGeneratePollingNoVideo(t *testing.T) {
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred3","status":"starting","urls":{"get":"https://replicate.example/predictions/pred3"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred3" {
			return replicateJSONResponse(200, `{"id":"pred3","status":"succeeded","output":null,"urls":{"get":"https://replicate.example/predictions/pred3"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	vm := NewVideoModel(p, "vid-ver:vid-version-id")
	if vm.SpecificationVersion() != "v4" || vm.Provider() != "replicate.video" || vm.ModelID() != "vid-ver:vid-version-id" {
		t.Fatalf("metadata mismatch")
	}
	if got := vm.MaxVideosPerCall(); got == nil || *got != 1 {
		t.Fatalf("MaxVideosPerCall() = %v, want 1", got)
	}
	_, err := vm.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{
		Prompt: "run",
		ProviderOptions: map[string]interface{}{
			"replicate": map[string]interface{}{"pollIntervalMs": 1, "pollTimeoutMs": 5000},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "No video URL in response") {
		t.Fatalf("expected no video error, got %v", err)
	}
}

func TestReplicatePollingFailuresAndStreamHelpers(t *testing.T) {
	pFail := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred4","status":"starting","urls":{"get":"https://replicate.example/predictions/pred4"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred4" {
			return replicateJSONResponse(200, `{"id":"pred4","status":"failed","error":"bad","urls":{"get":"https://replicate.example/predictions/pred4"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	// TS getCompletedPrediction throws InvalidResponseDataError with message
	// "Replicate image generation <status>: <error>" for failed/canceled
	// predictions (replicate-image-model.ts:302-309); mirrored here for the
	// generic (non-image) prediction poll too.
	_, err := NewLanguageModel(pFail, "ver").DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}})
	var respErr *providererrors.InvalidResponseDataError
	if err == nil || !errors.As(err, &respErr) || !strings.Contains(err.Error(), "generation failed: bad") {
		t.Fatalf("expected InvalidResponseDataError with 'generation failed: bad', got %v", err)
	}

	pCancel := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred5","status":"starting","urls":{"get":"https://replicate.example/predictions/pred5"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred5" {
			return replicateJSONResponse(200, `{"id":"pred5","status":"canceled","error":"canceled","urls":{"get":"https://replicate.example/predictions/pred5"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	_, err = NewImageModel(pCancel, "img:v1").DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if err == nil || !errors.As(err, &respErr) || !strings.Contains(err.Error(), "Replicate image generation canceled: canceled") {
		t.Fatalf("expected InvalidResponseDataError with 'Replicate image generation canceled: canceled', got %v", err)
	}

	s := &replicateStream{result: &types.GenerateResult{Text: "abc", FinishReason: types.FinishReasonStop}}
	if _, err := s.Next(); err != nil {
		t.Fatalf("stream Next error = %v", err)
	}
	_ = s.Close()
	if _, err := s.Next(); err == nil {
		t.Fatal("expected exhausted stream")
	}
	if s.Err() != nil {
		t.Fatal("replicate stream Err should be nil")
	}
}

func TestReplicateImageDoGenerateWiresProviderOptionsIntoPolling(t *testing.T) {
	var getCount int
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred-wire","status":"starting","urls":{"get":"https://replicate.example/predictions/pred-wire"}}`), nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred-wire" {
			getCount++
			return replicateJSONResponse(200, `{"id":"pred-wire","status":"processing","urls":{"get":"https://replicate.example/predictions/pred-wire"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	im := NewImageModel(p, "img-wire:v1")
	_, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "cat",
		ProviderOptions: map[string]interface{}{
			"replicate": map[string]interface{}{
				"pollIntervalMillis": 1,
				"maxPollAttempts":    3,
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "did not complete after 3 polling attempts") {
		t.Fatalf("error = %v, want timeout after 3 attempts (ProviderOptions wired through)", err)
	}
	if getCount != 3 {
		t.Fatalf("getCount = %d, want 3 poll attempts", getCount)
	}
}

func TestReplicateImageNullOutputAfterCompletionReturnsInvalidResponseDataError(t *testing.T) {
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/predictions" {
			return replicateJSONResponse(200, `{"id":"pred-null","status":"succeeded","output":null,"urls":{"get":"https://replicate.example/predictions/pred-null"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	im := NewImageModel(p, "img-ver:v1")
	_, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "cat"})
	if err == nil {
		t.Fatal("expected InvalidResponseDataError for null output")
	}
	if !providererrors.IsInvalidResponseDataError(err) {
		t.Fatalf("error = %v (%T), want InvalidResponseDataError", err, err)
	}
}

func TestReplicateImagePollingRespectsCustomPollOptions(t *testing.T) {
	var getCount int
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred-poll" {
			getCount++
			if getCount < 3 {
				return replicateJSONResponse(200, `{"id":"pred-poll","status":"processing","urls":{"get":"https://replicate.example/predictions/pred-poll"}}`), nil
			}
			return replicateJSONResponse(200, `{"id":"pred-poll","status":"succeeded","output":["https://example.test/out.png"],"urls":{"get":"https://replicate.example/predictions/pred-poll"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	im := NewImageModel(p, "img-poll")

	pollIntervalMillis := 5
	maxPollAttempts := 10
	start := time.Now()
	prediction, err := im.pollImagePrediction(context.Background(), replicateImagePrediction{ID: "pred-poll", Status: "starting"}, nil, ReplicateImagePollOptions{
		PollIntervalMillis: &pollIntervalMillis,
		MaxPollAttempts:    &maxPollAttempts,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("pollImagePrediction error = %v", err)
	}
	if prediction.Status != "succeeded" {
		t.Fatalf("prediction.Status = %q, want succeeded", prediction.Status)
	}
	if getCount != 3 {
		t.Fatalf("getCount = %d, want 3 poll attempts", getCount)
	}
	// With a 5ms poll interval and 2 sleeps before success, this should complete
	// almost immediately — well under the default 2s poll interval that would
	// otherwise make this test take 4+ seconds.
	// The default 2s poll interval would make this take 4+ s; 3 s leaves a
	// starved runner more than 2 s of scheduling delay.
	if elapsed > 3*time.Second {
		t.Fatalf("elapsed = %v, want well under the 4 s of the default poll interval", elapsed)
	}
}

func TestReplicateImagePollingRespectsMaxPollAttempts(t *testing.T) {
	p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Path == "/predictions/pred-timeout" {
			return replicateJSONResponse(200, `{"id":"pred-timeout","status":"processing","urls":{"get":"https://replicate.example/predictions/pred-timeout"}}`), nil
		}
		return nil, errors.New("unexpected request")
	})
	im := NewImageModel(p, "img-timeout")
	pollIntervalMillis := 1
	maxPollAttempts := 2
	_, err := im.pollImagePrediction(context.Background(), replicateImagePrediction{ID: "pred-timeout", Status: "starting"}, nil, ReplicateImagePollOptions{
		PollIntervalMillis: &pollIntervalMillis,
		MaxPollAttempts:    &maxPollAttempts,
	})
	if err == nil || !strings.Contains(err.Error(), "did not complete after 2 polling attempts") {
		t.Fatalf("error = %v, want timeout after 2 attempts", err)
	}
}

type replicateRoundTripper func(*http.Request) (*http.Response, error)

// TestPollPrediction_RespondsPromptlyToContextCancellation is a regression
// test: pollPrediction checked ctx.Done() once per loop iteration, then
// called a plain time.Sleep(pollInterval) (hardcoded 2s) instead of
// selecting on ctx.Done() during the wait. Cancelling the context mid-sleep
// went unnoticed until the next iteration, delaying cancellation by up to a
// full poll interval.
func TestPollPrediction_RespondsPromptlyToContextCancellation(t *testing.T) {
	// The first poll response tells the test the loop is about to sleep for
	// the default 2 s interval; the cancel is sent then (no sleep orders it).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"p1","status":"processing","urls":{"get":"https://replicate.example/predictions/p1"}}`))
		once.Do(func() { go cancel() })
	}))
	defer srv.Close()

	p := New(Config{APIKey: "test", BaseURL: srv.URL})
	m := NewLanguageModel(p, "owner/model:version")

	start := time.Now()
	_, err := m.pollPrediction(ctx, "p1", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected context cancellation error")
	}
	// The bug slept out the whole 2 s interval; 1.5 s leaves a starved runner
	// three times the old bound's scheduling slack.
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("pollPrediction took %v to notice ctx cancellation (expected well under the 2 s poll interval)", elapsed)
	}
}

// TestPollImagePrediction_RespondsPromptlyToContextCancellation is the
// image-model analogue of TestPollPrediction_RespondsPromptlyToContextCancellation.
func TestPollImagePrediction_RespondsPromptlyToContextCancellation(t *testing.T) {
	// The first poll response tells the test the loop is about to sleep for
	// the default 2 s interval; the cancel is sent then (no sleep orders it).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"p1","status":"processing","urls":{"get":"https://replicate.example/predictions/p1"}}`))
		once.Do(func() { go cancel() })
	}))
	defer srv.Close()

	p := New(Config{APIKey: "test", BaseURL: srv.URL})
	m := NewImageModel(p, "owner/model:version")

	start := time.Now()
	_, err := m.pollImagePrediction(ctx, replicateImagePrediction{ID: "p1", Status: "starting"}, nil, ReplicateImagePollOptions{})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected context cancellation error")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("pollImagePrediction took %v to notice ctx cancellation (expected well under the 2 s poll interval)", elapsed)
	}
}

func (f replicateRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newReplicateProviderWithTransport(t *testing.T, rt replicateRoundTripper) *Provider {
	t.Helper()
	p := New(Config{APIKey: "k", BaseURL: "https://replicate.example"})
	p.client = internalhttp.NewClient(internalhttp.Config{
		BaseURL: "https://replicate.example",
		Headers: map[string]string{
			"Authorization": "Bearer k",
			"Content-Type":  "application/json",
		},
		HTTPClient: &http.Client{Transport: rt},
	})
	return p
}

func replicateJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
