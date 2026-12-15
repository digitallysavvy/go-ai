package opencode

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
)

// Cases of opencode-auth.test.ts. TS `auth: undefined` is the zero
// Authentication; `auth: 'auto'` is AuthMode("auto"); a flat record is
// AuthEnvironment(...). TS `processEnv` omitted is a nil map.

func ocEnvEqual(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > resolves provider from explicit provider or model prefix
func TestTSOCAuthResolvesProvider(t *testing.T) {
	for _, c := range []struct {
		model, provider string
		want            ResolvedAuthenticationMode
	}{
		{"", "openai", AuthOpenAI},
		{"openai/gpt-5.1", "", AuthOpenAI},
		{"anthropic/claude-sonnet-4-5", "", AuthAnthropic},
		{"custom/model", "", AuthAnthropic},
		{"google/gemini-3.8-flash", "", AuthGoogle},
		{"xai/grok-4", "", AuthXAI},
	} {
		if got := resolveProvider(c.model, c.provider); got != c.want {
			t.Errorf("resolveProvider(model=%q, provider=%q) = %q, want %q", c.model, c.provider, got, c.want)
		}
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > splits provider-prefixed models
func TestTSOCAuthSplitsModels(t *testing.T) {
	p, m, full := SplitOpenCodeModel("anthropic/claude-sonnet-4-5", "")
	if p != "anthropic" || m != "claude-sonnet-4-5" || full != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("split = %q %q %q", p, m, full)
	}
	p, m, full = SplitOpenCodeModel("gpt-5.1", "openai")
	if p != "openai" || m != "gpt-5.1" || full != "openai/gpt-5.1" {
		t.Fatalf("split = %q %q %q", p, m, full)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > uses AI Gateway env including OIDC fallback
func TestTSOCAuthGatewayEnvOIDCFallback(t *testing.T) {
	got := resolveEnv(harness.Authentication{}, "", "", map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token", "AI_GATEWAY_BASE_URL": "https://gateway.example"})
	ocEnvEqual(t, got, map[string]string{"AI_GATEWAY_API_KEY": "oidc-token", "AI_GATEWAY_BASE_URL": "https://gateway.example/v1"})
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > prefers the selected direct provider before ambient gateway fallback
func TestTSOCAuthPrefersSelectedDirectProvider(t *testing.T) {
	got := resolveEnv(harness.AuthMode("openai"), "", "openai", map[string]string{
		"OPENAI_API_KEY": "openai-key", "AI_GATEWAY_API_KEY": "gateway-key", "AI_GATEWAY_BASE_URL": "https://gateway.example/v1",
	})
	ocEnvEqual(t, got, map[string]string{"OPENAI_API_KEY": "openai-key"})
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > uses a supplied authentication environment instead of ambient credentials
func TestTSOCAuthSuppliedEnvironmentInsteadOfAmbient(t *testing.T) {
	auth := harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "programmatic-openai-key"})
	ambient := map[string]string{"AI_GATEWAY_API_KEY": "ambient-gateway-key"}
	ocEnvEqual(t, resolveEnv(auth, "", "openai", ambient), map[string]string{"OPENAI_API_KEY": "programmatic-openai-key"})
	if got := resolveAuthenticationMode(auth, "", "openai", ambient); got != AuthOpenAI {
		t.Fatalf("mode = %q, want openai", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > resolves Google credentials from a supplied authentication environment
func TestTSOCAuthGoogleFromSuppliedEnvironment(t *testing.T) {
	auth := harness.AuthEnvironment(map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": "programmatic-google-key"})
	ocEnvEqual(t, resolveEnv(auth, "", "", nil), map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": "programmatic-google-key"})
	if got := resolveAuthenticationMode(auth, "", "", nil); got != AuthGoogle {
		t.Fatalf("mode = %q, want google", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > ignores an empty ambient Google credential when selecting the fallback provider
func TestTSOCAuthIgnoresEmptyAmbientGoogle(t *testing.T) {
	processEnv := map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": ""}
	ocEnvEqual(t, resolveEnv(harness.AuthMode("auto"), "", "", processEnv), map[string]string{})
	if got := resolveAuthenticationMode(harness.AuthMode("auto"), "", "", processEnv); got != AuthAnthropic {
		t.Fatalf("mode = %q, want anthropic", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > selects a valid Google credential when unrelated provider credentials are empty
func TestTSOCAuthSelectsGoogleWithEmptyOthers(t *testing.T) {
	processEnv := map[string]string{
		"GOOGLE_GENERATIVE_AI_API_KEY": "google-key", "OPENAI_API_KEY": "", "ANTHROPIC_API_KEY": "", "ANTHROPIC_AUTH_TOKEN": "",
		"XAI_API_KEY": "", "GITHUB_TOKEN": "", "GITHUB_COPILOT_TOKEN": "", "POE_API_KEY": "", "OPENCODE_API_KEY": "", "GITLAB_TOKEN": "",
	}
	ocEnvEqual(t, resolveEnv(harness.AuthMode("auto"), "", "", processEnv), map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": "google-key"})
	if got := resolveAuthenticationMode(harness.AuthMode("auto"), "", "", processEnv); got != AuthGoogle {
		t.Fatalf("mode = %q, want google", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > keeps explicit %s authentication authoritative over ambient Google credentials
func TestTSOCAuthExplicitAuthoritativeOverGoogle(t *testing.T) {
	processEnv := map[string]string{"ANTHROPIC_API_KEY": "anthropic-key", "OPENAI_API_KEY": "openai-key", "GOOGLE_GENERATIVE_AI_API_KEY": "google-key"}
	for _, c := range []struct {
		auth string
		want map[string]string
	}{
		{"anthropic", map[string]string{"ANTHROPIC_API_KEY": "anthropic-key"}},
		{"openai", map[string]string{"OPENAI_API_KEY": "openai-key"}},
	} {
		t.Run(c.auth, func(t *testing.T) {
			ocEnvEqual(t, resolveEnv(harness.AuthMode(c.auth), "", "", processEnv), c.want)
			if got := resolveAuthenticationMode(harness.AuthMode(c.auth), "", "", processEnv); string(got) != c.auth {
				t.Fatalf("mode = %q, want %q", got, c.auth)
			}
		})
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > uses only the selected provider credentials with direct auth
func TestTSOCAuthOnlySelectedProviderWithDirect(t *testing.T) {
	processEnv := map[string]string{"AI_GATEWAY_API_KEY": "gateway-key", "VERCEL_OIDC_TOKEN": "oidc-token", "GITHUB_TOKEN": "github-token", "OPENAI_API_KEY": "openai-key"}
	ocEnvEqual(t, resolveEnv(harness.AuthMode("direct"), "", "github-copilot", processEnv), map[string]string{"GITHUB_TOKEN": "github-token"})
	if got := resolveAuthenticationMode(harness.AuthMode("direct"), "", "github-copilot", processEnv); got != AuthGitHubCopilot {
		t.Fatalf("mode = %q, want github-copilot", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > resolves direct auth without a provider to the default provider
func TestTSOCAuthDirectWithoutProviderDefault(t *testing.T) {
	processEnv := map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token", "ANTHROPIC_API_KEY": "anthropic-key"}
	ocEnvEqual(t, resolveEnv(harness.AuthMode("direct"), "", "", processEnv), map[string]string{"ANTHROPIC_API_KEY": "anthropic-key"})
	if got := resolveAuthenticationMode(harness.AuthMode("direct"), "", "", processEnv); got != AuthAnthropic {
		t.Fatalf("mode = %q, want anthropic", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > preserves the Anthropic fallback for mixed direct-provider credentials
func TestTSOCAuthAnthropicFallbackForMixedCredentials(t *testing.T) {
	processEnv := map[string]string{"ANTHROPIC_API_KEY": "anthropic-key", "GOOGLE_GENERATIVE_AI_API_KEY": "google-key"}
	ocEnvEqual(t, resolveEnv(harness.AuthMode("auto"), "", "", processEnv), map[string]string{"ANTHROPIC_API_KEY": "anthropic-key"})
	if got := resolveAuthenticationMode(harness.AuthMode("auto"), "", "", processEnv); got != AuthAnthropic {
		t.Fatalf("mode = %q, want anthropic", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > normalizes OpenCode gateway base URLs to /v1
func TestTSOCAuthNormalizesGatewayBaseURL(t *testing.T) {
	for _, in := range []string{"https://ai-gateway.vercel.sh", "https://ai-gateway.vercel.sh/v1"} {
		if got := toGatewayBaseURL(in); got != "https://ai-gateway.vercel.sh/v1" {
			t.Errorf("toGatewayBaseURL(%q) = %q", in, got)
		}
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: OpenCode auth > supports string authentication modes
func TestTSOCAuthStringAuthenticationModes(t *testing.T) {
	ocEnvEqual(t, resolveEnv(harness.AuthMode("openai"), "", "openai", map[string]string{"OPENAI_API_KEY": "sk-openai", "OPENAI_BASE_URL": "https://compat.example/v1"}),
		map[string]string{"OPENAI_API_KEY": "sk-openai", "OPENAI_BASE_URL": "https://compat.example/v1"})
	ocEnvEqual(t, resolveEnv(harness.AuthMode("ai-gateway"), "", "", map[string]string{"AI_GATEWAY_API_KEY": "gw-mode"}),
		map[string]string{"AI_GATEWAY_API_KEY": "gw-mode", "AI_GATEWAY_BASE_URL": "https://ai-gateway.vercel.sh/v1"})
}

// ocResolve runs resolveOpenCodeAuthentication with a recording readSubscription.
func ocResolve(t *testing.T, auth harness.Authentication, provider string, processEnv map[string]string, sub *Subscription) (resolvedAuthentication, [][2]any) {
	t.Helper()
	var calls [][2]any
	got, err := resolveOpenCodeAuthentication(context.Background(), auth, "", provider, processEnv, func(_ context.Context, providerID string, env map[string]string) (*Subscription, error) {
		calls = append(calls, [2]any{providerID, env})
		return sub, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got, calls
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthentication > never reads native subscriptions for Gateway auth
func TestTSOCAuthNeverReadsSubscriptionsForGateway(t *testing.T) {
	got, calls := ocResolve(t, harness.AuthMode("ai-gateway"), "openai", map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"}, nil)
	if got.AuthenticationMode != AuthAIGateway || len(calls) != 0 {
		t.Fatalf("mode = %q, readSubscription calls = %d", got.AuthenticationMode, len(calls))
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthentication > prefers a provider API key before native subscriptions
func TestTSOCAuthPrefersAPIKeyBeforeSubscription(t *testing.T) {
	got, calls := ocResolve(t, harness.AuthMode("auto"), "xai", map[string]string{"XAI_API_KEY": "environment-key"}, nil)
	if got.AuthenticationMode != AuthXAI || !reflect.DeepEqual(got.Environment, map[string]string{"XAI_API_KEY": "environment-key"}) || got.Subscription != nil || len(calls) != 0 {
		t.Fatalf("got %+v, calls %d", got, len(calls))
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthentication > reads the native %s subscription with direct auth despite ambient Gateway credentials
func TestTSOCAuthReadsNativeSubscriptionWithDirect(t *testing.T) {
	for _, provider := range []string{"openai", "xai", "github-copilot", "poe", "opencode-go", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			processEnv := map[string]string{"AI_GATEWAY_API_KEY": "gateway-key", "VERCEL_OIDC_TOKEN": "oidc-token"}
			sub := &Subscription{ProviderID: SubscriptionProvider(provider), AccessToken: "subscription-token"}
			got, calls := ocResolve(t, harness.AuthMode("direct"), provider, processEnv, sub)
			if string(got.AuthenticationMode) != provider || !reflect.DeepEqual(got.Environment, map[string]string{"AI_SDK_OPENCODE_NATIVE_ACCESS_TOKEN": "subscription-token"}) || got.Subscription != sub {
				t.Fatalf("got %+v", got)
			}
			if len(calls) != 1 || calls[0][0] != provider || !reflect.DeepEqual(calls[0][1], processEnv) {
				t.Fatalf("readSubscription calls = %v, want exactly one with provider %q and the process env", calls, provider)
			}
		})
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthentication > prefers a provider API key before native subscriptions with direct auth
func TestTSOCAuthPrefersAPIKeyBeforeSubscriptionWithDirect(t *testing.T) {
	got, calls := ocResolve(t, harness.AuthMode("direct"), "xai", map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token", "XAI_API_KEY": "environment-key"}, nil)
	if got.AuthenticationMode != AuthXAI || !reflect.DeepEqual(got.Environment, map[string]string{"XAI_API_KEY": "environment-key"}) || len(calls) != 0 {
		t.Fatalf("got %+v, calls %d", got, len(calls))
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthentication > keeps resolving an ambient OIDC token to Gateway auth with auth %s
func TestTSOCAuthAmbientOIDCResolvesToGateway(t *testing.T) {
	for name, auth := range map[string]harness.Authentication{"undefined": {}, "auto": harness.AuthMode("auto")} {
		t.Run(name, func(t *testing.T) {
			got, calls := ocResolve(t, auth, "github-copilot", map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token"}, nil)
			want := map[string]string{"AI_GATEWAY_API_KEY": "oidc-token", "AI_GATEWAY_BASE_URL": "https://ai-gateway.vercel.sh/v1"}
			if got.AuthenticationMode != AuthAIGateway || !reflect.DeepEqual(got.Environment, want) || got.Subscription != nil || len(calls) != 0 {
				t.Fatalf("got %+v, calls %d", got, len(calls))
			}
		})
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthenticationMode > preserves selected-provider auth despite ambient Gateway credentials
func TestTSOCAuthModePreservesSelectedProvider(t *testing.T) {
	if got := resolveAuthenticationMode(harness.AuthMode("openai"), "", "openai", map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"}); got != AuthOpenAI {
		t.Fatalf("mode = %q, want openai", got)
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthenticationMode > resolves direct %s auth despite ambient Gateway credentials
func TestTSOCAuthModeDirectDespiteGateway(t *testing.T) {
	for _, provider := range []string{"xai", "github-copilot", "poe", "opencode-go", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			got := resolveAuthenticationMode(harness.AuthMode("direct"), "", provider, map[string]string{"AI_GATEWAY_API_KEY": "gateway-key", "VERCEL_OIDC_TOKEN": "oidc-token"})
			if string(got) != provider {
				t.Fatalf("mode = %q, want %q", got, provider)
			}
		})
	}
}

// TS: packages/harness-opencode/src/opencode-auth.test.ts :: resolveOpenCodeAuthenticationMode > resolves ambient Gateway credentials to Gateway auth
func TestTSOCAuthModeAmbientGateway(t *testing.T) {
	if got := resolveAuthenticationMode(harness.Authentication{}, "", "", map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token"}); got != AuthAIGateway {
		t.Fatalf("mode = %q, want ai-gateway", got)
	}
}

func ocTransform(host string, path *harness.StringMatcher, method []string, key, value string, transformKey, transformValue string) harness.RequestTransformation {
	return harness.RequestTransformation{
		Match:     harness.RequestTransformationMatch{Host: host, Path: path, Method: method, Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: key}, Value: &harness.StringMatcher{Exact: value}}}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{transformKey: transformValue}},
	}
}

func TestTSOCAuthRequestTransformations(t *testing.T) {
	const directAccess = "/api/v4/ai/third_party_agents/direct_access"
	// TS: packages/harness-opencode/src/opencode-auth.test.ts :: createOpenCodeRequestTransformations > restricts GitLab credentials to the POST chat exchange for $instanceUrl
	t.Run("gitlab restricted to POST chat exchange", func(t *testing.T) {
		for _, c := range []struct{ instanceURL, host, path string }{
			{"", "gitlab.com", directAccess},
			{"https://gitlab.example", "gitlab.example", directAccess},
			{"https://gitlab.example/gitlab", "gitlab.example", "/gitlab" + directAccess},
			{"https://gitlab.example/", "gitlab.example", "/" + directAccess},
			{"https://gitlab.example/gitlab/", "gitlab.example", "/gitlab/" + directAccess},
		} {
			env := map[string]string{"GITLAB_TOKEN": "gitlab-secret"}
			if c.instanceURL != "" {
				env["GITLAB_INSTANCE_URL"] = c.instanceURL
			}
			got, err := createOpenCodeRequestTransformations(createRequestTransformationsInput{Env: env, SandboxEnv: map[string]string{"GITLAB_TOKEN": "sandbox-gitlab-placeholder"}, Auth: AuthGitLab})
			if err != nil {
				t.Fatal(err)
			}
			want := []harness.RequestTransformation{ocTransform(c.host, &harness.StringMatcher{Exact: c.path}, []string{"POST"}, "Authorization", "Bearer sandbox-gitlab-placeholder", "Authorization", "Bearer gitlab-secret")}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("instanceUrl %q:\n got %+v\nwant %+v", c.instanceURL, got, want)
			}
		}
	})
	// TS: packages/harness-opencode/src/opencode-auth.test.ts :: createOpenCodeRequestTransformations > uses the resolved OpenAI route
	t.Run("uses the resolved OpenAI route", func(t *testing.T) {
		got, err := createOpenCodeRequestTransformations(createRequestTransformationsInput{
			Env:        map[string]string{"OPENAI_API_KEY": "openai-secret", "OPENAI_BASE_URL": "https://openai.example/v1", "AI_GATEWAY_API_KEY": "unselected-gateway-secret", "AI_GATEWAY_BASE_URL": "https://unselected-gateway.example/v1"},
			SandboxEnv: map[string]string{"OPENAI_API_KEY": "sandbox-openai-secret"}, Auth: AuthOpenAI})
		if err != nil {
			t.Fatal(err)
		}
		want := []harness.RequestTransformation{ocTransform("openai.example", &harness.StringMatcher{StartsWith: "/v1"}, nil, "Authorization", "Bearer sandbox-openai-secret", "Authorization", "Bearer openai-secret")}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})
	// TS: packages/harness-opencode/src/opencode-auth.test.ts :: createOpenCodeRequestTransformations > matches both supported Gateway credential headers
	t.Run("matches both supported Gateway credential headers", func(t *testing.T) {
		got, err := createOpenCodeRequestTransformations(createRequestTransformationsInput{
			Env:        map[string]string{"OPENAI_API_KEY": "unselected-openai-secret", "OPENAI_BASE_URL": "https://unselected-openai.example/v1", "AI_GATEWAY_API_KEY": "gateway-secret", "AI_GATEWAY_BASE_URL": "https://gateway.example/v1"},
			SandboxEnv: map[string]string{"AI_GATEWAY_API_KEY": "sandbox-gateway-secret"}, Auth: AuthAIGateway})
		if err != nil {
			t.Fatal(err)
		}
		path := &harness.StringMatcher{StartsWith: "/v1"}
		want := []harness.RequestTransformation{
			ocTransform("gateway.example", path, nil, "x-api-key", "sandbox-gateway-secret", "Authorization", "Bearer gateway-secret"),
			ocTransform("gateway.example", path, nil, "Authorization", "Bearer sandbox-gateway-secret", "Authorization", "Bearer gateway-secret"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})
	// TS: packages/harness-opencode/src/opencode-auth.test.ts :: createOpenCodeRequestTransformations > injects both supported Anthropic credential headers
	t.Run("injects both supported Anthropic credential headers", func(t *testing.T) {
		got, err := createOpenCodeRequestTransformations(createRequestTransformationsInput{
			Env:        map[string]string{"ANTHROPIC_API_KEY": "api-secret", "ANTHROPIC_AUTH_TOKEN": "token-secret"},
			SandboxEnv: map[string]string{"ANTHROPIC_API_KEY": "sandbox-api-secret", "ANTHROPIC_AUTH_TOKEN": "sandbox-token-secret"}, Auth: AuthAnthropic})
		if err != nil {
			t.Fatal(err)
		}
		want := []harness.RequestTransformation{
			ocTransform("api.anthropic.com", nil, nil, "x-api-key", "sandbox-api-secret", "x-api-key", "api-secret"),
			ocTransform("api.anthropic.com", nil, nil, "Authorization", "Bearer sandbox-token-secret", "Authorization", "Bearer token-secret"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})
	// TS: packages/harness-opencode/src/opencode-auth.test.ts :: createOpenCodeRequestTransformations > brokers the Google API key header
	t.Run("brokers the Google API key header", func(t *testing.T) {
		env := map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": "google-secret"}
		sandboxEnv, err := harnessutil.ResolveSandboxCredentialEnvironment(context.Background(), harnessutil.CredentialForwardingOptions{
			Environment: env, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding: func(context.Context, harness.CredentialForwardingOptions) (string, error) {
				return "sandbox-google-secret", nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sandboxEnv, map[string]string{"GOOGLE_GENERATIVE_AI_API_KEY": "sandbox-google-secret"}) {
			t.Fatalf("sandbox env = %v", sandboxEnv)
		}
		got, err := createOpenCodeRequestTransformations(createRequestTransformationsInput{Env: env, SandboxEnv: sandboxEnv, Auth: AuthGoogle})
		if err != nil {
			t.Fatal(err)
		}
		want := []harness.RequestTransformation{ocTransform("generativelanguage.googleapis.com", nil, nil, "x-goog-api-key", "sandbox-google-secret", "x-goog-api-key", "google-secret")}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})
}
