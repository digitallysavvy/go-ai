package gateway

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ported from packages/gateway/src/gateway-{image,video,embedding,reranking,
// speech,decision}-model.test.ts: the constructor, o11y-header and routing
// cases. TS passes o11yHeaders in the model config; Go reads the same
// observability headers from the VERCEL_* environment, so each case sets
// those and asserts the headers on the sent request.

func tsgwO11y(t *testing.T, kind string) {
	t.Helper()
	t.Setenv("VERCEL_DEPLOYMENT_ID", "deployment-1")
	t.Setenv("VERCEL_ENV", "production")
	t.Setenv("VERCEL_REGION", "iad1")
	req, _ := tsgwKindReq(t, kind, Config{BaseURL: "https://api.test.com", APIKey: "test-token"}, context.Background())
	h := req.Header
	if h.Get("Ai-O11y-Deployment-Id") != "deployment-1" || h.Get("Ai-O11y-Environment") != "production" || h.Get("Ai-O11y-Region") != "iad1" {
		t.Fatalf("headers = %v", h)
	}
}

func TestTSPortModelsO11yHeaders(t *testing.T) {
	// TS: packages/gateway/src/gateway-embedding-model.test.ts :: GatewayEmbeddingModel > doEmbed > should include o11y headers
	t.Run("embedding", func(t *testing.T) { tsgwO11y(t, "embedding") })
	// TS: packages/gateway/src/gateway-image-model.test.ts :: GatewayImageModel > doGenerate > should include o11y headers
	t.Run("image", func(t *testing.T) { tsgwO11y(t, "image") })
	// TS: packages/gateway/src/gateway-reranking-model.test.ts :: GatewayRerankingModel > doRerank > should include o11y headers
	t.Run("reranking", func(t *testing.T) { tsgwO11y(t, "reranking") })
	// TS: packages/gateway/src/gateway-speech-model.test.ts :: GatewaySpeechModel > doGenerate > should include o11y headers
	t.Run("speech", func(t *testing.T) { tsgwO11y(t, "speech") })
	// TS: packages/gateway/src/gateway-video-model.test.ts :: GatewayVideoModel > doGenerate > should include o11y headers
	t.Run("video", func(t *testing.T) { tsgwO11y(t, "video") })
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doGenerate > should include o11y headers
	t.Run("transcription", func(t *testing.T) { tsgwO11y(t, "transcription") })
}

func TestTSPortImageVideoConstructors(t *testing.T) {
	maxSafe := int(min(int64(9007199254740991), int64(math.MaxInt)))
	newP := func(t *testing.T) *Provider {
		return tsgwNew(t, Config{BaseURL: "https://api.test.com", APIKey: "test-token"}, &tsgwTransport{})
	}
	// TS: packages/gateway/src/gateway-image-model.test.ts :: GatewayImageModel > constructor > should create instance with correct properties
	t.Run("image properties", func(t *testing.T) {
		m := NewImageModel(newP(t), "openai/gpt-image-1")
		if m.ModelID() != "openai/gpt-image-1" || m.Provider() != "gateway" || m.SpecificationVersion() != "v4" || m.MaxImagesPerCall() != maxSafe {
			t.Fatalf("%s %s %s %d", m.ModelID(), m.Provider(), m.SpecificationVersion(), m.MaxImagesPerCall())
		}
	})
	// TS: packages/gateway/src/gateway-image-model.test.ts :: GatewayImageModel > constructor > should avoid client-side splitting even for BFL models
	t.Run("image BFL no splitting", func(t *testing.T) {
		if m := NewImageModel(newP(t), "bfl/flux-pro-1.1"); m.MaxImagesPerCall() != maxSafe {
			t.Fatalf("MaxImagesPerCall = %d", m.MaxImagesPerCall())
		}
	})
	// TS: packages/gateway/src/gateway-video-model.test.ts :: GatewayVideoModel > constructor > should create instance with correct properties
	t.Run("video properties", func(t *testing.T) {
		m := NewVideoModel(newP(t), "google/veo-2.0-generate-001")
		if m.ModelID() != "google/veo-2.0-generate-001" || m.Provider() != "gateway" || m.SpecificationVersion() != "v4" || m.MaxVideosPerCall() == nil || *m.MaxVideosPerCall() != maxSafe {
			t.Fatalf("%s %s %s", m.ModelID(), m.Provider(), m.SpecificationVersion())
		}
	})
	// TS: packages/gateway/src/gateway-video-model.test.ts :: GatewayVideoModel > constructor > should avoid client-side splitting for video models
	t.Run("video no splitting", func(t *testing.T) {
		if m := NewVideoModel(newP(t), "fal/luma-ray-2"); m.MaxVideosPerCall() == nil || *m.MaxVideosPerCall() != maxSafe {
			t.Fatalf("MaxVideosPerCall = %v", m.MaxVideosPerCall())
		}
	})
	// TS: packages/gateway/src/gateway-video-model.test.ts :: GatewayVideoModel > handleWebhookOption > should pass the factory URL and received promise straight through
	t.Run("video handleWebhookOption", func(t *testing.T) {
		calls := 0
		received := provider.VideoWebhookReceived(func(context.Context) (*provider.VideoOperationWebhook, error) {
			return &provider.VideoOperationWebhook{}, nil
		})
		factory := func(context.Context) (string, provider.VideoWebhookReceived, error) {
			calls++
			return "https://example.com/hook", received, nil
		}
		url, got, err := NewVideoModel(newP(t), "google/veo-2.0-generate-001").HandleWebhookOption(context.Background(), factory)
		if err != nil || calls != 1 || url != "https://example.com/hook" || got == nil {
			t.Fatalf("url = %q, calls = %d, err = %v", url, calls, err)
		}
		// identity of the received function: both are the same func value
		if want, have := funcPtr(received), funcPtr(got); want != have {
			t.Fatalf("received is not the factory's function")
		}
	})
}

// funcPtr compares two func values by identity through their formatted pointer.
func funcPtr(f provider.VideoWebhookReceived) string {
	return strings.TrimSpace(fmtPtr(f))
}

func fmtPtr(f provider.VideoWebhookReceived) string { return fmt.Sprintf("%p", f) }

func TestTSPortDecisionDeprecatedRoute(t *testing.T) {
	// TS: packages/gateway/src/gateway-decision-model.test.ts :: GatewayDecisionModel > routes the deprecated factory and model method through the decision protocol
	t.Run("deprecated factory and model method", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"answers":{"correct":{"type":"boolean","probability":0.97}}}`}
		p := tsgwNew(t, Config{BaseURL: "https://api.test.com", APIKey: "test-token"}, rt)
		m, err := p.EvaluationModel("typesafe-ai/jev") //nolint:staticcheck // the deprecated factory is the case
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoEvaluate(context.Background(), provider.DecisionCallOptions{ //nolint:staticcheck
			State:     "The capital of France is Paris.",
			Questions: map[string]provider.DecisionQuestion{"correct": {Type: "boolean", Instructions: "Is the statement factually correct?"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := rt.last(t)
		if req.URL.String() != "https://api.test.com/decision-model" || req.Header.Get("Ai-Decision-Model-Specification-Version") != "4" {
			t.Fatalf("request = %s %v", req.URL, req.Header)
		}
		if _, ok := req.Header["Ai-Evaluation-Model-Specification-Version"]; ok {
			t.Fatal("legacy ai-evaluation-model-specification-version header sent")
		}
		// TS also asserts provider.evaluationModel === provider.decisionModel (function identity): Go method
		// identity cannot be compared; the route and headers above are the observable half.
	})
}
