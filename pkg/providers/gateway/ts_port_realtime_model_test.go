package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ports of packages/gateway/src/gateway-realtime-model.test.ts. TS builds the
// model from a config with a createClientSecret hook and a getHeaders hook;
// Go's RealtimeModel has neither: it mints over HTTP through the provider
// (POST <origin>/v1/realtime/client-secrets) and resolves its server headers
// from the provider config, so each case builds a Provider over the in-memory
// transport and states what the TS hook assertion becomes.

const tsrtBase = "https://ai-gateway.vercel.sh/v4/ai"

func tsrtModel(t *testing.T, cfg Config, rt *tsgwTransport, modelID string) *RealtimeModel {
	t.Helper()
	if cfg.BaseURL == "" {
		cfg.BaseURL = tsrtBase
	}
	if cfg.APIKey == "" {
		cfg.APIKey = "vcst_test-secret"
	}
	return tsgwNew(t, cfg, rt).ExperimentalRealtime(modelID)
}

func TestTSPortRealtimeModel(t *testing.T) {
	const gptRealtime = "openai/gpt-realtime"
	const wantURL = "wss://ai-gateway.vercel.sh/v4/ai/realtime-model?ai-model-id=openai%2Fgpt-realtime"

	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > rejects unsupported intents during serialization as well as connection setup
	t.Run("unsupported intents in serialization", func(t *testing.T) {
		m := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime)
		_, err := m.SerializeClientEventForIntent(provider.RealtimeClientEvent{Type: "response-create"}, provider.RealtimeSessionIntentTranscription)
		if err == nil || !strings.Contains(err.Error(), "does not support") {
			t.Fatalf("serialize error = %v", err)
		}
		_, err = m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{}, provider.RealtimeSessionIntentTranscription)
		if err == nil || !strings.Contains(err.Error(), "does not support") {
			t.Fatalf("buildSessionConfig error = %v", err)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > exposes the v4 specification, provider, and model id
	t.Run("specification provider model id", func(t *testing.T) {
		m := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime)
		if m.SpecificationVersion() != "v4" || m.Provider() != "gateway.realtime" || m.ModelID() != gptRealtime {
			t.Fatalf("%s %s %s", m.SpecificationVersion(), m.Provider(), m.ModelID())
		}
	})
	mint := func(t *testing.T, cfg Config, modelID string, opts provider.ClientSecretOptions, body string) (provider.ClientSecretResult, *tsgwTransport) {
		t.Helper()
		rt := &tsgwTransport{body: body}
		res, err := tsrtModel(t, cfg, rt, modelID).DoCreateClientSecret(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		return res, rt
	}
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > doCreateClientSecret > returns the minted client secret and a wss realtime url with the ai-model-id query
	t.Run("minted secret and wss url", func(t *testing.T) {
		res, _ := mint(t, Config{}, gptRealtime, provider.ClientSecretOptions{}, `{"token":"vcst_test-secret"}`)
		if res.Token != "vcst_test-secret" || res.URL != wantURL {
			t.Fatalf("result = %+v", res)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > doCreateClientSecret > upgrades an http base url to ws (local development)
	t.Run("http base to ws", func(t *testing.T) {
		res, _ := mint(t, Config{BaseURL: "http://localhost:3000/v4/ai"}, gptRealtime, provider.ClientSecretOptions{}, `{"token":"vcst_test-secret"}`)
		if res.URL != "ws://localhost:3000/v4/ai/realtime-model?ai-model-id=openai%2Fgpt-realtime" {
			t.Fatalf("url = %q", res.URL)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > doCreateClientSecret > passes the model id through verbatim (the gateway owns qualification)
	t.Run("model id verbatim", func(t *testing.T) {
		res, _ := mint(t, Config{}, "gpt-realtime-2", provider.ClientSecretOptions{}, `{"token":"vcst_test-secret"}`)
		if res.URL != "wss://ai-gateway.vercel.sh/v4/ai/realtime-model?ai-model-id=gpt-realtime-2" {
			t.Fatalf("url = %q", res.URL)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > doCreateClientSecret > forwards modelId + expiresAfterSeconds to the mint hook and surfaces expiresAt
	t.Run("forwards model and expiry to the mint and surfaces expiresAt", func(t *testing.T) {
		// Go has no createClientSecret hook; the mint is the HTTP request, so the TS toHaveBeenCalledWith
		// ({modelId, expiresAfterSeconds}) is asserted on that request's body (model, expiresIn).
		secs := 120
		res, rt := mint(t, Config{}, "openai/gpt-realtime-2", provider.ClientSecretOptions{ExpiresAfterSeconds: &secs}, `{"token":"vcst_minted","expiresAt":1700000060}`)
		req := rt.last(t)
		if req.URL.Path != "/v1/realtime/client-secrets" {
			t.Fatalf("mint path = %q", req.URL.Path)
		}
		body := tsgwReqJSON(t, rt)
		if body["model"] != "openai/gpt-realtime-2" || body["expiresIn"] != float64(120) {
			t.Fatalf("mint body = %v", body)
		}
		if res.Token != "vcst_minted" || res.ExpiresAt == nil || *res.ExpiresAt != 1_700_000_060 {
			t.Fatalf("result = %+v", res)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > doCreateClientSecret > omits expiresAt when the mint hook does not return one
	t.Run("omits expiresAt", func(t *testing.T) {
		// TS: 'expiresAt' in result is false; Go: the pointer is nil (unset).
		res, _ := mint(t, Config{}, gptRealtime, provider.ClientSecretOptions{}, `{"token":"vcst_test-secret"}`)
		if res.ExpiresAt != nil {
			t.Fatalf("expiresAt = %v", *res.ExpiresAt)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > getWebSocketConfig > smuggles the bearer token through the subprotocol (browser has no header channel)
	t.Run("bearer through subprotocol", func(t *testing.T) {
		cfg := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).GetWebSocketConfig("vck_test-token", wantURL)
		if cfg.URL != wantURL || !reflect.DeepEqual(cfg.Protocols, []string{GatewayRealtimeSubprotocol, GatewayAuthSubprotocolPrefix + "vck_test-token"}) {
			t.Fatalf("config = %+v", cfg)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > getWebSocketConfig > smuggles optional team scoping through the subprotocol
	t.Run("team through subprotocol", func(t *testing.T) {
		cfg := tsrtModel(t, Config{TeamIDOrSlug: "team_123"}, &tsgwTransport{}, gptRealtime).GetWebSocketConfig("vck_test-token", wantURL)
		if got := GetGatewayRealtimeTeamIDOrSlug(strings.Join(cfg.Protocols, ", ")); got != "team_123" {
			t.Fatalf("team = %q (protocols %v)", got, cfg.Protocols)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > getServerWebSocketConfig > returns a header-authenticated Gateway WebSocket connection
	t.Run("server config header-authenticated", func(t *testing.T) {
		// TS toEqual({url, headers: {Authorization}}) with a test getHeaders hook returning only Authorization.
		// Go resolves the headers from the provider (adds auth method, protocol version, user agent), so the url
		// is compared exactly and the headers by the Authorization entry (exact header-set equality is not made).
		conn, err := tsrtModel(t, Config{APIKey: "vcst_test-secret"}, &tsgwTransport{}, gptRealtime).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if conn.URL != wantURL || conn.Headers["authorization"] != "Bearer vcst_test-secret" {
			t.Fatalf("connection = %+v", conn)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > getServerWebSocketConfig > includes team scoping as a header for server-side connections
	t.Run("server config team header", func(t *testing.T) {
		conn, err := tsrtModel(t, Config{APIKey: "vck_test-token", TeamIDOrSlug: "my-team"}, &tsgwTransport{}, gptRealtime).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		// header names are lower-cased (TS getHeaders goes through withUserAgentSuffix); subset check, see above.
		if conn.Headers["authorization"] != "Bearer vck_test-token" || conn.Headers["x-vercel-ai-gateway-team"] != "my-team" {
			t.Fatalf("headers = %v", conn.Headers)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > getServerWebSocketConfig > rejects unsupported endpoint intents
	t.Run("server config rejects unsupported intent", func(t *testing.T) {
		_, err := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntentTranscription})
		if err == nil || !strings.Contains(err.Error(), "does not support the 'transcription' session intent") {
			t.Fatalf("error = %v", err)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > normalized identity codec > passes server events through unchanged
	t.Run("codec server events unchanged", func(t *testing.T) {
		// TS asserts object identity (toBe). Go decodes JSON into a struct, so identity cannot hold; the
		// decoded fields equal the frame's and Raw is the frame itself.
		raw := json.RawMessage(`{"type":"response-created","responseId":"resp_1","raw":{}}`)
		evs, err := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).ParseServerEvent(raw)
		if err != nil || len(evs) != 1 || evs[0].Type != "response-created" || evs[0].ResponseID != "resp_1" || string(evs[0].Raw) != string(raw) {
			t.Fatalf("events = %+v, err = %v", evs, err)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > normalized identity codec > passes client events through unchanged
	t.Run("codec client events unchanged", func(t *testing.T) {
		// Identity (toBe) becomes an exact wire frame: only the event's own field, no extra keys.
		out, err := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).SerializeClientEvent(provider.RealtimeClientEvent{Type: "response-create"})
		if err != nil || string(out) != `{"type":"response-create"}` {
			t.Fatalf("frame = %s, err = %v", out, err)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > normalized identity codec > passes session config through unchanged
	t.Run("codec session config unchanged", func(t *testing.T) {
		instr, voice := "be concise", "alloy"
		cfg := provider.RealtimeSessionConfig{Instructions: &instr, Voice: &voice}
		got := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).BuildSessionConfig(cfg)
		// TS toBe identity: Go returns a copy of the struct value; the content is equal.
		if !reflect.DeepEqual(got, cfg) {
			t.Fatalf("config = %+v", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: GatewayRealtimeModel > normalized identity codec > passes session-update provider options through unchanged
	t.Run("codec session-update provider options unchanged", func(t *testing.T) {
		instr := "be concise"
		ev := provider.RealtimeClientEvent{Type: "session-update", Config: provider.RealtimeSessionConfig{
			Instructions:    &instr,
			ProviderOptions: map[string]interface{}{"gateway": map[string]interface{}{"tags": []interface{}{"demo"}, "user": "user-1"}},
		}}
		out, err := tsrtModel(t, Config{}, &tsgwTransport{}, gptRealtime).SerializeClientEvent(ev)
		if err != nil {
			t.Fatal(err)
		}
		var got interface{}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		tsgwJSONEq(t, got, `{"type":"session-update","config":{"instructions":"be concise","providerOptions":{"gateway":{"tags":["demo"],"user":"user-1"}}}}`)
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: reuses HTTP auth headers for OIDC server connections
	t.Run("OIDC server headers", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "")
		p := tsgwNew(t, Config{TeamIDOrSlug: "team-example", Headers: map[string]string{"x-custom": "example"}}, &tsgwTransport{})
		ctx := ContextWithVercelOIDCToken(context.Background(), "oidc-test-token")
		conn, err := p.ExperimentalRealtime(gptRealtime).GetServerConnection(ctx, provider.RealtimeServerConnectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"authorization":               "Bearer oidc-test-token",
			"ai-gateway-auth-method":      "oidc",
			"ai-gateway-protocol-version": "0.0.1",
			"x-vercel-ai-gateway-team":    "team-example",
			"x-custom":                    "example",
		}
		for k, v := range want {
			if conn.Headers[k] != v {
				t.Fatalf("header %s = %q, want %q (headers %v)", k, conn.Headers[k], v, conn.Headers)
			}
		}
		if !strings.Contains(conn.Headers["user-agent"], "ai-sdk-gateway/") {
			t.Fatalf("user-agent = %q", conn.Headers["user-agent"])
		}
	})
	// TS: packages/gateway/src/gateway-realtime-model.test.ts :: wraps getToken auth failures in a GatewayAuthenticationError
	t.Run("getToken auth failure", func(t *testing.T) {
		p := tsgwNew(t, Config{}, &tsgwTransport{})
		_, err := p.GetRealtimeToken(context.Background(), provider.RealtimeFactoryGetTokenOptions{Model: "openai/gpt-realtime-2"})
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) {
			t.Fatalf("error = %T %v, want GatewayAuthenticationError", err, err)
		}
	})
}
