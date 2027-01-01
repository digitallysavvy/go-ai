package bytedance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func tsPortVideoModel(t *testing.T, id string) provider.VideoModelV3 {
	t.Helper()
	prov, err := New(Config{APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := prov.VideoModel(id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TS: packages/bytedance/src/bytedance-video-model.test.ts :: ByteDanceVideoModel > constructor > should expose correct provider and model information
func TestTSPortVideoModelInfo(t *testing.T) {
	m := tsPortVideoModel(t, "seedance-1-0-pro-250528")
	if m.Provider() != "bytedance.video" || m.ModelID() != "seedance-1-0-pro-250528" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
	if max := m.MaxVideosPerCall(); max == nil || *max != 1 {
		t.Fatalf("MaxVideosPerCall = %v", max)
	}
}

// TS: packages/bytedance/src/bytedance-video-model.test.ts :: ByteDanceVideoModel > constructor > should support different model IDs
func TestTSPortVideoModelDifferentIDs(t *testing.T) {
	if got := tsPortVideoModel(t, "seedance-1-5-pro-251215").ModelID(); got != "seedance-1-5-pro-251215" {
		t.Fatalf("ModelID = %q", got)
	}
}

// TS: packages/bytedance/src/bytedance-video-model.test.ts :: ByteDanceVideoModel > constructor > should support custom model IDs
func TestTSPortVideoModelCustomIDs(t *testing.T) {
	if got := tsPortVideoModel(t, "custom-model-id").ModelID(); got != "custom-model-id" {
		t.Fatalf("ModelID = %q", got)
	}
}

// TS: packages/bytedance/src/bytedance-video-model.test.ts :: ByteDanceVideoModel > webhooks > should leave the generic webhook hook undefined
func TestTSPortVideoModelHasNoGenericWebhookHook(t *testing.T) {
	if _, ok := tsPortVideoModel(t, "seedance-1-0-pro-250528").(provider.VideoModelWebhookHandler); ok {
		t.Fatal("the model implements the generic webhook hook")
	}
}

// TS: packages/bytedance/src/bytedance-video-model.test.ts :: ByteDanceVideoModel > doStatus > should preserve the $taskId task ID as a URL path segment
func TestTSPortDoStatusPreservesDotTaskIDs(t *testing.T) {
	for taskID, encoded := range map[string]string{".": "%252E", "..": "%252E%252E"} {
		t.Run(taskID, func(t *testing.T) {
			var gotURI string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotURI = r.RequestURI
				_, _ = w.Write([]byte(`{"id":"x","status":"succeeded","content":{"video_url":"https://cdn.example.com/v.mp4"},"usage":{}}`))
			}))
			defer server.Close()
			model := newVideoModel(providerForServer(t, server.URL), "seedance-1-0-pro-250528")
			op, _ := json.Marshal(bytedanceOperation{TaskID: taskID})
			if _, err := model.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op}); err != nil {
				t.Fatal(err)
			}
			if want := "/api/v3/contents/generations/tasks/" + encoded; gotURI != want {
				t.Fatalf("request URI = %q, want %q", gotURI, want)
			}
		})
	}
}
