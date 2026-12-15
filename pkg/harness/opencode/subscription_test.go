package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Ports TS opencode-subscription.test.ts `readOpenCodeSubscription` /
// `it.each` case: every provider round-trips through OPENCODE_AUTH_CONTENT.
// toMatchObject {providerId, accessToken} is asserted per provider subtest.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: readOpenCodeSubscription > reads $providerId from OPENCODE_AUTH_CONTENT
func TestReadOpenCodeSubscriptionFromAuthContent(t *testing.T) {
	future := time.Now().Add(time.Hour).UnixMilli()
	cases := []struct {
		providerID  string
		record      map[string]any
		accessToken string
	}{
		{"xai", map[string]any{"type": "oauth", "access": "xai-access", "refresh": "xai-refresh", "expires": float64(future)}, "xai-access"},
		{"github-copilot", map[string]any{"type": "oauth", "access": "github-token", "refresh": "github-token", "expires": float64(0)}, "github-token"},
		{"poe", map[string]any{"type": "oauth", "access": "poe-key", "refresh": "poe-key", "expires": float64(future)}, "poe-key"},
		{"opencode-go", map[string]any{"type": "api", "key": "go-key"}, "go-key"},
		{"gitlab", map[string]any{"type": "oauth", "access": "gitlab-access", "refresh": "gitlab-refresh", "expires": float64(future)}, "gitlab-access"},
	}
	for _, tc := range cases {
		t.Run(tc.providerID, func(t *testing.T) {
			content, err := json.Marshal(map[string]any{tc.providerID: tc.record})
			if err != nil {
				t.Fatal(err)
			}
			sub, err := readOpenCodeSubscription(context.Background(), tc.providerID, map[string]string{"OPENCODE_AUTH_CONTENT": string(content)})
			if err != nil {
				t.Fatal(err)
			}
			if sub == nil || string(sub.ProviderID) != tc.providerID || sub.AccessToken != tc.accessToken {
				t.Fatalf("readOpenCodeSubscription(%s) = %+v, want providerId=%s accessToken=%s", tc.providerID, sub, tc.providerID, tc.accessToken)
			}
		})
	}
}

// Ports TS `refreshes an expiring OpenAI record in the XDG auth store`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: readOpenCodeSubscription > refreshes an expiring OpenAI record in the XDG auth store
func TestReadOpenCodeSubscriptionRefreshesExpiringOpenAIRecord(t *testing.T) {
	homeDirectory := t.TempDir()
	authDirectory := filepath.Join(homeDirectory, ".local", "share", "opencode")
	if err := os.MkdirAll(authDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(authDirectory, "auth.json")
	initial, _ := json.Marshal(map[string]any{
		"openai": map[string]any{
			"type": "oauth", "access": "old-access", "refresh": "old-refresh",
			"expires": float64(time.Now().Add(60 * time.Second).UnixMilli()), "accountId": "account-1",
		},
	})
	if err := os.WriteFile(authPath, initial, 0o600); err != nil {
		t.Fatal(err)
	}

	var capturedBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBody = string(b)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`))
	}))
	defer server.Close()

	// resolveRefreshSettings hardcodes the OpenAI token URL; instead of
	// overriding it, verify the refresh actually happens end-to-end by
	// pointing HTTPClient's transport at the fake server via a redirecting
	// RoundTripper (there's no injectable tokenURL in this port, matching
	// TS's own resolveRefreshSettings, which also hardcodes it).
	var requestedURL string
	client := &http.Client{Transport: urlRecorder{inner: redirectTransport{to: server.URL}, url: &requestedURL}}

	sub, err := readOpenCodeSubscriptionWithOptions(context.Background(), "openai", map[string]string{}, subscriptionReadOptions{
		HomeDirectory: homeDirectory, HTTPClient: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.ProviderID != SubscriptionOpenAI || sub.AccessToken != "new-access" || sub.AccountID != "account-1" || sub.EnterpriseURL != "" {
		t.Fatalf("readOpenCodeSubscription = %+v, want {openai new-access account-1} and no enterprise URL", sub)
	}
	if requestedURL != "https://auth.openai.com/oauth/token" {
		t.Fatalf("refresh request URL = %q, want https://auth.openai.com/oauth/token", requestedURL)
	}
	if !strings.Contains(capturedBody, "refresh_token=old-refresh") {
		t.Fatalf("refresh request body = %q, want it to contain refresh_token=old-refresh", capturedBody)
	}
	persisted, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(persisted), "new-refresh") {
		t.Fatalf("persisted auth.json = %s, want it to contain the rotated refresh token", persisted)
	}
}

// urlRecorder records the original request URL before delegating.
type urlRecorder struct {
	inner http.RoundTripper
	url   *string
}

func (u urlRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	*u.url = req.URL.String()
	return u.inner.RoundTrip(req)
}

// fetchFake is a fetch stub: it records the request and answers with body.
type fetchFake struct {
	body    string
	req     *http.Request
	reqBody string
	calls   int
}

func (f *fetchFake) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	f.req = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		f.reqBody = string(b)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(f.body)), Request: req}, nil
}

// redirectTransport sends every request to `to` regardless of its original
// URL, letting a test intercept a hardcoded upstream URL.
type redirectTransport struct{ to string }

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	target, err := clone.URL.Parse(rt.to)
	if err != nil {
		return nil, err
	}
	clone.URL = target
	clone.Host = target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// Ports TS `reads the GitLab plugin auth store on Windows`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: readOpenCodeSubscription > reads the GitLab plugin auth store on Windows
func TestReadOpenCodeSubscriptionReadsWindowsAuthStore(t *testing.T) {
	homeDirectory := t.TempDir()
	authDirectory := filepath.Join(homeDirectory, ".opencode")
	if err := os.MkdirAll(authDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(map[string]any{
		"gitlab": map[string]any{
			"type": "oauth", "access": "gitlab-access", "refresh": "gitlab-refresh",
			"expires": float64(time.Now().Add(time.Hour).UnixMilli()), "enterpriseUrl": "https://gitlab.example.com",
		},
	})
	if err := os.WriteFile(filepath.Join(authDirectory, "auth.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}

	sub, err := readOpenCodeSubscriptionWithOptions(context.Background(), "gitlab", map[string]string{}, subscriptionReadOptions{
		HomeDirectory: homeDirectory, GOOS: "windows",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.ProviderID != SubscriptionGitLab || sub.AccessToken != "gitlab-access" || sub.EnterpriseURL != "https://gitlab.example.com" || sub.AccountID != "" {
		t.Fatalf("readOpenCodeSubscription = %+v, want {gitlab gitlab-access enterpriseUrl=https://gitlab.example.com}", sub)
	}
}

// Ports TS `reads the OpenCode data directory auth store on Windows`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: readOpenCodeSubscription > reads the OpenCode data directory auth store on Windows
func TestReadOpenCodeSubscriptionReadsWindowsDataDirectoryStore(t *testing.T) {
	homeDirectory := t.TempDir()
	authDirectory := filepath.Join(homeDirectory, ".local", "share", "opencode")
	if err := os.MkdirAll(authDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(authDirectory, "auth.json"), []byte(`{"xai":{"type":"api","key":"xai-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sub, err := readOpenCodeSubscriptionWithOptions(context.Background(), "xai", map[string]string{}, subscriptionReadOptions{HomeDirectory: homeDirectory, GOOS: "windows"})
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.ProviderID != SubscriptionXAI || sub.AccessToken != "xai-key" || sub.AccountID != "" || sub.EnterpriseURL != "" {
		t.Fatalf("readOpenCodeSubscription = %+v, want {xai xai-key}", sub)
	}
}

// Ports TS `falls back to the GitLab plugin auth store on Windows for
// providers missing from the data directory`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: readOpenCodeSubscription > falls back to the GitLab plugin auth store on Windows for providers missing from the data directory
func TestReadOpenCodeSubscriptionFallsBackToWindowsPluginStore(t *testing.T) {
	homeDirectory := t.TempDir()
	dataDirectory := filepath.Join(homeDirectory, ".local", "share", "opencode")
	pluginDirectory := filepath.Join(homeDirectory, ".opencode")
	for _, dir := range []string{dataDirectory, pluginDirectory} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dataDirectory, "auth.json"), []byte(`{"xai":{"type":"api","key":"xai-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDirectory, "auth.json"), []byte(`{"gitlab":{"type":"api","key":"gitlab-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sub, err := readOpenCodeSubscriptionWithOptions(context.Background(), "gitlab", map[string]string{}, subscriptionReadOptions{HomeDirectory: homeDirectory, GOOS: "windows"})
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.ProviderID != SubscriptionGitLab || sub.AccessToken != "gitlab-key" || sub.AccountID != "" || sub.EnterpriseURL != "" {
		t.Fatalf("readOpenCodeSubscription = %+v, want {gitlab gitlab-key}", sub)
	}
}

// Ports TS `requests an AI access token from GitLab on the host`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode GitLab direct access > requests an AI access token from GitLab on the host
func TestRequestOpenCodeGitLabDirectAccess(t *testing.T) {
	fetch := &fetchFake{body: `{"token":"direct-access-token","headers":{"x-gitlab-token":"routing-token"}}`}
	client := &http.Client{Transport: fetch}
	got, err := requestOpenCodeGitLabDirectAccess(context.Background(), client, "oauth-access-token", "https://gitlab.example.com/", "https://gateway.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, &GitLabDirectAccess{AccessToken: "direct-access-token", Headers: map[string]string{"x-gitlab-token": "routing-token"}, AIGatewayURL: "https://gateway.example.com"}) {
		t.Fatalf("requestOpenCodeGitLabDirectAccess = %+v", got)
	}
	if fetch.calls != 1 || fetch.req.Method != http.MethodPost || fetch.req.URL.String() != "https://gitlab.example.com/api/v4/ai/third_party_agents/direct_access" {
		t.Fatalf("request = %d calls, %s %s", fetch.calls, fetch.req.Method, fetch.req.URL)
	}
	if !reflect.DeepEqual(fetch.req.Header, http.Header{"Authorization": {"Bearer oauth-access-token"}, "Content-Type": {"application/json"}}) {
		t.Fatalf("headers = %v, want exactly Authorization and Content-Type", fetch.req.Header)
	}
	if fetch.reqBody != `{"feature_flags":{"DuoAgentPlatformNext":true}}` {
		t.Fatalf("body = %q", fetch.reqBody)
	}
}

// Ports TS `rejects invalid direct access credentials without exposing them`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode GitLab direct access > rejects invalid direct access credentials without exposing them
func TestRequestOpenCodeGitLabDirectAccessRejectsInvalidCredentials(t *testing.T) {
	client := &http.Client{Transport: &fetchFake{body: `{"token":"sensitive-token"}`}}
	_, err := requestOpenCodeGitLabDirectAccess(context.Background(), client, "sensitive-oauth-token", "", "")
	if err == nil || !strings.Contains(err.Error(), "OpenCode GitLab direct access returned invalid credentials.") {
		t.Fatalf("err = %v, want invalid-credentials error", err)
	}
	if strings.Contains(err.Error(), "sensitive-oauth-token") || strings.Contains(err.Error(), "sensitive-token") {
		t.Fatalf("err leaked a credential: %v", err)
	}
}

// Ports TS `brokers the AI access token and response headers for both proxy APIs`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode GitLab direct access > brokers the AI access token and response headers for both proxy APIs
func TestCreateOpenCodeGitLabSubscriptionRequestTransformations(t *testing.T) {
	transforms, err := createOpenCodeGitLabSubscriptionRequestTransformations(&GitLabDirectAccess{
		AccessToken: "host-direct-access-token",
		Headers: map[string]string{
			"x-gitlab-token": "routing-token",
			"x-api-key":      "must-not-be-forwarded",
			"Authorization":  "must-not-be-forwarded",
		},
		AIGatewayURL: "https://cloud.gitlab.test",
	}, "sandbox-access-token")
	if err != nil {
		t.Fatal(err)
	}
	rule := func(startsWith string) harness.RequestTransformation {
		return harness.RequestTransformation{
			Match: harness.RequestTransformationMatch{
				Host: "cloud.gitlab.test", Path: &harness.StringMatcher{StartsWith: startsWith},
				Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer sandbox-access-token"}}},
			},
			Transform: harness.RequestTransformationTransform{Headers: map[string]string{"x-gitlab-token": "routing-token", "Authorization": "Bearer host-direct-access-token"}},
		}
	}
	want := []harness.RequestTransformation{rule("/ai/v1/proxy/anthropic"), rule("/ai/v1/proxy/openai/v1")}
	if !reflect.DeepEqual(transforms, want) {
		t.Fatalf("transformations = %+v, want %+v", transforms, want)
	}
}

// Ports TS `configures native providers for each GitLab chat API`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode GitLab direct access > configures native providers for each GitLab chat API
func TestCreateOpenCodeGitLabSubscriptionConfig(t *testing.T) {
	config := createOpenCodeGitLabSubscriptionConfig(
		map[string]any{"provider": map[string]any{"custom": map[string]any{"options": map[string]any{"apiKey": "custom"}}}},
		"sandbox-access-token", "https://cloud.gitlab.test", nil,
	)
	providers, ok := config["provider"].(map[string]any)
	if !ok {
		t.Fatalf("config[provider] = %v", config["provider"])
	}
	if !reflect.DeepEqual(providers["custom"], map[string]any{"options": map[string]any{"apiKey": "custom"}}) {
		t.Fatalf("providers[custom] = %v, want the original entry preserved", providers["custom"])
	}
	anthropic, ok := providers[GitLabAnthropicProviderID].(map[string]any)
	if !ok || anthropic["npm"] != "@ai-sdk/anthropic" || anthropic["api"] != "https://cloud.gitlab.test/ai/v1/proxy/anthropic/v1" {
		t.Fatalf("providers[%s] = %v", GitLabAnthropicProviderID, anthropic)
	}
	models := anthropic["models"].(map[string]any)
	if m, ok := models["duo-chat-sonnet-4-5"].(map[string]any); !ok || m["id"] != "claude-sonnet-4-5-20250929" {
		t.Fatalf("anthropic models[duo-chat-sonnet-4-5] = %v", models["duo-chat-sonnet-4-5"])
	}
	openAIChat := providers[GitLabOpenAIChatProviderID].(map[string]any)
	if openAIChat["npm"] != "@ai-sdk/openai-compatible" {
		t.Fatalf("openAIChat.npm = %v", openAIChat["npm"])
	}
	chatModels := openAIChat["models"].(map[string]any)
	if m, ok := chatModels["duo-chat-gpt-5-4"].(map[string]any); !ok || m["id"] != "gpt-5.4-2026-03-05" {
		t.Fatalf("chat models[duo-chat-gpt-5-4] = %v", chatModels["duo-chat-gpt-5-4"])
	}
	openAIResponses := providers[GitLabOpenAIResponsesProviderID].(map[string]any)
	if openAIResponses["npm"] != "@ai-sdk/openai" {
		t.Fatalf("openAIResponses.npm = %v", openAIResponses["npm"])
	}
	responsesModels := openAIResponses["models"].(map[string]any)
	if m, ok := responsesModels["duo-chat-gpt-5-6-sol"].(map[string]any); !ok || m["id"] != "gpt-5.6-sol" {
		t.Fatalf("responses models[duo-chat-gpt-5-6-sol] = %v", responsesModels["duo-chat-gpt-5-6-sol"])
	}
}

// Ports TS `maps GitLab chat models and rejects workflow models`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode GitLab direct access > maps GitLab chat models and rejects workflow models
func TestResolveOpenCodeGitLabSubscriptionModel(t *testing.T) {
	got, err := resolveOpenCodeGitLabSubscriptionModel("gitlab/duo-chat-sonnet-4-5", "gitlab")
	if err != nil || got != "ai-sdk-gitlab-anthropic/duo-chat-sonnet-4-5" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	got, err = resolveOpenCodeGitLabSubscriptionModel("duo-chat-gpt-5-4", "gitlab")
	if err != nil || got != "ai-sdk-gitlab-openai-chat/duo-chat-gpt-5-4" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	_, err = resolveOpenCodeGitLabSubscriptionModel("gitlab/duo-workflow", "gitlab")
	if err == nil || !strings.Contains(err.Error(), "because it authenticates over WebSocket") {
		t.Fatalf("err = %v, want a WebSocket-authentication rejection", err)
	}
	// Exact TS error texts.
	const wantWorkflow = "Harness 'opencode' cannot broker native GitLab subscription credentials for workflow model 'duo-workflow' because it authenticates over WebSocket. Use a sandbox without credential brokering to use the credential-forwarding fallback."
	if err.Error() != wantWorkflow {
		t.Fatalf("workflow err = %q, want %q", err.Error(), wantWorkflow)
	}
	_, err = resolveOpenCodeGitLabSubscriptionModel("gitlab/nope", "gitlab")
	if err == nil || err.Error() != "Harness 'opencode' cannot broker native GitLab subscription credentials for unknown model 'nope'." {
		t.Fatalf("unknown model err = %v", err)
	}
	_, err = resolveOpenCodeGitLabSubscriptionModel("", "gitlab")
	if err == nil || err.Error() != "Harness 'opencode' requires an explicit GitLab model when native GitLab subscription credentials are brokered." {
		t.Fatalf("missing model err = %v", err)
	}
}

// Ports TS `creates a sanitized non-expiring OAuth record`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode sandbox authentication > creates a sanitized non-expiring OAuth record
func TestCreateOpenCodeSubscriptionAuthContent(t *testing.T) {
	content, err := createOpenCodeSubscriptionAuthContent(&Subscription{
		ProviderID: SubscriptionOpenAI, AccessToken: "host-access", AccountID: "account-1",
	}, "sandbox-access")
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"openai": map[string]any{
		"type": "oauth", "access": "sandbox-access", "refresh": "host-managed",
		"expires": float64(numberMaxSafeInteger), "accountId": "account-1",
	}}
	if !reflect.DeepEqual(parsed, want) {
		t.Fatalf("parsed = %v, want %v", parsed, want)
	}
	if strings.Contains(content, "host-access") {
		t.Fatalf("content leaked the host access token: %s", content)
	}
}

// Ports TS `brokers the sandbox token at the subscription request route`.
// TS: packages/harness-opencode/src/opencode-subscription.test.ts :: OpenCode sandbox authentication > brokers the sandbox token at the subscription request route
func TestCreateOpenCodeSubscriptionRequestTransformations(t *testing.T) {
	transforms, err := createOpenCodeSubscriptionRequestTransformations(&Subscription{
		ProviderID: SubscriptionOpenAI, AccessToken: "host-access", AccountID: "account-1",
	}, "sandbox-access")
	if err != nil {
		t.Fatal(err)
	}
	want := []harness.RequestTransformation{{
		Match: harness.RequestTransformationMatch{
			Host: "chatgpt.com", Path: &harness.StringMatcher{StartsWith: "/backend-api/codex"},
			Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer sandbox-access"}}},
		},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"Authorization": "Bearer host-access", "ChatGPT-Account-Id": "account-1"}},
	}}
	if !reflect.DeepEqual(transforms, want) {
		t.Fatalf("transformations = %+v, want %+v", transforms, want)
	}
}

// hasOpenCodeCredential and resolveOpenCodeAuthentication's fallback-to-
// subscription orchestration (TS `resolveOpenCodeAuthentication`).
func TestResolveOpenCodeAuthenticationFallsBackToSubscription(t *testing.T) {
	calls := 0
	readSub := func(_ context.Context, providerID string, _ map[string]string) (*Subscription, error) {
		calls++
		if providerID != string(AuthAnthropic) {
			t.Fatalf("readSub called with providerId=%q, want %q", providerID, AuthAnthropic)
		}
		return &Subscription{ProviderID: SubscriptionProvider(providerID), AccessToken: "native-token"}, nil
	}

	resolved, err := resolveOpenCodeAuthentication(context.Background(), AuthenticationMode{}, "", "", map[string]string{}, readSub)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("readSub called %d times, want 1", calls)
	}
	if resolved.Subscription == nil || resolved.Subscription.AccessToken != "native-token" {
		t.Fatalf("resolved.Subscription = %+v", resolved.Subscription)
	}
	if resolved.Environment[SubscriptionAccessTokenEnvironmentVariable] != "native-token" {
		t.Fatalf("resolved.Environment[%s] = %q", SubscriptionAccessTokenEnvironmentVariable, resolved.Environment[SubscriptionAccessTokenEnvironmentVariable])
	}

	// A direct credential already present in the environment short-circuits
	// the subscription lookup entirely.
	calls = 0
	resolved, err = resolveOpenCodeAuthentication(context.Background(), AuthenticationMode{}, "", "", map[string]string{"ANTHROPIC_API_KEY": "real-key"}, readSub)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("readSub called %d times, want 0 (a direct credential was already available)", calls)
	}
	if resolved.Subscription != nil {
		t.Fatalf("resolved.Subscription = %+v, want nil", resolved.Subscription)
	}
}

func TestHasOpenCodeCredential(t *testing.T) {
	if hasOpenCodeCredential(map[string]string{}, AuthAIGateway) {
		t.Fatal("empty environment must not report an AI Gateway credential")
	}
	if !hasOpenCodeCredential(map[string]string{"AI_GATEWAY_API_KEY": "k"}, AuthAIGateway) {
		t.Fatal("AI_GATEWAY_API_KEY must report an AI Gateway credential")
	}
	if !hasOpenCodeCredential(map[string]string{"ANTHROPIC_API_KEY": "k"}, AuthAnthropic) {
		t.Fatal("*_API_KEY must report a credential")
	}
	if !hasOpenCodeCredential(map[string]string{"ANTHROPIC_AUTH_TOKEN": "k"}, AuthAnthropic) {
		t.Fatal("ANTHROPIC_AUTH_TOKEN must report a credential")
	}
	if hasOpenCodeCredential(map[string]string{"SOME_OTHER_VAR": "k"}, AuthAnthropic) {
		t.Fatal("an unrelated env var must not report a credential")
	}
}

// A vendor response larger than the read cap is truncated, so it fails as
// invalid JSON instead of being buffered whole.
func TestRequestOpenCodeGitLabDirectAccessBoundsResponseRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"pad":"` + strings.Repeat("a", 2<<20) + `","token":"t","headers":{}}`))
	}))
	defer server.Close()

	_, err := requestOpenCodeGitLabDirectAccess(context.Background(), server.Client(), "tok", server.URL, "")
	if err == nil || !strings.Contains(err.Error(), "returned invalid JSON") {
		t.Fatalf("err = %v, want invalid JSON from truncated read", err)
	}
}

func TestResolveOpenCodeGitLabModelObjectPrototypeMembers(t *testing.T) {
	for _, id := range []string{"constructor", "toString", "__proto__", "hasOwnProperty"} {
		got, err := resolveOpenCodeGitLabSubscriptionModel("gitlab/"+id, "gitlab")
		if err != nil || got != "undefined/"+id {
			t.Fatalf("%s: got %q, %v", id, got, err)
		}
	}
}
