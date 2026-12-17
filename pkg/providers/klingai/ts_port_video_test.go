package klingai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func tpMotionStartOptions(po map[string]interface{}) *provider.VideoModelV3StartOptions {
	return &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
		Prompt: "A character performs a graceful dance", ProviderOptions: po,
	}}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > constructor > should expose correct provider and model information
func TestTSPortVideoModelInfo(t *testing.T) {
	model, server := newKlingAITestModel(t, "kling-v2.6-motion-control", func(http.ResponseWriter, *http.Request) {})
	defer server.Close()
	if model.Provider() != "klingai.video" || model.ModelID() != "kling-v2.6-motion-control" || model.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q id=%q spec=%q", model.Provider(), model.ModelID(), model.SpecificationVersion())
	}
	if n := model.MaxVideosPerCall(); n == nil || *n != 1 {
		t.Fatalf("MaxVideosPerCall = %v", n)
	}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > constructor > should accept custom model IDs in constructor
func TestTSPortVideoModelCustomID(t *testing.T) {
	model, server := newKlingAITestModel(t, "kling-v2.6-t2v", func(http.ResponseWriter, *http.Request) {})
	defer server.Close()
	if model.ModelID() != "kling-v2.6-t2v" {
		t.Fatalf("ModelID = %q", model.ModelID())
	}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > constructor > should throw NoSuchModelError for unknown model IDs on doStart
func TestTSPortVideoModelUnknownIDOnDoStart(t *testing.T) {
	var calls int32
	model, server := newKlingAITestModel(t, "unknown-model", func(http.ResponseWriter, *http.Request) { atomic.AddInt32(&calls, 1) })
	defer server.Close()
	_, err := model.DoStart(context.Background(), tpMotionStartOptions(map[string]interface{}{"klingai": map[string]interface{}{
		"videoUrl": "https://example.com/reference-motion.mp4", "characterOrientation": "image", "mode": "std",
	}}))
	var ns *providererrors.NoSuchModelError
	if !errors.As(err, &ns) || !strings.Contains(err.Error(), "No such videoModel: unknown-model") {
		t.Fatalf("error = %T %v", err, err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > error handling > should throw when motion control provider options are missing required fields
func TestTSPortMotionControlMissingFields(t *testing.T) {
	var calls int32
	model, server := newKlingAITestModel(t, "kling-v2.6-motion-control", func(http.ResponseWriter, *http.Request) { atomic.AddInt32(&calls, 1) })
	defer server.Close()
	_, err := model.DoStart(context.Background(), tpMotionStartOptions(map[string]interface{}{"klingai": map[string]interface{}{}}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > error handling > should throw when klingai provider options are missing entirely for motion control
func TestTSPortMotionControlMissingOptions(t *testing.T) {
	model, server := newKlingAITestModel(t, "kling-v2.6-motion-control", func(http.ResponseWriter, *http.Request) {})
	defer server.Close()
	_, err := model.DoStart(context.Background(), tpMotionStartOptions(map[string]interface{}{}))
	if err == nil || !strings.Contains(err.Error(), "providerOptions.klingai") {
		t.Fatalf("error = %v, want it to contain providerOptions.klingai", err)
	}
}

// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > doStatus > should preserve the $taskId task ID as a URL path segment
func TestTSPortDoStatusPreservesDotSegments(t *testing.T) {
	rows := []struct{ taskID, encoded string }{{".", "%252E"}, {"..", "%252E%252E"}}
	for _, r := range rows {
		t.Run(r.taskID, func(t *testing.T) {
			var gotURI string
			model, server := newKlingAITestModel(t, "kling-v2.6-t2v", func(w http.ResponseWriter, req *http.Request) {
				gotURI = req.RequestURI
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"task_id":"x","task_status":"processing"}}`))
			})
			defer server.Close()
			op, _ := json.Marshal(klingaiOperation{TaskID: r.taskID, EndpointPath: "/v1/videos/text2video"})
			if _, err := model.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op}); err != nil {
				t.Fatal(err)
			}
			if want := "/v1/videos/text2video/" + r.encoded; gotURI != want {
				t.Fatalf("request URI = %q, want %q", gotURI, want)
			}
		})
	}
}

// tpAuthRequest sends one DoStart through a provider built from cfg and
// returns the request headers the server saw.
func tpAuthRequest(t *testing.T, cfg Config) http.Header {
	t.Helper()
	var got http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{"task_id":"task-abc-123","task_status":"submitted"}}`))
	}))
	t.Cleanup(server.Close)
	cfg.BaseURL = server.URL
	prov, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	model, err := newVideoModel(prov, "kling-v2.6-motion-control")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoStart(context.Background(), tpMotionStartOptions(map[string]interface{}{"klingai": map[string]interface{}{
		"videoUrl": "https://example.com/reference-motion.mp4", "characterOrientation": "image", "mode": "std",
	}}))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > authentication > should send the resolved token as a bearer token
func TestTSPortProviderSendsBearerToken(t *testing.T) {
	clearKlingAICredentialEnv(t)
	h := tpAuthRequest(t, Config{APIKey: "test-api-key"})
	if got := h.Get("Authorization"); got != "Bearer test-api-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > authentication > should forward legacy credentials to the token resolver
func TestTSPortProviderForwardsLegacyCredentials(t *testing.T) {
	clearKlingAICredentialEnv(t)
	h := tpAuthRequest(t, Config{AccessKey: "test-ak", SecretKey: "test-sk"})
	token := strings.TrimPrefix(h.Get("Authorization"), "Bearer ")
	if token == h.Get("Authorization") || tpIss(t, token) != "test-ak" {
		t.Fatalf("Authorization = %q", h.Get("Authorization"))
	}
}

// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > authentication > should merge custom headers
func TestTSPortProviderMergesCustomHeaders(t *testing.T) {
	clearKlingAICredentialEnv(t)
	h := tpAuthRequest(t, Config{APIKey: "test-api-key", Headers: map[string]string{"Custom-Header": "custom-value"}})
	if h.Get("Custom-Header") != "custom-value" || h.Get("Authorization") != "Bearer test-api-key" {
		t.Fatalf("headers = %v", h)
	}
}
