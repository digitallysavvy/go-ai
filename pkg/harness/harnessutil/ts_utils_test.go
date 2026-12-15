package harnessutil

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS: packages/harness/src/utils/os.test.ts :: OS utilities > identifies macOS
func TestTSOSIdentifiesMacOS(t *testing.T) {
	if !IsMacOS("darwin") || IsMacOS("linux") || IsMacOS("win32") {
		t.Fatal("IsMacOS matrix")
	}
}

// TS: packages/harness/src/utils/os.test.ts :: OS utilities > identifies Linux
func TestTSOSIdentifiesLinux(t *testing.T) {
	if IsLinux("darwin") || !IsLinux("linux") || IsLinux("win32") {
		t.Fatal("IsLinux matrix")
	}
}

// TS: packages/harness/src/utils/os.test.ts :: OS utilities > identifies Windows
func TestTSOSIdentifiesWindows(t *testing.T) {
	if IsWindows("darwin") || IsWindows("linux") || !IsWindows("win32") {
		t.Fatal("IsWindows matrix")
	}
}

// TS: packages/harness/src/utils/authentication-environment.test.ts :: isHarnessAuthenticationEnvironment > recognizes flat string records
func TestTSIsAuthenticationEnvironmentRecognizesFlatStringRecords(t *testing.T) {
	if !IsAuthenticationEnvironment(harness.AuthEnvironment(map[string]string{})) {
		t.Fatal("an empty record must be recognized")
	}
	if !IsAuthenticationEnvironment(harness.AuthEnvironment(map[string]string{
		"AI_GATEWAY_API_KEY": "gateway-key", "AI_GATEWAY_BASE_URL": "https://gateway.example",
	})) {
		t.Fatal("a flat string record must be recognized")
	}
}

// TS: packages/harness/src/utils/authentication-environment.test.ts :: isHarnessAuthenticationEnvironment > returns false for authentication modes and missing values
// Go idiom: `undefined` is the zero Authentication.
func TestTSIsAuthenticationEnvironmentFalseForModesAndMissingValues(t *testing.T) {
	if IsAuthenticationEnvironment(harness.AuthMode("auto")) || IsAuthenticationEnvironment(harness.Authentication{}) {
		t.Fatal("modes and the zero value must not be environments")
	}
}
