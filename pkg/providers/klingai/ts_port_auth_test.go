package klingai

import (
	"encoding/json"
	"strings"
	"testing"
)

func tpIss(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts", len(parts))
	}
	raw, err := base64urlDecode(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	iss, _ := payload["iss"].(string)
	return iss
}

// TS: packages/klingai/src/klingai-auth.test.ts :: generateKlingAIAuthToken > should load access key from environment variable
func TestTSPortAuthLoadsAccessKeyFromEnv(t *testing.T) {
	t.Setenv("KLINGAI_ACCESS_KEY", "env-access-key")
	t.Setenv("KLINGAI_SECRET_KEY", "")
	token, err := generateJWTToken("", "test-sk")
	if err != nil {
		t.Fatal(err)
	}
	if got := tpIss(t, token); got != "env-access-key" {
		t.Fatalf("iss = %q", got)
	}
}

// TS: packages/klingai/src/klingai-auth.test.ts :: generateKlingAIAuthToken > should prefer explicit accessKey over environment variable
func TestTSPortAuthPrefersExplicitAccessKey(t *testing.T) {
	t.Setenv("KLINGAI_ACCESS_KEY", "env-access-key")
	t.Setenv("KLINGAI_SECRET_KEY", "")
	token, err := generateJWTToken("explicit-access-key", "test-sk")
	if err != nil {
		t.Fatal(err)
	}
	if got := tpIss(t, token); got != "explicit-access-key" {
		t.Fatalf("iss = %q", got)
	}
}
