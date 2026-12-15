package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil/subscription"
)

// jwtAt is the TS test helper `jwt(expiresAt)`: header.<base64url {exp}>.signature.
func jwtAt(exp int64) string {
	b, _ := json.Marshal(map[string]any{"exp": exp})
	return "header." + base64.RawURLEncoding.EncodeToString(b) + ".signature"
}

// cxHome points HOME and CODEX_HOME at fresh temp directories and clears the
// credential variables, so no ambient credential is read (TS mkdtemp).
func cxHome(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	for _, k := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN", "AI_GATEWAY_BASE_URL"} {
		t.Setenv(k, "")
	}
	return codexHome
}

// anyKeyring answers every read with one value and records the calls (TS
// `{ read: vi.fn(...), write: vi.fn() }`).
type anyKeyring struct {
	value  string
	reads  [][2]string
	writes int
}

func (k *anyKeyring) Read(_ context.Context, service, account string) string {
	k.reads = append(k.reads, [2]string{service, account})
	return k.value
}

func (k *anyKeyring) Write(context.Context, string, string, string) error { k.writes++; return nil }

func useKeyring(t *testing.T, k codexKeyring) {
	t.Helper()
	old := newCodexKeyring
	newCodexKeyring = func() codexKeyring { return k }
	t.Cleanup(func() { newCodexKeyring = old })
}

func chatgptCredential(access, refresh, account string) string {
	tokens := map[string]any{"access_token": access, "refresh_token": refresh}
	if account != "" {
		tokens["account_id"] = account
	}
	b, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": tokens})
	return string(b)
}

func writeCodexHomeFile(t *testing.T, codexHome, name, content string) string {
	t.Helper()
	p := filepath.Join(codexHome, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// resolveCodexEnv is TS resolveCodexEnv: the environment of the resolution,
// for an authentication and the process environment (ambient subscriptions are
// isolated by cxHome).
func resolveCodexEnv(t *testing.T, auth harness.Authentication, env map[string]string) map[string]string {
	t.Helper()
	got, _, err := resolveAuthentication(context.Background(), auth, env, "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func gwEnv(key, base string) map[string]string {
	return map[string]string{"AI_GATEWAY_API_KEY": key, "CODEX_API_KEY": key, "AI_GATEWAY_BASE_URL": base, "OPENAI_BASE_URL": base}
}

const gwDefault = "https://ai-gateway.vercel.sh/v1"

func TestTSCXResolveEnv(t *testing.T) {
	cxHome(t)
	for _, c := range []struct {
		name string
		auth harness.Authentication
		env  map[string]string
		want map[string]string
	}{
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > uses direct OpenAI auth when selected
		{"uses direct OpenAI auth when selected", harness.AuthMode("direct"), map[string]string{"OPENAI_API_KEY": "sk-direct", "OPENAI_ORGANIZATION": "org_1"},
			map[string]string{"CODEX_API_KEY": "sk-direct", "OPENAI_ORGANIZATION": "org_1"}},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > routes through the gateway when gateway mode is selected
		{"routes through the gateway when gateway mode is selected", harness.AuthMode("ai-gateway"), map[string]string{"AI_GATEWAY_API_KEY": "gw-key"}, gwEnv("gw-key", gwDefault)},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > appends /v1 to gateway base URLs for Codex
		{"appends /v1 to gateway base URLs for Codex", harness.AuthMode("ai-gateway"), map[string]string{"AI_GATEWAY_BASE_URL": "https://gw.example", "VERCEL_OIDC_TOKEN": "oidc-env"}, gwEnv("oidc-env", "https://gw.example/v1")},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > preserves /v1 on gateway base URLs
		{"preserves /v1 on gateway base URLs", harness.AuthMode("ai-gateway"), map[string]string{"AI_GATEWAY_BASE_URL": "https://gw.example/v1", "VERCEL_OIDC_TOKEN": "oidc-env"}, gwEnv("oidc-env", "https://gw.example/v1")},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > auto-detects gateway when AI_GATEWAY_API_KEY is set
		{"auto-detects gateway when AI_GATEWAY_API_KEY is set", harness.Authentication{}, map[string]string{"AI_GATEWAY_API_KEY": "gw-auto"}, gwEnv("gw-auto", gwDefault)},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > auto-detects gateway when VERCEL_OIDC_TOKEN is set
		{"auto-detects gateway when VERCEL_OIDC_TOKEN is set", harness.Authentication{}, map[string]string{"VERCEL_OIDC_TOKEN": "oidc-auto"}, gwEnv("oidc-auto", gwDefault)},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > auto-detects direct openai when only OPENAI_API_KEY is set
		{"auto-detects direct openai when only OPENAI_API_KEY is set", harness.Authentication{}, map[string]string{"OPENAI_API_KEY": "sk-auto"}, map[string]string{"CODEX_API_KEY": "sk-auto"}},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > forwards host OPENAI_BASE_URL alongside the api key
		{"forwards host OPENAI_BASE_URL alongside the api key", harness.Authentication{}, map[string]string{"OPENAI_API_KEY": "sk-auto", "OPENAI_BASE_URL": "https://ai-gateway.vercel.sh"},
			map[string]string{"CODEX_API_KEY": "sk-auto", "OPENAI_BASE_URL": "https://ai-gateway.vercel.sh"}},
		// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > returns an empty env when nothing is configured
		{"returns an empty env when nothing is configured", harness.Authentication{}, map[string]string{}, map[string]string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveCodexEnv(t, c.auth, c.env); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("env = %v, want %v", got, c.want)
			}
		})
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > uses a supplied authentication environment instead of ambient credentials
func TestTSCXSuppliedAuthenticationEnvironmentBeatsAmbient(t *testing.T) {
	cxHome(t)
	auth := harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "programmatic-openai-key"})
	ambient := map[string]string{"AI_GATEWAY_API_KEY": "ambient-gateway-key"}
	if got := resolveCodexEnv(t, auth, ambient); !reflect.DeepEqual(got, map[string]string{"CODEX_API_KEY": "programmatic-openai-key"}) {
		t.Fatalf("env = %v", got)
	}
	if mode := resolveAuthenticationMode(auth, ambient); mode != AuthModeDirect {
		t.Fatalf("mode = %q, want direct", mode)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexEnv > supports string authentication modes
func TestTSCXStringAuthenticationModes(t *testing.T) {
	cxHome(t)
	if got := resolveCodexEnv(t, harness.AuthMode("direct"), map[string]string{"OPENAI_API_KEY": "sk-direct"}); !reflect.DeepEqual(got, map[string]string{"CODEX_API_KEY": "sk-direct"}) {
		t.Fatalf("direct env = %v", got)
	}
	if got := resolveCodexEnv(t, harness.AuthMode("ai-gateway"), map[string]string{"AI_GATEWAY_API_KEY": "gw-mode"}); !reflect.DeepEqual(got, gwEnv("gw-mode", gwDefault)) {
		t.Fatalf("gateway env = %v", got)
	}
}

func TestTSCXAuthenticationMode(t *testing.T) {
	// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthenticationMode > preserves direct auth despite ambient Gateway credentials
	t.Run("preserves direct auth despite ambient Gateway credentials", func(t *testing.T) {
		if got := resolveAuthenticationMode(harness.AuthMode("direct"), map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"}); got != AuthModeDirect {
			t.Fatalf("mode = %q", got)
		}
	})
	// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthenticationMode > resolves ambient Gateway credentials to Gateway auth
	t.Run("resolves ambient Gateway credentials to Gateway auth", func(t *testing.T) {
		if got := resolveAuthenticationMode(harness.Authentication{}, map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token"}); got != AuthModeAIGateway {
			t.Fatalf("mode = %q", got)
		}
	})
}

// A valid native credential on disk and in the keyring that must NOT be read.
func seedNativeCredential(t *testing.T, codexHome string) *anyKeyring {
	t.Helper()
	writeCodexHomeFile(t, codexHome, "auth.json", chatgptCredential(jwtAt(time.Now().Unix()+3600), "r", "file-account"))
	k := &anyKeyring{value: chatgptCredential(jwtAt(time.Now().Unix()+3600), "r", "keyring-account")}
	useKeyring(t, k)
	return k
}

// TS injects a readSubscription mock and asserts it is never called; Go has no
// such seam, so a valid file credential and a keyring entry are seeded and
// the result must not contain them and the keyring must not be read.
// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > never reads native authentication for Gateway auth
func TestTSCXGatewayNeverReadsNativeAuthentication(t *testing.T) {
	codexHome := cxHome(t)
	k := seedNativeCredential(t, codexHome)
	env, headers, err := resolveAuthentication(context.Background(), harness.AuthMode("ai-gateway"), map[string]string{"AI_GATEWAY_API_KEY": "gateway"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if env["AI_GATEWAY_API_KEY"] != "gateway" || len(headers) != 0 || strings.Contains(env["CODEX_API_KEY"], "header.") {
		t.Fatalf("env = %v headers = %v", env, headers)
	}
	if len(k.reads) != 0 {
		t.Fatalf("the native keyring was read: %v", k.reads)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > prefers a direct environment API key over native authentication
func TestTSCXDirectEnvironmentKeyBeatsNativeAuthentication(t *testing.T) {
	codexHome := cxHome(t)
	k := seedNativeCredential(t, codexHome)
	env, headers, err := resolveAuthentication(context.Background(), harness.AuthMode("direct"), map[string]string{"OPENAI_API_KEY": "environment-key"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(env, map[string]string{"CODEX_API_KEY": "environment-key"}) || len(headers) != 0 {
		t.Fatalf("env = %v headers = %v, want only the environment key", env, headers)
	}
	if len(k.reads) != 0 {
		t.Fatalf("the native keyring was read: %v", k.reads)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > uses a fresh file-backed ChatGPT subscription
func TestTSCXFreshFileBackedSubscription(t *testing.T) {
	codexHome := cxHome(t)
	access := jwtAt(time.Now().Unix() + 3600)
	writeCodexHomeFile(t, codexHome, "auth.json", chatgptCredential(access, "refresh-token", "account-id"))
	sub, ok := readCodexSubscriptionWithMode(context.Background(), "")
	if !ok {
		t.Fatal("no subscription")
	}
	if !reflect.DeepEqual(sub.Environment, map[string]string{"CODEX_API_KEY": access, "OPENAI_BASE_URL": "https://chatgpt.com/backend-api/codex"}) ||
		!reflect.DeepEqual(sub.RequestHeaders, map[string]string{"ChatGPT-Account-ID": "account-id"}) {
		t.Fatalf("subscription = %+v", sub)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > refreshes and persists an expiring subscription without losing fields
func TestTSCXRefreshPersistsWithoutLosingFields(t *testing.T) {
	codexHome := cxHome(t)
	refreshed := jwtAt(time.Now().Unix() + 3600)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": refreshed, "refresh_token": "new-refresh"})
	}))
	t.Cleanup(srv.Close)
	old := openaiTokenURL
	openaiTokenURL = srv.URL
	t.Cleanup(func() { openaiTokenURL = old })
	authPath := writeCodexHomeFile(t, codexHome, "auth.json", `{"auth_mode":"chatgpt","preserved":true,"tokens":{"id_token":"id-token","access_token":"`+
		jwtAt(time.Now().Unix()+60)+`","refresh_token":"old-refresh","account_id":"account-id"}}`)
	if _, ok := readCodexSubscriptionWithMode(context.Background(), ""); !ok {
		t.Fatal("no subscription")
	}
	raw, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Preserved bool              `json:"preserved"`
		Tokens    map[string]string `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"id_token": "id-token", "refresh_token": "new-refresh", "account_id": "account-id", "access_token": refreshed}
	if !persisted.Preserved || !reflect.DeepEqual(persisted.Tokens, want) {
		t.Fatalf("persisted = %s", raw)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > uses the configured Codex keyring before the auth file in auto mode
func TestTSCXKeyringBeforeAuthFileInAutoMode(t *testing.T) {
	codexHome := cxHome(t)
	writeCodexHomeFile(t, codexHome, "auth.json", chatgptCredential(jwtAt(time.Now().Unix()+3600), "file-refresh-token", "file-account"))
	keyringAccess := jwtAt(time.Now().Unix() + 3600)
	useKeyring(t, &anyKeyring{value: chatgptCredential(keyringAccess, "keyring-refresh-token", "keyring-account")})
	sub, ok := readCodexSubscriptionWithMode(context.Background(), "auto")
	if !ok {
		t.Fatal("no subscription")
	}
	if !reflect.DeepEqual(sub.Environment, map[string]string{"CODEX_API_KEY": keyringAccess, "OPENAI_BASE_URL": "https://chatgpt.com/backend-api/codex"}) ||
		!reflect.DeepEqual(sub.RequestHeaders, map[string]string{"ChatGPT-Account-ID": "keyring-account"}) {
		t.Fatalf("subscription = %+v", sub)
	}
}

var cliAccount = regexp.MustCompile(`^cli\|[0-9a-f]{16}$`)

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > reads the Codex credential store mode from config.toml
func TestTSCXStoreModeFromConfigToml(t *testing.T) {
	codexHome := cxHome(t)
	writeCodexHomeFile(t, codexHome, "config.toml", "cli_auth_credentials_store = \"keyring\"\n")
	access := jwtAt(time.Now().Unix() + 3600)
	k := &anyKeyring{value: chatgptCredential(access, "refresh-token", "")}
	useKeyring(t, k)
	sub, ok := readCodexSubscriptionWithMode(context.Background(), "")
	if !ok || sub.Environment["CODEX_API_KEY"] != access {
		t.Fatalf("subscription = %+v ok=%v", sub, ok)
	}
	if len(k.reads) != 1 || k.reads[0][0] != "Codex Auth" || !cliAccount.MatchString(k.reads[0][1]) {
		t.Fatalf("keyring reads = %v, want exactly one for service Codex Auth and a cli|<16 hex> account", k.reads)
	}
}

// credentialStoreRead runs the platform reader through a fake process runner
// and returns the program, its arguments and its environment.
func credentialStoreRead(t *testing.T, goos string) (name string, args, env []string, access string) {
	t.Helper()
	codexHome := cxHome(t)
	access = jwtAt(time.Now().Unix() + 3600)
	cred := chatgptCredential(access, "refresh-token", "")
	oldExec := subscription.ExecFile
	subscription.ExecFile = func(_ context.Context, n string, a []string, e []string) (string, error) {
		name, args, env = n, a, e
		return cred, nil
	}
	t.Cleanup(func() { subscription.ExecFile = oldExec })
	useKeyring(t, osCodexKeyring{goos: goos})
	_ = codexHome
	sub, ok := readCodexSubscriptionWithMode(context.Background(), "keyring")
	if !ok || sub.Environment["CODEX_API_KEY"] != access || !strings.HasPrefix(sub.Environment["CODEX_API_KEY"], "header.") {
		t.Fatalf("subscription = %+v ok=%v", sub, ok)
	}
	return
}

// TS mocks readMacOSKeychainPassword and asserts it was called once with the
// service and account; Go runs the real reader against a fake process runner
// and asserts the security(1) arguments carry the same service and account.
// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > reads the Codex credential from the macOS Keychain
func TestTSCXReadsMacOSKeychain(t *testing.T) {
	name, args, _, _ := credentialStoreRead(t, "darwin")
	if name != "/usr/bin/security" || len(args) != 6 || args[0] != "find-generic-password" || args[1] != "-s" || args[2] != "Codex Auth" || args[3] != "-a" || !cliAccount.MatchString(args[4]) || args[5] != "-w" {
		t.Fatalf("command = %s %q", name, args)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > reads the Codex credential from Linux Secret Service
func TestTSCXReadsLinuxSecretService(t *testing.T) {
	name, args, _, _ := credentialStoreRead(t, "linux")
	joined := strings.Join(args, " ")
	if name != "secret-tool" || args[0] != "lookup" || !strings.Contains(joined, "service Codex Auth") || !strings.Contains(joined, "target default") {
		t.Fatalf("command = %s %q", name, args)
	}
	re := regexp.MustCompile(`username (cli\|[0-9a-f]{16})( |$)`)
	if !re.MatchString(joined) {
		t.Fatalf("no cli|<16 hex> username attribute in %q", args)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > reads the Codex credential from Windows Credential Manager
func TestTSCXReadsWindowsCredentialManager(t *testing.T) {
	name, _, env, _ := credentialStoreRead(t, "windows")
	target := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "AI_SDK_WINDOWS_CREDENTIAL_MANAGER_TARGET="); ok {
			target = v
		}
	}
	if name != "powershell.exe" || !regexp.MustCompile(`^cli\|[0-9a-f]{16}\.Codex Auth$`).MatchString(target) {
		t.Fatalf("command = %s, target = %q", name, target)
	}
}

// TS: packages/harness-codex/src/codex-auth.test.ts :: resolveCodexAuthentication > does not inspect persistent storage in ephemeral mode
func TestTSCXEphemeralModeInspectsNoStorage(t *testing.T) {
	codexHome := cxHome(t)
	writeCodexHomeFile(t, codexHome, "auth.json", chatgptCredential(jwtAt(time.Now().Unix()+3600), "r", "file-account"))
	k := &anyKeyring{value: chatgptCredential(jwtAt(time.Now().Unix()+3600), "r", "k")}
	useKeyring(t, k)
	if sub, ok := readCodexSubscriptionWithMode(context.Background(), "ephemeral"); ok {
		t.Fatalf("subscription = %+v, want none", sub)
	}
	if len(k.reads) != 0 {
		t.Fatalf("the keyring was read: %v", k.reads)
	}
}

func TestTSCXRequestTransformations(t *testing.T) {
	auth := func(host, path string, bearer, secret string, extra map[string]string) harness.RequestTransformation {
		h := map[string]string{"Authorization": "Bearer " + secret}
		for k, v := range extra {
			h[k] = v
		}
		return harness.RequestTransformation{
			Match: harness.RequestTransformationMatch{Host: host, Path: &harness.StringMatcher{StartsWith: path}, Headers: []harness.KeyValueMatcher{
				{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer " + bearer}},
			}},
			Transform: harness.RequestTransformationTransform{Headers: h},
		}
	}
	// TS: packages/harness-codex/src/codex-auth.test.ts :: createCodexRequestTransformations > uses the configured OpenAI-compatible route for direct auth
	t.Run("uses the configured OpenAI-compatible route for direct auth", func(t *testing.T) {
		got, err := requestTransformations(map[string]string{"CODEX_API_KEY": "openai-secret", "OPENAI_BASE_URL": "https://openai.example/v1"},
			map[string]string{"CODEX_API_KEY": "sandbox-openai-secret"}, AuthModeDirect, nil)
		want := []harness.RequestTransformation{auth("openai.example", "/v1", "sandbox-openai-secret", "openai-secret", nil)}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v err %v, want %+v", got, err, want)
		}
	})
	// TS: packages/harness-codex/src/codex-auth.test.ts :: createCodexRequestTransformations > falls back to the AI Gateway endpoint for Gateway auth
	t.Run("falls back to the AI Gateway endpoint for Gateway auth", func(t *testing.T) {
		got, err := requestTransformations(map[string]string{"CODEX_API_KEY": "gateway-secret"},
			map[string]string{"CODEX_API_KEY": "sandbox-gateway-secret"}, AuthModeAIGateway, nil)
		want := []harness.RequestTransformation{auth("ai-gateway.vercel.sh", "/v1", "sandbox-gateway-secret", "gateway-secret", nil)}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v err %v, want %+v", got, err, want)
		}
	})
	// TS: packages/harness-codex/src/codex-auth.test.ts :: createCodexRequestTransformations > does not create a transformation without a credential
	t.Run("does not create a transformation without a credential", func(t *testing.T) {
		got, err := requestTransformations(map[string]string{}, map[string]string{}, AuthModeDirect, nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("got %+v err %v, want none", got, err)
		}
	})
	// TS: packages/harness-codex/src/codex-auth.test.ts :: createCodexRequestTransformations > adds the ChatGPT account header only at the host boundary
	t.Run("adds the ChatGPT account header only at the host boundary", func(t *testing.T) {
		got, err := requestTransformations(map[string]string{"CODEX_API_KEY": "host-access-token", "OPENAI_BASE_URL": "https://chatgpt.com/backend-api/codex"},
			map[string]string{"CODEX_API_KEY": "sandbox-placeholder"}, AuthModeDirect, map[string]string{"ChatGPT-Account-ID": "account-id"})
		if err != nil || len(got) != 1 {
			t.Fatalf("got %+v err %v", got, err)
		}
		want := map[string]string{"Authorization": "Bearer host-access-token", "ChatGPT-Account-ID": "account-id"}
		if !reflect.DeepEqual(got[0].Transform.Headers, want) {
			t.Fatalf("transform headers = %v, want %v", got[0].Transform.Headers, want)
		}
		// Only the host-side transform carries the account header, never the match.
		for _, m := range got[0].Match.Headers {
			if m.Key != nil && m.Key.Exact == "ChatGPT-Account-ID" {
				t.Fatal("the account header leaked into the match")
			}
		}
	})
}
