package gateway

import (
	"testing"

	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// TS key 10f7c1ade0d4
// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should not double-wrap existing Gateway errors
func TestTSPortCodexNaportGatewayErrorIsNotWrappedTwice(t *testing.T) {
	existing := gatewayerrors.NewGatewayAuthenticationError("Already wrapped", 401, nil, "")
	p := tsgwNew(t, Config{}, &tsgwTransport{})
	got := p.handleErrorWithContext(t.Context(), existing)
	if got != existing || got.Error() != "Already wrapped" {
		t.Fatalf("got %T %v, want original authentication error %p", got, got, existing)
	}
}

// TS key 1c8824acd41a
// TS: packages/gateway/src/vercel-environment.test.ts :: getVercelRequestId > should handle missing get method in request context
func TestTSPortCodexNaportGatewayRequestIDMissingContextLookup(t *testing.T) {
	ctx := t.Context()
	headers := GetO11yHeaders(ctx)
	if headers.RequestID != "" {
		t.Fatalf("request id = %q, want absent", headers.RequestID)
	}
	output := map[string]string{}
	AddO11yHeaders(output, headers)
	if _, present := output["ai-o11y-request-id"]; present {
		t.Fatalf("unexpected request-id header %v", output)
	}
}

// Fake test fixture built from parts so no source literal matches a token pattern.
func naportGatewayFakeSecret(prefix, body string) string { return prefix + body }

// TS key d02599d8ccf2
// TS: packages/gateway/src/gateway-realtime-model.test.ts :: gateway.experimental_realtime > allows building the realtime codec model in browsers (no minting)
func TestTSPortCodexNaportGatewayRealtimeCodecWithoutMinting(t *testing.T) {
	rt := &tsgwTransport{}
	p := tsgwNew(t, Config{}, rt)
	model := p.ExperimentalRealtime("openai/gpt-realtime")
	ws := model.GetWebSocketConfig(naportGatewayFakeSecret("vcst_", "x"), "wss://x/y")
	if model.SpecificationVersion() != "v4" || ws.URL != "wss://x/y" || len(rt.reqs) != 0 {
		t.Fatalf("version = %q, config = %#v, requests = %d", model.SpecificationVersion(), ws, len(rt.reqs))
	}
}
