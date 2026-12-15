package xai

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/xai/src/xai-video-model.test.ts.

type tsRoundTripFunc func(*http.Request) (*http.Response, error)

func (f tsRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TS: packages/xai/src/xai-video-model.test.ts :: XaiVideoModel > upload delivery > rejects invalid upload configuration before HTTP: %j
func TestTSPortXAIVideoRejectsInvalidUploadConfiguration(t *testing.T) {
	cases := []struct {
		name   string
		output interface{}
	}{
		{`{"uploadUrl":""}`, map[string]interface{}{"uploadUrl": ""}},
		{`{"uploadUrl":"not-a-url"}`, map[string]interface{}{"uploadUrl": "not-a-url"}},
		{`{"uploadUrl":"http://example.com/video.mp4?signature=secret"}`, map[string]interface{}{"uploadUrl": "http://example.com/video.mp4?signature=secret"}},
		{`{"uploadUrl":"https://user:password@example.com/video.mp4"}`, map[string]interface{}{"uploadUrl": "https://user:password@example.com/video.mp4"}},
		{`{"uploadUrl":"https://example.com/video.mp4#fragment"}`, map[string]interface{}{"uploadUrl": "https://example.com/video.mp4#fragment"}},
		{`{"upload_url":"https://example.com/video.mp4"}`, map[string]interface{}{"upload_url": "https://example.com/video.mp4"}},
		{`{"uploadUrl":42}`, map[string]interface{}{"uploadUrl": 42}},
		{`{}`, map[string]interface{}{}},
		{`null`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent := 0
			client := &http.Client{Transport: tsRoundTripFunc(func(*http.Request) (*http.Response, error) {
				sent++
				return nil, errors.New("no HTTP expected")
			})}
			m := NewVideoModel(New(Config{APIKey: "test-api-key", BaseURL: "https://api.x.ai/v1", HTTPClient: client}), "grok-imagine-video")
			_, err := m.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
				Prompt: "p", ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"output": c.output}},
			}})
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || ia.Message != "Invalid xAI video provider options for upload delivery." {
				t.Fatalf("err = %v, want InvalidArgumentError 'Invalid xAI video provider options for upload delivery.'", err)
			}
			if sent != 0 {
				t.Fatalf("requests = %d, want 0", sent)
			}
		})
	}
}
