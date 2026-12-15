package cursor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil/subscription"
)

// Mirrors "does not inspect subscriptions for Gateway auth".
// TS: packages/harness-cursor/src/cursor-subscription.test.ts :: resolveCursorSubscriptionEnvironment > does not inspect subscriptions for Gateway auth
func TestResolveSubscriptionEnvironment_Gateway(t *testing.T) {
	env := map[string]string{"AI_GATEWAY_API_KEY": "gateway"}
	got, err := ResolveSubscriptionEnvironment(context.Background(), harness.AuthMode(harness.AuthModeAIGateway), env)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"AI_GATEWAY_API_KEY": "gateway"}) {
		t.Errorf("got %v", got)
	}
}

// Mirrors "prefers CURSOR_API_KEY over native storage".
// TS: packages/harness-cursor/src/cursor-subscription.test.ts :: resolveCursorSubscriptionEnvironment > prefers CURSOR_API_KEY over native storage
func TestResolveSubscriptionEnvironment_PrefersDirectCredential(t *testing.T) {
	env := map[string]string{"CURSOR_API_KEY": "environment-key"}
	got, err := ResolveSubscriptionEnvironment(context.Background(), harness.AuthMode(harness.AuthModeDirect), env)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"CURSOR_API_KEY": "environment-key"}) {
		t.Errorf("got %v", got)
	}
}

// Mirrors "reads a file-backed browser access token".
// TS: packages/harness-cursor/src/cursor-subscription.test.ts :: readCursorSubscription > reads a file-backed browser access token
func TestReadSubscription_FileBacked(t *testing.T) {
	homeDirectory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDirectory, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{
		"accessToken":  "opaque-access-token",
		"refreshToken": "stored-but-not-forwarded",
	})
	if err := os.WriteFile(filepath.Join(homeDirectory, ".cursor", "auth.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	token, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{HomeDirectory: homeDirectory, GOOS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	if token != "opaque-access-token" {
		t.Errorf("token = %q", token)
	}
}

// Mirrors "rejects an expiring JWT instead of inventing a refresh endpoint".
// TS: packages/harness-cursor/src/cursor-subscription.test.ts :: readCursorSubscription > rejects an expiring JWT instead of inventing a refresh endpoint
func TestReadSubscription_ExpiringJWT(t *testing.T) {
	homeDirectory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDirectory, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]int64{"exp": time.Now().Add(60 * time.Second).Unix()})
	accessToken := "header." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
	data, _ := json.Marshal(map[string]string{"accessToken": accessToken, "refreshToken": "refresh-token"})
	if err := os.WriteFile(filepath.Join(homeDirectory, ".cursor", "auth.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{HomeDirectory: homeDirectory, GOOS: "darwin"})
	if err == nil || !strings.Contains(err.Error(), "Run Cursor login again.") {
		t.Errorf("err = %v", err)
	}
}

// Mirrors "uses each native platform path".
// TS: packages/harness-cursor/src/cursor-subscription.test.ts :: resolveCursorAuthPath > uses each native platform path
func TestResolveAuthPath(t *testing.T) {
	if got := ResolveAuthPath(map[string]string{}, "/home/me", "linux"); got != "/home/me/.config/cursor/auth.json" {
		t.Errorf("linux path = %q", got)
	}
	got := ResolveAuthPath(map[string]string{"APPDATA": `C:\Users\me\AppData\Roaming`}, `C:\Users\me`, "windows")
	if !strings.Contains(got, "Cursor/auth.json") && !strings.Contains(got, `Cursor\auth.json`) {
		t.Errorf("windows path = %q", got)
	}
}

// TS `fileCredential ?? keychain`: an empty accessToken in auth.json is a
// found credential, so the macOS keychain is not consulted.
func TestReadSubscription_EmptyFileTokenSkipsKeychain(t *testing.T) {
	homeDirectory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDirectory, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDirectory, ".cursor", "auth.json"), []byte(`{"accessToken":""}`), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := subscription.ExecFile
	t.Cleanup(func() { subscription.ExecFile = orig })
	subscription.ExecFile = func(context.Context, string, []string, []string) (string, error) {
		t.Error("keychain must not be read when auth.json carries an accessToken")
		return "keychain-token", nil
	}
	token, found, err := readSubscription(context.Background(), ReadSubscriptionOptions{HomeDirectory: homeDirectory, GOOS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	if token != "" || !found {
		t.Errorf("token=%q found=%v", token, found)
	}
}
