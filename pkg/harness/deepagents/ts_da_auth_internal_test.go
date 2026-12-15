package deepagents

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func daEnv(kv ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func TestTSDAResolveEnv(t *testing.T) {
	check := func(t *testing.T, got, want map[string]string) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("env = %v, want %v", got, want)
		}
	}
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > pins anthropic auth when selected
	t.Run("pins anthropic auth when selected", func(t *testing.T) {
		check(t, resolveEnv(harness.AuthMode("anthropic"), daEnv("ANTHROPIC_API_KEY", "sk-ant", "ANTHROPIC_BASE_URL", "https://example.test", "AI_GATEWAY_API_KEY", "ambient-gw")),
			daEnv("ANTHROPIC_API_KEY", "sk-ant", "ANTHROPIC_BASE_URL", "https://example.test"))
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > passes through an anthropic auth token
	t.Run("passes through an anthropic auth token", func(t *testing.T) {
		check(t, resolveEnv(harness.AuthMode("anthropic"), daEnv("ANTHROPIC_AUTH_TOKEN", "tok")), daEnv("ANTHROPIC_AUTH_TOKEN", "tok"))
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > routes through the gateway anthropic endpoint (no /v1 suffix)
	t.Run("routes through the gateway anthropic endpoint (no /v1 suffix)", func(t *testing.T) {
		env := resolveEnv(harness.AuthMode("ai-gateway"), daEnv("AI_GATEWAY_API_KEY", "gw-key"))
		if env["AI_GATEWAY_API_KEY"] != "gw-key" || env["ANTHROPIC_API_KEY"] != "gw-key" || env["ANTHROPIC_BASE_URL"] != "https://ai-gateway.vercel.sh" {
			t.Fatalf("env = %v", env)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > trims a trailing slash from a custom gateway base url
	t.Run("trims a trailing slash from a custom gateway base url", func(t *testing.T) {
		env := resolveEnv(harness.AuthMode("ai-gateway"), daEnv("AI_GATEWAY_API_KEY", "gw-key", "AI_GATEWAY_BASE_URL", "https://gw.test/"))
		if env["ANTHROPIC_BASE_URL"] != "https://gw.test" {
			t.Fatalf("env = %v", env)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > falls back to ambient gateway env before ambient anthropic creds
	t.Run("falls back to ambient gateway env before ambient anthropic creds", func(t *testing.T) {
		env := resolveEnv(harness.Authentication{}, daEnv("AI_GATEWAY_API_KEY", "ambient-gw", "ANTHROPIC_API_KEY", "ambient-ant"))
		if env["AI_GATEWAY_API_KEY"] != "ambient-gw" || env["ANTHROPIC_API_KEY"] != "ambient-gw" || env["ANTHROPIC_BASE_URL"] != "https://ai-gateway.vercel.sh" {
			t.Fatalf("env = %v", env)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > falls back to ambient OIDC token as the gateway key
	t.Run("falls back to ambient OIDC token as the gateway key", func(t *testing.T) {
		env := resolveEnv(harness.Authentication{}, daEnv("VERCEL_OIDC_TOKEN", "oidc-token"))
		if env["AI_GATEWAY_API_KEY"] != "oidc-token" {
			t.Fatalf("env = %v", env)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > falls back to ambient anthropic when no gateway creds exist
	t.Run("falls back to ambient anthropic when no gateway creds exist", func(t *testing.T) {
		check(t, resolveEnv(harness.Authentication{}, daEnv("ANTHROPIC_API_KEY", "ambient-ant")), daEnv("ANTHROPIC_API_KEY", "ambient-ant"))
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > does not treat another harness native token as authentication
	t.Run("does not treat another harness native token as authentication", func(t *testing.T) {
		check(t, resolveEnv(harness.Authentication{}, daEnv("CLAUDE_CODE_OAUTH_TOKEN", "native-token")), map[string]string{})
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > uses a supplied authentication environment instead of ambient credentials
	t.Run("uses a supplied authentication environment instead of ambient credentials", func(t *testing.T) {
		auth := harness.AuthEnvironment(daEnv("ANTHROPIC_API_KEY", "programmatic-anthropic-key"))
		ambient := daEnv("AI_GATEWAY_API_KEY", "ambient-gateway-key")
		check(t, resolveEnv(auth, ambient), daEnv("ANTHROPIC_API_KEY", "programmatic-anthropic-key"))
		if got := resolveAuthenticationMode(auth, ambient); got != AuthAnthropic {
			t.Fatalf("mode = %q, want anthropic", got)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsEnv > supports string authentication modes
	t.Run("supports string authentication modes", func(t *testing.T) {
		check(t, resolveEnv(harness.AuthMode("anthropic"), daEnv("ANTHROPIC_API_KEY", "sk-anthropic")), daEnv("ANTHROPIC_API_KEY", "sk-anthropic"))
		check(t, resolveEnv(harness.AuthMode("ai-gateway"), daEnv("AI_GATEWAY_API_KEY", "gw-mode")),
			daEnv("AI_GATEWAY_API_KEY", "gw-mode", "ANTHROPIC_API_KEY", "gw-mode", "ANTHROPIC_BASE_URL", "https://ai-gateway.vercel.sh"))
	})
}

func TestTSDAResolveAuthenticationMode(t *testing.T) {
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsAuthenticationMode > preserves Anthropic auth despite ambient Gateway credentials
	t.Run("preserves Anthropic auth despite ambient Gateway credentials", func(t *testing.T) {
		if got := resolveAuthenticationMode(harness.AuthMode("anthropic"), daEnv("AI_GATEWAY_API_KEY", "gateway-key")); got != AuthAnthropic {
			t.Fatalf("mode = %q", got)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: resolveDeepAgentsAuthenticationMode > resolves ambient Gateway credentials to Gateway auth
	t.Run("resolves ambient Gateway credentials to Gateway auth", func(t *testing.T) {
		if got := resolveAuthenticationMode(harness.Authentication{}, daEnv("VERCEL_OIDC_TOKEN", "oidc-token")); got != AuthAIGateway {
			t.Fatalf("mode = %q", got)
		}
	})
}

func TestTSDARequestTransformations(t *testing.T) {
	rule := func(host, header, placeholder, value string) []harness.RequestTransformation {
		return []harness.RequestTransformation{{
			Match: harness.RequestTransformationMatch{Host: host, Headers: []harness.KeyValueMatcher{{
				Key: &harness.StringMatcher{Exact: header}, Value: &harness.StringMatcher{Exact: placeholder},
			}}},
			Transform: harness.RequestTransformationTransform{Headers: map[string]string{header: value}},
		}}
	}
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: createDeepAgentsRequestTransformations > injects the Anthropic API key at the configured endpoint
	t.Run("injects the Anthropic API key at the configured endpoint", func(t *testing.T) {
		got, err := createDeepAgentsRequestTransformations(createRequestTransformationsInput{
			Env: daEnv("ANTHROPIC_API_KEY", "api-secret", "ANTHROPIC_BASE_URL", "https://anthropic.example"), SandboxEnv: daEnv("ANTHROPIC_API_KEY", "sandbox-api-secret"), Auth: AuthAnthropic,
		})
		if want := rule("anthropic.example", "x-api-key", "sandbox-api-secret", "api-secret"); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, err %v, want %+v", got, err, want)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: createDeepAgentsRequestTransformations > injects the Anthropic auth token as a bearer credential
	t.Run("injects the Anthropic auth token as a bearer credential", func(t *testing.T) {
		got, err := createDeepAgentsRequestTransformations(createRequestTransformationsInput{
			Env: daEnv("ANTHROPIC_AUTH_TOKEN", "token-secret"), SandboxEnv: daEnv("ANTHROPIC_AUTH_TOKEN", "sandbox-token-secret"), Auth: AuthAnthropic,
		})
		if want := rule("api.anthropic.com", "Authorization", "Bearer sandbox-token-secret", "Bearer token-secret"); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, err %v, want %+v", got, err, want)
		}
	})
	// TS: packages/harness-deepagents/src/deepagents-auth.test.ts :: createDeepAgentsRequestTransformations > uses the resolved Gateway route
	t.Run("uses the resolved Gateway route", func(t *testing.T) {
		got, err := createDeepAgentsRequestTransformations(createRequestTransformationsInput{
			Env: daEnv("ANTHROPIC_API_KEY", "gateway-secret", "ANTHROPIC_BASE_URL", "https://gateway.example"), SandboxEnv: daEnv("ANTHROPIC_API_KEY", "sandbox-gateway-secret"), Auth: AuthAIGateway,
		})
		if want := rule("gateway.example", "x-api-key", "sandbox-gateway-secret", "gateway-secret"); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, err %v, want %+v", got, err, want)
		}
	})
}
