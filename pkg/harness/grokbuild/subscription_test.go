package grokbuild

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

const testScope = "https://auth.x.ai::b1a00492-073a-47ea-816f-4c329264a828"

type rewriteHostTransport struct{ target *url.URL }

func (rt *rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = rt.target.Scheme
	clone.URL.Host = rt.target.Host
	clone.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func rewriteHostClient(t *testing.T, serverURL string) *http.Client {
	t.Helper()
	target, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &rewriteHostTransport{target: target}}
}

// Mirrors "does not read a subscription when Gateway auth is selected".
// TS: packages/harness-grok-build/src/grok-build-subscription.test.ts :: resolveGrokBuildSubscriptionEnvironment > does not read a subscription when Gateway auth is selected
func TestResolveSubscriptionEnvironment_Gateway(t *testing.T) {
	got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{
		Auth: harness.AuthMode(harness.AuthModeAIGateway), Env: map[string]string{"AI_GATEWAY_API_KEY": "gateway"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"AI_GATEWAY_API_KEY": "gateway"}) {
		t.Errorf("got %v", got)
	}
}

// Mirrors "prefers an environment API key".
// TS: packages/harness-grok-build/src/grok-build-subscription.test.ts :: resolveGrokBuildSubscriptionEnvironment > prefers an environment API key
func TestResolveSubscriptionEnvironment_PrefersDirectCredential(t *testing.T) {
	got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{
		Auth: harness.AuthMode(harness.AuthModeDirect), Env: map[string]string{"XAI_API_KEY": "environment-key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"XAI_API_KEY": "environment-key"}) {
		t.Errorf("got %v", got)
	}
}

// Mirrors "reads a fresh scope-keyed OAuth record".
// TS: packages/harness-grok-build/src/grok-build-subscription.test.ts :: readGrokBuildSubscription > reads a fresh scope-keyed OAuth record
func TestReadSubscription_FreshRecord(t *testing.T) {
	grokHome := t.TempDir()
	record := map[string]any{
		testScope: map[string]any{
			"key":           "access-token",
			"refresh_token": "refresh-token",
			"expires_at":    float64(time.Now().Add(time.Hour).UnixMilli()),
			"auth_mode":     "personal",
		},
	}
	data, _ := json.Marshal(record)
	if err := os.WriteFile(filepath.Join(grokHome, "auth.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"GROK_HOME": grokHome}})
	if err != nil {
		t.Fatal(err)
	}
	if got["XAI_API_KEY"] != "access-token" || got["GROK_CLI_CHAT_PROXY_BASE_URL"] != "https://cli-chat-proxy.grok.com/v1" {
		t.Errorf("got %v", got)
	}
}

// Mirrors "discovers, refreshes, and persists an expiring record".
// TS: packages/harness-grok-build/src/grok-build-subscription.test.ts :: readGrokBuildSubscription > discovers, refreshes, and persists an expiring record
func TestReadSubscription_RefreshesExpiring(t *testing.T) {
	grokHome := t.TempDir()
	authPath := filepath.Join(grokHome, "auth.json")
	record := map[string]any{
		testScope: map[string]any{
			"key":           "old-access",
			"refresh_token": "old-refresh",
			"expires_at":    float64(time.Now().Add(60 * time.Second).UnixMilli()),
			"email":         "person@example.com",
		},
	}
	data, _ := json.Marshal(record)
	if err := os.WriteFile(authPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = w.Write([]byte(`{"token_endpoint":"https://auth.x.ai/oauth2/token"}`))
		case "/oauth2/token":
			_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()

	_, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
		Env: map[string]string{"GROK_HOME": grokHome}, HTTPClient: rewriteHostClient(t, server.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]map[string]any
	if err := json.Unmarshal(persisted, &out); err != nil {
		t.Fatal(err)
	}
	rec := out[testScope]
	if rec["key"] != "new-access" || rec["refresh_token"] != "new-refresh" || rec["email"] != "person@example.com" {
		t.Errorf("persisted record = %v", rec)
	}
	if !strings.Contains(string(persisted), "new-refresh") {
		t.Errorf("persisted file missing new-refresh: %s", persisted)
	}
}

// TS rewrites auth.json with JSON.stringify(spread records): scope and field
// order are preserved, so the next read selects the same scope.
func TestReadSubscription_RefreshPreservesKeyOrder(t *testing.T) {
	grokHome := t.TempDir()
	authPath := filepath.Join(grokHome, "auth.json")
	exp := time.Now().Add(60 * time.Second).UnixMilli()
	other := "https://other.example::not-xai"
	text := fmt.Sprintf(`{"z-first":{"b":1,"a":2},%q:{"key":"k","refresh_token":"r","expires_at":%d,"zeta":true,"email":"<a&b>"},%q:{"x":1}}`, testScope, exp, other)
	if err := os.WriteFile(authPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/openid-configuration" {
			_, _ = w.Write([]byte(`{"token_endpoint":"https://auth.x.ai/oauth2/token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`))
	}))
	defer server.Close()
	if _, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
		Env: map[string]string{"GROK_HOME": grokHome}, HTTPClient: rewriteHostClient(t, server.URL),
	}); err != nil {
		t.Fatal(err)
	}
	persisted, _ := os.ReadFile(authPath)
	s := string(persisted)
	idx := func(sub string) int { return strings.Index(s, sub) }
	if idx(`"z-first"`) >= idx(`"`+testScope+`"`) || idx(`"`+testScope+`"`) >= idx(`"`+other+`"`) {
		t.Errorf("scope order not preserved:\n%s", s)
	}
	if idx(`"b": 1`) >= idx(`"a": 2`) || idx(`"key"`) >= idx(`"refresh_token"`) || idx(`"refresh_token"`) >= idx(`"expires_at"`) || idx(`"expires_at"`) >= idx(`"zeta"`) {
		t.Errorf("field order not preserved:\n%s", s)
	}
	if !strings.Contains(s, `"email": "<a&b>"`) || !strings.Contains(s, "new-access") || !strings.HasSuffix(s, "}\n") {
		t.Errorf("unexpected file:\n%s", s)
	}
}

// TS `env.XAI_API_KEY != null`: a set-but-empty key is a direct credential,
// so the native subscription is not consulted.
func TestResolveSubscriptionEnvironment_EmptyKeyIsDirect(t *testing.T) {
	env := map[string]string{"XAI_API_KEY": "", "GROK_HOME": t.TempDir()}
	got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{Env: env})
	if err != nil || len(got) != len(env) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestCredentialBrokering_NullishSemantics(t *testing.T) {
	trs, err := CredentialBrokeringErr(map[string]string{"XAI_API_KEY": "host", "GROK_CLI_CHAT_PROXY_BASE_URL": ""}, map[string]string{"XAI_API_KEY": "sbx"}, nil)
	if err != nil || len(trs) != 1 {
		t.Fatalf("%v %v", trs, err)
	}
	if trs[0].Transform.Headers["X-XAI-Token-Auth"] != "xai-grok-cli" {
		t.Fatalf("set-but-empty proxy URL must still add the token header: %+v", trs[0].Transform.Headers)
	}
}

// TS re-serializes the whole parsed file (JSON.stringify(authRecords, null, 2)),
// so escapes, number spellings and integer-like key order normalize.
func TestReadSubscription_RefreshReserializesLikeJSONStringify(t *testing.T) {
	grokHome := t.TempDir()
	authPath := filepath.Join(grokHome, "auth.json")
	exp := time.Now().Add(60 * time.Second).UnixMilli()
	text := fmt.Sprintf(`{"other":{"e":"<a&b>","n":1.0,"big":1e2},%q:{"key":"k","refresh_token":"r","expires_at":%d,"note":"<","b":1,"2":true}}`, testScope, exp)
	if err := os.WriteFile(authPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/openid-configuration" {
			_, _ = w.Write([]byte(`{"token_endpoint":"https://auth.x.ai/oauth2/token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`))
	}))
	defer server.Close()
	if _, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
		Env: map[string]string{"GROK_HOME": grokHome}, HTTPClient: rewriteHostClient(t, server.URL),
	}); err != nil {
		t.Fatal(err)
	}
	persisted, _ := os.ReadFile(authPath)
	s := string(persisted)
	for _, want := range []string{`"e": "<a&b>"`, `"n": 1,`, `"big": 100`, `"note": "<"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in:\n%s", want, s)
		}
	}
	if strings.Index(s, `"2": true`) > strings.Index(s, `"key"`) {
		t.Errorf("integer-like key must enumerate first:\n%s", s)
	}
}

func TestReadSubscription_RejectsForbiddenPrototypeKey(t *testing.T) {
	grokHome := t.TempDir()
	text := fmt.Sprintf(`{%q:{"key":"k","refresh_token":"r","expires_at":%d},"__proto__":{}}`, testScope, time.Now().Add(time.Hour).UnixMilli())
	if err := os.WriteFile(filepath.Join(grokHome, "auth.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"GROK_HOME": grokHome}})
	if err != nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

// TS normalizeExpiresAt reads a string with Date.parse.
func TestNormalizeExpiresAtUsesDateParse(t *testing.T) {
	cases := []struct {
		in   any
		want int64
		ok   bool
	}{
		{"2026-10-27T10:00:00.000Z", 1793095200000, true},
		{"2026-10-27T10:00:00+0200", 1793088000000, true},
		{"Tue, 27 Oct 2026 10:00:00 GMT", 1793095200000, true},
		{"2026-10-27T10:00:00.5+05:30", 1793075400500, true},
		{"2026-10-27T10:00:00 Z", 0, false},
		{float64(1793095200), 1793095200000, true},
	}
	for _, c := range cases {
		got, ok := normalizeExpiresAt(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("normalizeExpiresAt(%v) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
