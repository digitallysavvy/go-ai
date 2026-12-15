package claudecode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil/subscription"
	"os/exec"
)

// farFuture is an expiry well outside the refresh window.
func farFutureMillis() float64 { return float64(time.Now().Add(24 * time.Hour).UnixMilli()) }

// countKeychainReads wraps the fake Keychain reader so a test can assert the
// native store was or was not consulted (TS: the readSubscription mock).
func countKeychainReads(t *testing.T) *int {
	t.Helper()
	n := 0
	inner := subscription.ExecFile
	subscription.ExecFile = func(ctx context.Context, name string, args []string, env []string) (string, error) {
		n++
		return inner(ctx, name, args, env)
	}
	return &n
}

// Ports of claude-code-auth.test.ts and claude-code-subscription.test.ts
// cases that need a native credential store. TS injects a readSubscription
// mock; Go has no such seam, so the native store is a credential file in HOME
// plus a counting fake Keychain, and "not inspected" is asserted by the
// Keychain never being read and the stored token never being returned.
func TestTSPortAuthNativeStorage(t *testing.T) {
	ctx := context.Background()
	nativeHome := func(t *testing.T) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		writeCredentialFile(t, home, map[string]any{
			"claudeAiOauth": map[string]any{"accessToken": "subscription-access-token", "refreshToken": "r", "expiresAt": farFutureMillis()},
		})
	}

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeEnv > uses a supplied authentication environment without ambient or helper fallback
	t.Run("uses a supplied authentication environment without ambient or helper fallback", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Unix shell paths")
		}
		r88carryHelperHome(t, "echo helper-key")
		runs := r88carryRecordHelperRuns(t, func(*exec.Cmd) ([]byte, error) { return []byte("helper-key\n"), nil })
		auth := harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "programmatic-anthropic-key"})
		ambient := map[string]string{"AI_GATEWAY_API_KEY": "ambient-gateway-key"}
		got, err := resolveAuthenticationEnvironment(ctx, auth, ambient)
		if err != nil || !reflect.DeepEqual(got, map[string]string{"ANTHROPIC_API_KEY": "programmatic-anthropic-key"}) {
			t.Fatalf("got %v, %v", got, err)
		}
		if len(*runs) != 0 {
			t.Fatalf("helper ran: %q", *runs)
		}
		if mode := resolveAuthenticationMode(auth, ambient); mode != AuthModeDirect {
			t.Fatalf("mode = %v, want direct", mode)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeEnv > supports string authentication modes
	t.Run("supports string authentication modes", func(t *testing.T) {
		got, err := resolveAuthenticationEnvironment(ctx, harness.Authentication{Mode: harness.AuthModeDirect}, map[string]string{"ANTHROPIC_API_KEY": "sk-direct"})
		if err != nil || !reflect.DeepEqual(got, map[string]string{"ANTHROPIC_API_KEY": "sk-direct"}) {
			t.Fatalf("direct: got %v, %v", got, err)
		}
		got, err = resolveAuthenticationEnvironment(ctx, harness.Authentication{Mode: harness.AuthModeAIGateway}, map[string]string{"AI_GATEWAY_API_KEY": "gw-mode"})
		want := map[string]string{"AI_GATEWAY_API_KEY": "gw-mode", "ANTHROPIC_API_KEY": "gw-mode", "AI_GATEWAY_BASE_URL": "https://ai-gateway.vercel.sh", "ANTHROPIC_BASE_URL": "https://ai-gateway.vercel.sh"}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("gateway: got %v, %v", got, err)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeAuthentication > does not inspect native storage in Gateway mode
	t.Run("does not inspect native storage in Gateway mode", func(t *testing.T) {
		nativeHome(t)
		useFakeKeychain(t, map[string]string{"Claude Code-credentials": `{"claudeAiOauth":{"accessToken":"kc","refreshToken":"r","expiresAt":99999999999999}}`})
		reads := countKeychainReads(t)
		got, err := resolveAuthenticationEnvironment(ctx, harness.Authentication{Mode: harness.AuthModeAIGateway}, map[string]string{"AI_GATEWAY_API_KEY": "gateway"})
		if err != nil || got["AI_GATEWAY_API_KEY"] != "gateway" || got["CLAUDE_CODE_OAUTH_TOKEN"] != "" {
			t.Fatalf("got %v, %v", got, err)
		}
		if *reads != 0 {
			t.Fatalf("native storage consulted %d times", *reads)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeAuthentication > uses a supplied OAuth authentication environment without ambient or native discovery
	t.Run("uses a supplied OAuth authentication environment without ambient or native discovery", func(t *testing.T) {
		nativeHome(t)
		useFakeKeychain(t, map[string]string{"Claude Code-credentials": `{"claudeAiOauth":{"accessToken":"kc","refreshToken":"r","expiresAt":99999999999999}}`})
		reads := countKeychainReads(t)
		auth := harness.AuthEnvironment(map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "supplied-oauth-token"})
		got, err := resolveAuthenticationEnvironment(ctx, auth, map[string]string{"AI_GATEWAY_API_KEY": "ambient-gateway-key"})
		if err != nil || !reflect.DeepEqual(got, map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "supplied-oauth-token"}) {
			t.Fatalf("got %v, %v", got, err)
		}
		if *reads != 0 {
			t.Fatalf("native storage consulted %d times", *reads)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeAuthentication > uses native storage after direct environment credentials
	t.Run("uses native storage after direct environment credentials", func(t *testing.T) {
		nativeHome(t)
		got, err := resolveAuthenticationEnvironment(ctx, harness.Authentication{Mode: harness.AuthModeDirect}, map[string]string{})
		// TS mocks readSubscription to return only the token; the Go store
		// also reports the subscription base URL (as readClaudeCodeSubscription does in TS).
		want := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "subscription-access-token", "ANTHROPIC_BASE_URL": "https://api.anthropic.com"}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, %v", got, err)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-auth.test.ts :: resolveClaudeCodeAuthentication > refreshes and persists file-backed Claude credentials
	t.Run("refreshes and persists file-backed Claude credentials", func(t *testing.T) {
		configDir := t.TempDir()
		t.Setenv("HOME", t.TempDir())
		t.Setenv("CLAUDE_CONFIG_DIR", configDir)
		credentialPath := filepath.Join(configDir, ".credentials.json")
		stored, _ := json.Marshal(map[string]any{"preserved": true, "claudeAiOauth": map[string]any{
			"accessToken": "old-access-token", "refreshToken": "old-refresh-token", "expiresAt": time.Now().Add(60 * time.Second).UnixMilli(),
		}})
		if err := os.WriteFile(credentialPath, stored, 0o600); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "new-access-token", "refresh_token": "new-refresh-token", "expires_in": 3600})
		}))
		t.Cleanup(srv.Close)
		old := claudeTokenURL
		claudeTokenURL = srv.URL
		t.Cleanup(func() { claudeTokenURL = old })

		env, ok := readClaudeCodeSubscription(ctx)
		want := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "new-access-token", "ANTHROPIC_BASE_URL": "https://api.anthropic.com"}
		if !ok || !reflect.DeepEqual(env, want) {
			t.Fatalf("env = %v ok = %v", env, ok)
		}
		raw, err := os.ReadFile(credentialPath)
		if err != nil {
			t.Fatal(err)
		}
		var file map[string]any
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
		oauth, _ := file["claudeAiOauth"].(map[string]any)
		if file["preserved"] != true || oauth["accessToken"] != "new-access-token" || oauth["refreshToken"] != "new-refresh-token" {
			t.Fatalf("persisted credential = %s", raw)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-subscription.test.ts :: readClaudeCodeSubscription > falls back to macOS Keychain when the credential file has no Claude OAuth credential
	t.Run("falls back to macOS Keychain when the credential file has no Claude OAuth credential", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		writeCredentialFile(t, home, map[string]any{"mcpOAuth": map[string]any{}})
		useFakeKeychain(t, map[string]string{"Claude Code-credentials": `{"claudeAiOauth":{"accessToken":"keychain-access-token","refreshToken":"keychain-refresh-token","expiresAt":` + strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10) + `}}`})
		reads := countKeychainReads(t)
		env, ok := readClaudeCodeSubscription(ctx)
		want := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "keychain-access-token", "ANTHROPIC_BASE_URL": "https://api.anthropic.com"}
		if !ok || !reflect.DeepEqual(env, want) {
			t.Fatalf("env = %v ok = %v", env, ok)
		}
		if *reads != 1 {
			t.Fatalf("keychain reads = %d, want 1", *reads)
		}
	})

	// TS: packages/harness-claude-code/src/claude-code-subscription.test.ts :: createClaudeCodeSubscriptionRequestTransformations > replaces only the OAuth authorization header
	t.Run("replaces only the OAuth authorization header", func(t *testing.T) {
		got, err := requestTransformations(
			map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "host-access-token", "ANTHROPIC_BASE_URL": "https://api.anthropic.com"},
			map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "sandbox-placeholder", "ANTHROPIC_BASE_URL": "https://api.anthropic.com"},
			AuthModeDirect)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got)
		want := `[{"match":{"host":"api.anthropic.com","headers":[{"key":{"exact":"Authorization"},"value":{"exact":"Bearer sandbox-placeholder"}}]},"transform":{"headers":{"Authorization":"Bearer host-access-token"}}}]`
		if string(b) != want {
			t.Fatalf("got %s\nwant %s", b, want)
		}
	})
}
