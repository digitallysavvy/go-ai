package subscription

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func createJWT(payload string) string {
	return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

func TestParseJWTPayload(t *testing.T) {
	// TS: packages/harness/src/utils/native-subscription/jwt.test.ts :: parseJwtPayload > parses an object payload
	t.Run("parseJwtPayload parses an object payload", func(t *testing.T) {
		if p := ParseJWTPayload(createJWT(`{"subject":"user"}`)); len(p) != 1 || p["subject"] != "user" {
			t.Fatal(p)
		}
	})
	// TS: packages/harness/src/utils/native-subscription/jwt.test.ts :: parseJwtPayload > returns undefined for %s
	t.Run("parseJwtPayload returns undefined for invalid tokens", func(t *testing.T) {
		for _, tok := range []string{"not-a-jwt", "header.payload", "header.not-json.signature", createJWT(`"not-an-object"`)} {
			if ParseJWTPayload(tok) != nil {
				t.Errorf("%s must be nil", tok)
			}
		}
	})
	// TS: packages/harness/src/utils/native-subscription/jwt.test.ts :: getJwtExpiresAt > converts the exp claim from seconds to milliseconds
	t.Run("getJwtExpiresAt converts the exp claim from seconds to milliseconds", func(t *testing.T) {
		if exp, ok := GetJWTExpiresAt(createJWT(`{"exp":1234}`)); !ok || exp != 1_234_000 {
			t.Fatal(exp)
		}
	})
	// TS: packages/harness/src/utils/native-subscription/jwt.test.ts :: getJwtExpiresAt > returns undefined for payload %o
	t.Run("getJwtExpiresAt returns undefined for payloads without a numeric exp", func(t *testing.T) {
		for _, p := range []string{`{}`, `{"exp":"1234"}`, `{"exp":null}`} {
			if _, ok := GetJWTExpiresAt(createJWT(p)); ok {
				t.Errorf("%s must have no expiry", p)
			}
		}
	})
}

type call struct {
	name string
	args []string
	env  []string
}

func stubExec(t *testing.T, out string, err error) *[]call {
	t.Helper()
	var calls []call
	orig := ExecFile
	ExecFile = func(_ context.Context, name string, args, env []string) (string, error) {
		calls = append(calls, call{name, args, env})
		return out, err
	}
	t.Cleanup(func() { ExecFile = orig })
	return &calls
}

func TestReadMacOSKeychainPassword(t *testing.T) {
	// TS: packages/harness/src/utils/native-subscription/macos-keychain.test.ts :: readMacOSKeychainPassword > reads and trims a generic password
	t.Run("reads and trims a generic password", func(t *testing.T) {
		calls := stubExec(t, "stored-password\n", nil)
		if got := ReadMacOSKeychainPassword(context.Background(), "service-name", "account-name"); got != "stored-password" {
			t.Fatal(got)
		}
		want := call{"/usr/bin/security", []string{"find-generic-password", "-s", "service-name", "-a", "account-name", "-w"}, nil}
		if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0], want) {
			t.Fatal(*calls)
		}
	})
	// TS: packages/harness/src/utils/native-subscription/macos-keychain.test.ts :: readMacOSKeychainPassword > returns undefined for empty output
	t.Run("returns undefined for empty output", func(t *testing.T) {
		stubExec(t, "\n", nil)
		if ReadMacOSKeychainPassword(context.Background(), "service", "user") != "" {
			t.Fatal("empty output")
		}
	})
	// TS: packages/harness/src/utils/native-subscription/macos-keychain.test.ts :: readMacOSKeychainPassword > returns undefined when the command fails
	t.Run("returns undefined when the command fails", func(t *testing.T) {
		stubExec(t, "x", errors.New("not found"))
		if ReadMacOSKeychainPassword(context.Background(), "service", "user") != "" {
			t.Fatal("failure")
		}
	})
}

func TestReadLinuxSecretServicePassword(t *testing.T) {
	// TS: packages/harness/src/utils/native-subscription/linux-secret-service.test.ts :: readLinuxSecretServicePassword > reads a password using the provided attributes
	t.Run("reads a password using the provided attributes", func(t *testing.T) {
		calls := stubExec(t, " stored-password ", nil)
		got := ReadLinuxSecretServicePassword(context.Background(), []SecretServiceAttribute{{"service", "service-name"}, {"username", "account-name"}, {"target", "default"}})
		if got != " stored-password " {
			t.Fatal(got)
		}
		if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0].args, []string{"lookup", "service", "service-name", "username", "account-name", "target", "default"}) || (*calls)[0].name != "secret-tool" {
			t.Fatal(*calls)
		}
	})
	// TS: packages/harness/src/utils/native-subscription/linux-secret-service.test.ts :: readLinuxSecretServicePassword > returns undefined for empty output
	t.Run("returns undefined for empty output", func(t *testing.T) {
		stubExec(t, "", nil)
		if ReadLinuxSecretServicePassword(context.Background(), []SecretServiceAttribute{{"service", "service"}, {"username", "user"}}) != "" {
			t.Fatal("empty output")
		}
	})
	// TS: packages/harness/src/utils/native-subscription/linux-secret-service.test.ts :: readLinuxSecretServicePassword > returns undefined when the command fails
	t.Run("returns undefined when the command fails", func(t *testing.T) {
		stubExec(t, "x", errors.New("not found"))
		if ReadLinuxSecretServicePassword(context.Background(), []SecretServiceAttribute{{"service", "service"}, {"username", "user"}}) != "" {
			t.Fatal("failure")
		}
	})
}

func TestReadWindowsCredentialManagerPassword(t *testing.T) {
	// TS: packages/harness/src/utils/native-subscription/windows-credential-manager.test.ts :: readWindowsCredentialManagerPassword > reads a password using the provided target name
	t.Run("reads a password using the provided target name", func(t *testing.T) {
		calls := stubExec(t, " stored-password ", nil)
		if got := ReadWindowsCredentialManagerPassword(context.Background(), "account.service"); got != " stored-password " {
			t.Fatal(got)
		}
		if len(*calls) != 1 {
			t.Fatalf("calls = %d, want exactly one", len(*calls))
		}
		c := (*calls)[0]
		if c.name != "powershell.exe" || !reflect.DeepEqual(c.args[:3], []string{"-NoProfile", "-NonInteractive", "-Command"}) ||
			!strings.Contains(c.args[3], "[AISDKCredentialManager]::Read($env:AI_SDK_WINDOWS_CREDENTIAL_MANAGER_TARGET)") {
			t.Fatal(c)
		}
		var hasSource, hasTarget bool
		for _, kv := range c.env {
			hasSource = hasSource || (strings.HasPrefix(kv, "AI_SDK_WINDOWS_CREDENTIAL_MANAGER_SOURCE=") && strings.Contains(kv, "CredReadW"))
			hasTarget = hasTarget || kv == "AI_SDK_WINDOWS_CREDENTIAL_MANAGER_TARGET=account.service"
		}
		if !hasSource || !hasTarget {
			t.Fatal("source/target must be passed through the environment")
		}
	})
	// TS: packages/harness/src/utils/native-subscription/windows-credential-manager.test.ts :: readWindowsCredentialManagerPassword > returns undefined for empty output
	t.Run("returns undefined for empty output", func(t *testing.T) {
		stubExec(t, "", nil)
		if ReadWindowsCredentialManagerPassword(context.Background(), "account.service") != "" {
			t.Fatal("empty")
		}
	})
	// TS: packages/harness/src/utils/native-subscription/windows-credential-manager.test.ts :: readWindowsCredentialManagerPassword > returns undefined when the command fails
	t.Run("returns undefined when the command fails", func(t *testing.T) {
		stubExec(t, "x", errors.New("not found"))
		if ReadWindowsCredentialManagerPassword(context.Background(), "account.service") != "" {
			t.Fatal("failure")
		}
	})
}

func TestWriteMacOSKeychainPasswordKeepsSecretOutOfArgs(t *testing.T) {
	old := ExecFileInput
	t.Cleanup(func() { ExecFileInput = old })
	var gotName string
	var gotArgs []string
	var gotInput string
	ExecFileInput = func(_ context.Context, name string, args []string, input string, _ []string) error {
		gotName, gotArgs, gotInput = name, args, input
		return nil
	}
	if err := WriteMacOSKeychainPassword(context.Background(), "Claude Code-credentials", `us"er`, "s3cret"); err != nil {
		t.Fatal(err)
	}
	if gotName != "/usr/bin/security" || len(gotArgs) != 1 || gotArgs[0] != "-i" {
		t.Fatalf("cmd = %s %v", gotName, gotArgs)
	}
	want := "add-generic-password -U -s \"Claude Code-credentials\" -a \"us\\\"er\" -X 733363726574\n"
	if gotInput != want {
		t.Fatalf("input = %q, want %q", gotInput, want)
	}
}

// Node's execFile fails (and kills the child) once stdout passes maxBuffer.
func TestExecFileCapsStdoutLikeNodeMaxBuffer(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}
	out, err := ExecFile(context.Background(), "/bin/sh", []string{"-c", "head -c 3000000 /dev/zero"}, nil)
	if err == nil {
		t.Fatalf("expected a max-buffer error, got %d bytes", len(out))
	}
	if len(out) > MaxBuffer {
		t.Fatalf("collected %d bytes, over the %d cap", len(out), MaxBuffer)
	}
	ok, err := ExecFile(context.Background(), "/bin/sh", []string{"-c", "printf hello"}, nil)
	if err != nil || ok != "hello" {
		t.Fatalf("small output = %q, %v", ok, err)
	}
}
