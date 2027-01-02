package acp

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func naportACPAgentLaunch() agentLaunch {
	return agentLaunch{
		Command: "/home/agent/.harness-bootstrap/example-acp/home/.local/bin/agent",
		Args:    []string{"acp"},
		Home:    "/home/agent/.harness-bootstrap/example-acp/home",
	}
}

func naportAssertACPBridgeEnvironment(t *testing.T, cfg bridgeConfiguration, expected string) {
	t.Helper()
	env, err := createBridgeEnvironment(cfg)
	require.NoError(t, err)
	require.Len(t, env, 1)
	require.JSONEq(t, expected, env[BridgeConfigurationEnv])
}

// TS key: c054094b622c
// TS: packages/harness-acp/src/v1/bridge/acp-v1-bridge-environment.test.ts :: ACP bridge environment > round-trips the agent launch
func TestTSPortCodexNaportACPAgentLaunch(t *testing.T) {
	naportAssertACPBridgeEnvironment(t, bridgeConfiguration{Agent: naportACPAgentLaunch()},
		`{"agent":{"command":"/home/agent/.harness-bootstrap/example-acp/home/.local/bin/agent","args":["acp"],"home":"/home/agent/.harness-bootstrap/example-acp/home"}}`)
}

// TS key: 98d522e96796
// TS: packages/harness-acp/src/v1/bridge/acp-v1-bridge-environment.test.ts :: ACP bridge environment > round-trips a Gateway launch environment
func TestTSPortCodexNaportACPGatewayEnvironment(t *testing.T) {
	naportAssertACPBridgeEnvironment(t, bridgeConfiguration{
		Agent: naportACPAgentLaunch(),
		ProviderAuthentication: &bridgeProviderAuth{
			Type: "ai-gateway",
			Env:  map[string]any{"CODEX_CONFIG": `{"model":"openai/gpt-5.5"}`},
		},
	}, `{
		"agent":{"command":"/home/agent/.harness-bootstrap/example-acp/home/.local/bin/agent","args":["acp"],"home":"/home/agent/.harness-bootstrap/example-acp/home"},
		"providerAuthentication":{"type":"ai-gateway","env":{"CODEX_CONFIG":"{\"model\":\"openai/gpt-5.5\"}"}}
	}`)
}

// TS key: f7eba03c6744
// TS: packages/harness-acp/src/v1/bridge/acp-v1-bridge-environment.test.ts :: ACP bridge environment > round-trips fixed authentication and session configuration
func TestTSPortCodexNaportACPFixedAuthentication(t *testing.T) {
	naportAssertACPBridgeEnvironment(t, bridgeConfiguration{
		Agent:          naportACPAgentLaunch(),
		Authentication: &Authentication{MethodID: "api-key", Meta: map[string]any{"apiKey": "direct-secret"}},
		ProviderAuthentication: &bridgeProviderAuth{Type: "ai-gateway", Env: map[string]any{
			"AI_GATEWAY_API_KEY":  map[string]any{"$source": "gateway-api-key"},
			"AI_GATEWAY_BASE_URL": map[string]any{"$source": "gateway-base-url"},
			"CLIENT_APP":          map[string]any{"$source": "client-app"},
			"CLIENT_APP_NAME":     map[string]any{"$source": "client-app-name"},
			"CLIENT_APP_VERSION":  map[string]any{"$source": "client-app-version"},
		}},
		ProviderEnvironment: &map[string]string{"AI_GATEWAY_API_KEY": "AI_GATEWAY_API_KEY", "AI_GATEWAY_BASE_URL": "https://gateway.example/v1"},
		SessionMeta:         map[string]any{"opaqueCredential": "session-secret"},
		ClientCapabilities:  map[string]any{"_meta": map[string]any{"parameterizedModelPicker": true}},
	}, `{
		"agent":{"command":"/home/agent/.harness-bootstrap/example-acp/home/.local/bin/agent","args":["acp"],"home":"/home/agent/.harness-bootstrap/example-acp/home"},
		"authentication":{"methodId":"api-key","meta":{"apiKey":"direct-secret"}},
		"providerAuthentication":{"type":"ai-gateway","env":{
			"AI_GATEWAY_API_KEY":{"$source":"gateway-api-key"},
			"AI_GATEWAY_BASE_URL":{"$source":"gateway-base-url"},
			"CLIENT_APP":{"$source":"client-app"},
			"CLIENT_APP_NAME":{"$source":"client-app-name"},
			"CLIENT_APP_VERSION":{"$source":"client-app-version"}
		}},
		"providerEnvironment":{"AI_GATEWAY_API_KEY":"AI_GATEWAY_API_KEY","AI_GATEWAY_BASE_URL":"https://gateway.example/v1"},
		"sessionMeta":{"opaqueCredential":"session-secret"},
		"clientCapabilities":{"_meta":{"parameterizedModelPicker":true}}
	}`)
}
