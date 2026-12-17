package fireworks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortImageCapabilities(t *testing.T) {
	rows := []struct {
		modelID string
		file    *bool
		mask    *bool
	}{
		{"accounts/fireworks/models/flux-kontext-pro", boolPtr(true), boolPtr(false)},
		{"accounts/fireworks/models/playground-v2-5-1024px-aesthetic", boolPtr(false), boolPtr(false)},
		{"accounts/fireworks/models/custom-image-model", nil, nil},
	}
	for _, r := range rows {
		t.Run(r.modelID, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "k", BaseURL: "https://api.example.com"}), r.modelID)
			if got := m.SupportsFileInputs(); !boolPtrEqual(got, r.file) {
				t.Errorf("SupportsFileInputs = %v, want %v", got, r.file)
			}
			if got := m.SupportsMaskInputs(); !boolPtrEqual(got, r.mask) {
				t.Errorf("SupportsMaskInputs = %v, want %v", got, r.mask)
			}
		})
	}
}

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > constructor > should expose correct provider and model information
func TestTSPortImageModelInfo(t *testing.T) {
	// TS builds the model with a test config whose provider is "fireworks"; the
	// Go model always reports the factory value "fireworks.image".
	m := NewImageModel(New(Config{APIKey: "k"}), "accounts/fireworks/models/flux-1-dev-fp8")
	if m.Provider() != "fireworks.image" || m.ModelID() != "accounts/fireworks/models/flux-1-dev-fp8" || m.SpecificationVersion() != "v4" || m.MaxImagesPerCall() != 1 {
		t.Fatalf("provider=%q id=%q spec=%q max=%d", m.Provider(), m.ModelID(), m.SpecificationVersion(), m.MaxImagesPerCall())
	}
}

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > doGenerate > should reject invalid provider options
func TestTSPortImageRejectsInvalidProviderOptions(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&calls, 1) }))
	defer srv.Close()
	m := NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL + "/v1"}), "accounts/fireworks/models/flux-1-dev-fp8")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:          "A cute baby sea otter",
		ProviderOptions: map[string]interface{}{"fireworks": map[string]interface{}{"output_format": "webp"}},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid fireworks provider options") {
		t.Fatalf("error = %v", err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > doGenerate > should respect the abort signal
func TestTSPortImageRespectsAbort(t *testing.T) {
	// Go idiom: context cancellation. TS asserts the JS message 'This
	// operation was aborted'; Go asserts the error is context.Canceled.
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	m := NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL + "/v1"}), "accounts/fireworks/models/flux-1-dev-fp8")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "A cute baby sea otter"})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("DoGenerate did not return after cancel")
	}
}

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > async models (flux-kontext-*) > should enforce pollTimeoutMillis while a polling request is pending
func TestTSPortImagePollTimeoutAbortsPendingPoll(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	submit := "/v1/workflows/" + modelID
	pollReached := make(chan struct{})
	pollAborted := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case submit:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"request_id":"test-request-123"}`)
		case submit + "/get_result":
			// A poll that never answers: it ends only when the client aborts. The
			// body is drained first so the server notices the client disconnect.
			_, _ = io.Copy(io.Discard, r.Body)
			close(pollReached)
			select {
			case <-r.Context().Done():
				close(pollAborted)
			case <-time.After(10 * time.Second):
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL + "/v1", ImagePollIntervalMs: 10, ImagePollTimeoutMs: 25}), modelID)
	// The deadline is fired by the test once the poll has reached the server,
	// not by wall clock, so a slow machine cannot beat the poll to it.
	fire := make(chan func(), 1)
	m.afterFunc = func(_ time.Duration, f func()) *time.Timer {
		fire <- f
		return time.AfterFunc(time.Hour, func() {})
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A cute baby sea otter"})
		done <- err
	}()
	select {
	case <-pollReached:
	case err := <-done:
		t.Fatalf("returned before the poll started: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the poll never started")
	}
	(<-fire)()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Fireworks image generation timed out after 25ms") {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("DoGenerate did not return")
	}
	// The handler closes the channel once the client has dropped the poll.
	select {
	case <-pollAborted:
	case <-time.After(5 * time.Second):
		t.Fatal("the pending polling request was not aborted")
	}
}
