package fireworks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// asyncTestServer simulates the Fireworks async image generation API.
// It handles:
//   - POST /v1/workflows/{modelID}           → submit (returns request_id)
//   - POST /v1/workflows/{modelID}/get_result → poll (cycles through pollResponses)
//   - GET  /fake-image                        → image download (returns fake PNG bytes)
type asyncTestServer struct {
	server        *httptest.Server
	submitBody    map[string]interface{}
	pollCallCount int
}

// fakeImageBytes is a minimal 1-byte stand-in for image data returned by the download endpoint.
var fakeImageBytes = []byte{0x89, 0x50, 0x4e, 0x47} // PNG magic bytes

// newAsyncTestServer creates a mock server for async image generation tests.
// pollResponses is a list of JSON strings cycled on each poll call.
// The image URL embedded in Ready poll responses should point to the server's /fake-image path.
func newAsyncTestServer(t *testing.T, modelID, requestID string, pollResponses []string) *asyncTestServer {
	t.Helper()
	ts := &asyncTestServer{}
	mux := http.NewServeMux()

	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}

		switch r.URL.Path {
		case submitPath:
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Logf("failed to decode submit body: %v", err)
			}
			ts.submitBody = body

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)

		case pollPath:
			idx := ts.pollCallCount
			if idx >= len(pollResponses) {
				idx = len(pollResponses) - 1
			}
			ts.pollCallCount++

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintln(w, pollResponses[idx]) //nolint:errcheck

		default:
			http.NotFound(w, r)
		}
	})

	// Serve fake image binary for download tests
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fakeImageBytes)
	})

	ts.server = httptest.NewServer(mux)
	return ts
}

// providerForAsyncServer creates a Fireworks provider pointed at a test server with fast polling.
func providerForAsyncServer(serverURL string) *Provider {
	return New(Config{
		APIKey:              "test-key",
		BaseURL:             serverURL + "/v1",
		ImagePollIntervalMs: 10, // fast for tests
	})
}

// TestIsAsyncModel verifies that only flux-kontext-* models use the async path.
func TestIsAsyncModel(t *testing.T) {
	tests := []struct {
		modelID string
		want    bool
	}{
		{"accounts/fireworks/models/flux-kontext-dev", false},
		{"accounts/fireworks/models/flux-kontext-pro", true},
		{"accounts/fireworks/models/flux-kontext-max", true},
		{"accounts/fireworks/models/flux-1-dev-fp8", false},
		{"accounts/fireworks/models/stable-diffusion-xl-1024-v1-0", false},
		{"accounts/fireworks/models/playground-v2-5-1024px-aesthetic", false},
	}

	p := New(Config{APIKey: "test"})
	for _, tt := range tests {
		m := NewImageModel(p, tt.modelID)
		if got := m.isAsyncModel(); got != tt.want {
			t.Errorf("isAsyncModel(%q) = %v, want %v", tt.modelID, got, tt.want)
		}
	}
}

// TestDoGenerateAsync_ImmediateSuccess tests the happy path where polling succeeds on the first attempt.
func TestDoGenerateAsync_ImmediateSuccess(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-abc123"

	// Use a placeholder; the real image URL will reference the test server after it starts.
	// We build the server first, then construct the poll response with the correct URL.
	ts := &asyncTestServer{}
	mux := http.NewServeMux()

	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"
	pollCalled := false

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			pollCalled = true
			imageURL := ts.server.URL + "/fake-image"
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Ready", "result": {"sample": %q}}`, requestID, imageURL)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImageBytes)
	})

	ts.server = httptest.NewServer(mux)
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	n := 1
	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:      "A beautiful sunset",
		N:           &n,
		AspectRatio: "16:9",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !pollCalled {
		t.Error("expected poll endpoint to be called")
	}
	if len(result.Image) == 0 {
		t.Error("expected non-empty image bytes")
	}
	if result.MimeType != "image/png" {
		t.Errorf("expected MimeType image/png, got %q", result.MimeType)
	}
}

// TestDoGenerateAsync_MultiPollSuccess tests that polling retries through Pending states.
func TestDoGenerateAsync_MultiPollSuccess(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-xyz789"

	// Build server first so we can embed its URL in the Ready response.
	ts := &asyncTestServer{}
	mux := http.NewServeMux()

	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			idx := ts.pollCallCount
			ts.pollCallCount++
			w.Header().Set("Content-Type", "application/json")
			switch idx {
			case 0:
				_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Pending", "result": null}`, requestID)
			case 1:
				_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Running", "result": null}`, requestID)
			default:
				imageURL := ts.server.URL + "/fake-image"
				_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Ready", "result": {"sample": %q}}`, requestID, imageURL)
			}
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImageBytes)
	})

	ts.server = httptest.NewServer(mux)
	defer ts.server.Close()

	// ImagePollIntervalMs: 10 keeps the test fast
	prov := New(Config{APIKey: "test-key", BaseURL: ts.server.URL + "/v1", ImagePollIntervalMs: 10})
	model := NewImageModel(prov, modelID)

	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Futuristic city skyline",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if ts.pollCallCount != 3 {
		t.Errorf("expected 3 poll calls, got %d", ts.pollCallCount)
	}
	if len(result.Image) == 0 {
		t.Error("expected non-empty image bytes")
	}
	if result.MimeType != "image/png" {
		t.Errorf("expected MimeType image/png, got %q", result.MimeType)
	}
}

// TestDoGenerateAsync_TimesOutOnWallClockDeadline verifies that
// pollAsyncResult enforces a wall-clock deadline (TS e4e761e) rather than a
// fixed attempt count: each poll response is slow enough that a
// count-based budget (ceil(timeout/interval) attempts) would let the loop
// run several times longer than pollTimeoutMs before giving up.
func TestDoGenerateAsync_TimesOutOnWallClockDeadline(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-slow-poll"
	const pollLatency = 30 * time.Millisecond
	const pollTimeoutMs = 50
	var polls atomic.Int32

	mux := http.NewServeMux()
	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			// Always slow and always pending: a count-based budget of
			// ceil(50ms/1ms) = 50 attempts at 30ms each would take ~1.5s.
			polls.Add(1)
			time.Sleep(pollLatency)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Pending", "result": null}`, requestID)
		default:
			http.NotFound(w, r)
		}
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	prov := New(Config{
		APIKey:              "test-key",
		BaseURL:             server.URL + "/v1",
		ImagePollIntervalMs: 1,
		ImagePollTimeoutMs:  pollTimeoutMs,
	})
	model := NewImageModel(prov, modelID)

	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "A slow sunset",
	})

	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got: %v", err)
	}
	// A count-based budget would poll 50 times (ceil(50ms/1ms)); the
	// wall-clock deadline stops after the few polls that fit in 50 ms. The
	// poll count does not grow when a runner is starved (each poll only takes
	// longer), unlike an elapsed-time bound.
	if n := polls.Load(); n >= 50 {
		t.Fatalf("expected the wall-clock deadline to abort the polling, got %d polls (a count-based budget)", n)
	}
}

// TestDoGenerateAsync_DownloadIsNotBoundByPollDeadline verifies that once
// polling reports the image ready, the final download is not subject to the
// poll timeout: TS doGenerateAsync downloads with the caller's own
// abortSignal, not pollForImageUrl's internal timeoutController signal, so a
// slow download that outlives the remaining poll budget must still succeed.
func TestDoGenerateAsync_DownloadIsNotBoundByPollDeadline(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-slow-download"
	const pollTimeoutMs = 30
	const downloadLatency = 100 * time.Millisecond

	mux := http.NewServeMux()
	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	var imageURL string
	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			// Reports ready immediately, well within pollTimeoutMs.
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Ready", "result": {"sample": %q}}`, requestID, imageURL)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		// The download alone takes longer than the poll timeout budget; it
		// must not be aborted by the (already-satisfied) poll deadline.
		time.Sleep(downloadLatency)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImageBytes)
	})

	server := httptest.NewServer(mux)
	defer server.Close()
	imageURL = server.URL + "/fake-image"

	prov := New(Config{
		APIKey:              "test-key",
		BaseURL:             server.URL + "/v1",
		ImagePollIntervalMs: 1,
		ImagePollTimeoutMs:  pollTimeoutMs,
	})
	model := NewImageModel(prov, modelID)

	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "A patient sunrise",
	})
	if err != nil {
		t.Fatalf("expected the slow download to succeed despite the poll deadline, got: %v", err)
	}
	if len(result.Image) == 0 {
		t.Error("expected non-empty image bytes")
	}
}

// TestDoGenerateAsync_SubmitRequestBody verifies the submit request body is correctly built.
func TestDoGenerateAsync_SubmitRequestBody(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-body-check"

	ts := &asyncTestServer{}
	mux := http.NewServeMux()
	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
			ts.submitBody = body
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			imageURL := ts.server.URL + "/fake-image"
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Ready", "result": {"sample": %q}}`, requestID, imageURL)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImageBytes)
	})
	ts.server = httptest.NewServer(mux)
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	seed := 42
	n := 1
	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:      "A mountain lake",
		N:           &n,
		AspectRatio: "4:3",
		Seed:        &seed,
		ProviderOptions: map[string]interface{}{
			"fireworks": map[string]interface{}{
				"output_format": "jpeg",
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	body := ts.submitBody
	if body["prompt"] != "A mountain lake" {
		t.Errorf("expected prompt 'A mountain lake', got %v", body["prompt"])
	}
	if body["aspect_ratio"] != "4:3" {
		t.Errorf("expected aspect_ratio '4:3', got %v", body["aspect_ratio"])
	}
	if body["samples"] != float64(1) {
		t.Errorf("expected samples 1, got %v", body["samples"])
	}
	if body["seed"] != float64(42) {
		t.Errorf("expected seed 42, got %v", body["seed"])
	}
	if body["output_format"] != "jpeg" {
		t.Errorf("expected output_format 'jpeg', got %v", body["output_format"])
	}
}

// TestDoGenerateAsync_Failure tests that a failed generation returns a descriptive error.
func TestDoGenerateAsync_Failure(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-fail"

	failResp := fmt.Sprintf(`{"id": %q, "status": "Error", "result": null}`, requestID)
	ts := newAsyncTestServer(t, modelID, requestID, []string{failResp})
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Will fail",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "Error") {
		t.Errorf("expected error to mention 'Error', got: %v", err)
	}
}

// TestDoGenerateAsync_FailedStatus tests that a "Failed" status also returns an error.
func TestDoGenerateAsync_FailedStatus(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-failed"

	failResp := fmt.Sprintf(`{"id": %q, "status": "Failed", "result": null}`, requestID)
	ts := newAsyncTestServer(t, modelID, requestID, []string{failResp})
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Will fail",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "Failed") {
		t.Errorf("expected error to mention 'Failed', got: %v", err)
	}
}

// TestDoGenerateAsync_ContextCancellation tests that cancelling the context stops polling.
func TestDoGenerateAsync_ContextCancellation(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-cancel"

	// Server always returns Pending so polling would loop forever without cancellation
	pendingResp := fmt.Sprintf(`{"id": %q, "status": "Pending", "result": null}`, requestID)
	ts := newAsyncTestServer(t, modelID, requestID, []string{pendingResp})
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	ctx, cancel := context.WithCancel(context.Background())

	// Cancel immediately after the first tick by cancelling before calling DoGenerate
	// The ticker fires at 2s so we cancel the context right away.
	cancel()

	_, err := model.DoGenerate(ctx, &provider.ImageGenerateOptions{
		Prompt: "Will be cancelled",
	})
	if err == nil {
		t.Fatal("expected context cancellation error, got nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled in error chain, got: %v", err)
	}
}

// TestDoGenerateAsync_ReadyMissingSample tests error when Ready but result.sample is nil.
func TestDoGenerateAsync_ReadyMissingSample(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-no-sample"

	// Ready but result has no sample field
	badResp := fmt.Sprintf(`{"id": %q, "status": "Ready", "result": {}}`, requestID)
	ts := newAsyncTestServer(t, modelID, requestID, []string{badResp})
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Missing sample",
	})
	if err == nil {
		t.Fatal("expected error for missing sample, got nil")
	}
	if !strings.Contains(err.Error(), "missing result.sample") {
		t.Errorf("expected error about missing sample, got: %v", err)
	}
}

// TestDoGenerateSync_NonAsyncModel verifies that non-flux-kontext models use the sync path.
// This is a regression test to ensure backward compatibility.
func TestDoGenerateSync_NonAsyncModel(t *testing.T) {
	const modelID = "accounts/fireworks/models/stable-diffusion-xl-1024-v1-0"

	// TS getUrlForModel: image_generation models POST to
	// /image_generation/{model} and answer with the image bytes.
	var gotBody map[string]interface{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/image_generation/"+modelID, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("IMGBYTES"))
	})
	mux.HandleFunc("/v1/workflows/accounts/fireworks/models/flux-1-dev-fp8/text_to_image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("FLUXBYTES"))
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	prov := providerForAsyncServer(server.URL)
	model := NewImageModel(prov, modelID)

	n := 2
	seed := 3
	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Mountains", N: &n, Seed: &seed, Size: "512x768", AspectRatio: "1:1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(result.Image) != "IMGBYTES" || result.MimeType != "image/jpeg" || result.Response == nil {
		t.Errorf("unexpected result: %+v", result)
	}
	if gotBody["samples"] != float64(2) || gotBody["seed"] != float64(3) || gotBody["width"] != "512" || gotBody["height"] != "768" {
		t.Errorf("body = %v", gotBody)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Feature != "aspectRatio" {
		t.Errorf("warnings = %+v", result.Warnings)
	}

	flux, err := NewImageModel(prov, "accounts/fireworks/models/flux-1-dev-fp8").DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if err != nil || string(flux.Image) != "FLUXBYTES" {
		t.Fatalf("workflows text_to_image: %v %+v", err, flux)
	}
}

// TestCheckAsyncStatus_Cancelled verifies that checkAsyncStatus maps "cancelled" to no-op (continue polling).
func TestCheckAsyncStatus_Statuses(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		wantDone   bool
		wantErrStr string
	}{
		{"Ready", "Ready", true, ""},
		{"Error", "Error", false, "Error"},
		{"Failed", "Failed", false, "Failed"},
		{"Pending", "Pending", false, ""},
		{"Running", "Running", false, ""},
		{"Unknown", "Unknown", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const modelID = "accounts/fireworks/models/flux-kontext-pro"
			const requestID = "req-status-test"

			var respBody string
			if tt.status == "Ready" {
				respBody = fmt.Sprintf(`{"id": %q, "status": "Ready", "result": {"sample": "https://example.com/img.png"}}`, requestID)
			} else {
				respBody = fmt.Sprintf(`{"id": %q, "status": %q, "result": null}`, requestID, tt.status)
			}

			mux := http.NewServeMux()
			mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintln(w, respBody) //nolint:errcheck
			})
			server := httptest.NewServer(mux)
			defer server.Close()

			prov := providerForAsyncServer(server.URL)
			model := NewImageModel(prov, modelID)

			_, done, err := model.checkAsyncStatus(context.Background(), requestID, nil)

			if tt.wantErrStr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErrStr)
				}
				if !strings.Contains(err.Error(), tt.wantErrStr) {
					t.Errorf("expected error containing %q, got: %v", tt.wantErrStr, err)
				}
			} else if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if done != tt.wantDone {
				t.Errorf("expected done=%v, got %v", tt.wantDone, done)
			}
		})
	}
}

// TestBuildAsyncRequestBody verifies that buildAsyncRequestBody includes all expected fields.
func TestBuildAsyncRequestBody(t *testing.T) {
	prov := New(Config{APIKey: "test"})
	model := NewImageModel(prov, "accounts/fireworks/models/flux-kontext-pro")

	seed := 42
	n := 1
	opts := &provider.ImageGenerateOptions{
		Prompt:      "Test prompt",
		N:           &n,
		AspectRatio: "16:9",
		Seed:        &seed,
		ProviderOptions: map[string]interface{}{
			"fireworks": map[string]interface{}{
				"custom_param": "value",
			},
		},
	}

	body := model.buildAsyncRequestBody(opts)

	if body["prompt"] != "Test prompt" {
		t.Errorf("expected prompt, got %v", body["prompt"])
	}
	if body["samples"] != 1 {
		t.Errorf("expected samples=1, got %v", body["samples"])
	}
	if body["aspect_ratio"] != "16:9" {
		t.Errorf("expected aspect_ratio, got %v", body["aspect_ratio"])
	}
	if body["seed"] != 42 {
		t.Errorf("expected seed=42, got %v", body["seed"])
	}
	if body["custom_param"] != "value" {
		t.Errorf("expected custom_param passthrough, got %v", body["custom_param"])
	}
}

// TestBuildRequestBody_SyncProviderOptionsPassthrough ports the TS
// fireworks-image-model-options.ts schema check (cfg_scale/steps documented
// as being "for legacy image_generation models" — the sync, non-flux-kontext
// path) to the sync buildRequestBody, mirroring TestBuildAsyncRequestBody's
// passthrough coverage for the async path.
func TestBuildRequestBody_SyncProviderOptionsPassthrough(t *testing.T) {
	prov := New(Config{APIKey: "test"})
	model := NewImageModel(prov, "accounts/fireworks/models/stable-diffusion-xl-1024-v1-0")

	n := 2
	opts := &provider.ImageGenerateOptions{
		Prompt: "Test prompt",
		N:      &n,
		Size:   "512x512",
		ProviderOptions: map[string]interface{}{
			"fireworks": map[string]interface{}{
				"cfg_scale":        7.5,
				"steps":            30,
				"output_format":    "png",
				"safety_tolerance": "2",
			},
		},
	}

	body := model.buildRequestBody(opts)

	if body["prompt"] != "Test prompt" {
		t.Errorf("expected prompt, got %v", body["prompt"])
	}
	if body["samples"] != 2 {
		t.Errorf("expected samples=2, got %v", body["samples"])
	}
	if body["width"] != "512" || body["height"] != "512" {
		t.Errorf("expected width/height=512, got %v/%v", body["width"], body["height"])
	}
	if body["cfg_scale"] != 7.5 {
		t.Errorf("expected cfg_scale passthrough, got %v", body["cfg_scale"])
	}
	if body["steps"] != float64(30) { // options are read through their JSON form (r91 PB-01)
		t.Errorf("expected steps passthrough, got %v", body["steps"])
	}
	if body["output_format"] != "png" {
		t.Errorf("expected output_format passthrough, got %v", body["output_format"])
	}
	if body["safety_tolerance"] != "2" {
		t.Errorf("expected safety_tolerance passthrough, got %v", body["safety_tolerance"])
	}
}

// TestDoGenerateSync_ProviderOptionsInRequestBody verifies the full sync
// DoGenerate path actually sends provider-specific options over the wire,
// not just that buildRequestBody includes them in isolation.
func TestDoGenerateSync_ProviderOptionsInRequestBody(t *testing.T) {
	const modelID = "accounts/fireworks/models/stable-diffusion-xl-1024-v1-0"

	var gotBody map[string]interface{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/image_generation/"+modelID, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNG"))
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	prov := providerForAsyncServer(server.URL)
	model := NewImageModel(prov, modelID)

	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Mountains",
		ProviderOptions: map[string]interface{}{
			"fireworks": map[string]interface{}{
				"cfg_scale": 7.0,
				"steps":     float64(25),
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotBody["cfg_scale"] != 7.0 {
		t.Errorf("expected cfg_scale=7 in request body, got %v", gotBody["cfg_scale"])
	}
	if gotBody["steps"] != float64(25) {
		t.Errorf("expected steps=25 in request body, got %v", gotBody["steps"])
	}
}

// TestDoGenerateAsync_Warnings verifies that unsupported options produce the correct warnings.
func TestDoGenerateAsync_Warnings(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	const requestID = "req-warnings"

	ts := &asyncTestServer{}
	mux := http.NewServeMux()
	submitPath := "/v1/workflows/" + modelID
	pollPath := "/v1/workflows/" + modelID + "/get_result"

	mux.HandleFunc("/v1/workflows/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submitPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"request_id": %q}`, requestID)
		case pollPath:
			imageURL := ts.server.URL + "/fake-image"
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id": %q, "status": "Ready", "result": {"sample": %q}}`, requestID, imageURL)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/fake-image", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImageBytes)
	})
	ts.server = httptest.NewServer(mux)
	defer ts.server.Close()

	prov := providerForAsyncServer(ts.server.URL)
	model := NewImageModel(prov, modelID)

	// Provide a second file and mask to trigger all three warning types
	mask := &provider.ImageFile{Type: "url", URL: "https://example.com/mask.png"}
	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Trigger warnings",
		Size:   "1024x1024",
		Files: []provider.ImageFile{
			{Type: "url", URL: "https://example.com/a.png"},
			{Type: "url", URL: "https://example.com/b.png"},
		},
		Mask: mask,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Warnings) != 3 {
		t.Errorf("expected 3 warnings, got %d: %v", len(result.Warnings), result.Warnings)
	}

	feats := map[string]bool{}
	for _, w := range result.Warnings {
		feats[w.Type+"/"+w.Feature] = true
		if w.Type == "other" && !strings.Contains(w.Message, "Fireworks only supports a single input image") {
			t.Errorf("unexpected other warning %q", w.Message)
		}
	}
	for _, want := range []string{"unsupported/size", "other/", "unsupported/mask"} {
		if !feats[want] {
			t.Errorf("missing warning %s in %+v", want, result.Warnings)
		}
	}
}

// TestFireworksFluxKontextAsync is an integration test that runs against the live Fireworks API.
// It is skipped unless FIREWORKS_API_KEY is set.
func TestFireworksFluxKontextAsync(t *testing.T) {
	if os.Getenv("FIREWORKS_API_KEY") == "" {
		t.Skip("Skipping: FIREWORKS_API_KEY not set")
	}

	prov := New(Config{
		APIKey: os.Getenv("FIREWORKS_API_KEY"),
	})
	model, err := prov.ImageModel("accounts/fireworks/models/flux-kontext-pro")
	if err != nil {
		t.Fatalf("failed to get model: %v", err)
	}

	result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:      "A serene mountain lake at sunset, photorealistic",
		AspectRatio: "16:9",
	})
	if err != nil {
		t.Fatalf("image generation failed: %v", err)
	}

	if len(result.Image) == 0 {
		t.Error("expected non-empty image bytes in result")
	}
	t.Logf("Generated image: %d bytes (%s)", len(result.Image), result.MimeType)
}
