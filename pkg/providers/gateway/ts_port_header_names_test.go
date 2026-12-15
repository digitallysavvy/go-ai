package gateway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ported from the "gateway headers" block of packages/gateway/src/errors/parse-auth-method.test.ts.

func TestTSPortGatewayHeaderNames(t *testing.T) {
	rt := &tsgwTransport{}
	p := tsgwNew(t, Config{APIKey: "k", TeamIDOrSlug: "team"}, rt)
	m, err := p.LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	h := rt.last(t).Header
	names := map[string]string{}
	for k, v := range h {
		names[strings.ToLower(k)] = v[0]
	}
	// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: gateway headers > should export the correct auth method header name
	t.Run("auth method header name", func(t *testing.T) {
		if names["ai-gateway-auth-method"] != "api-key" {
			t.Fatalf("headers = %v", http.Header(h))
		}
	})
	// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: gateway headers > should export the correct Vercel AI Gateway team header name
	t.Run("team header name", func(t *testing.T) {
		if names["x-vercel-ai-gateway-team"] != "team" || vercelAIGatewayTeamHeader != "x-vercel-ai-gateway-team" {
			t.Fatalf("headers = %v, const = %q", http.Header(h), vercelAIGatewayTeamHeader)
		}
	})
}
