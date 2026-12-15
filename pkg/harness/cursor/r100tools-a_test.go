package cursor

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS cursor-harness.test.ts "enforces the Cursor ACP agent": the brokering
// route is compared whole (method and Authorization header matcher included),
// not only host, path and transform.
func TestR100toolsaCredentialBrokeringFullRoute(t *testing.T) {
	got := CredentialBrokering(harness.Authentication{}, map[string]string{"CURSOR_API_KEY": "cursor-secret"}, map[string]string{"CURSOR_API_KEY": "sandbox-cursor-secret"}, nil)
	want := []harness.RequestTransformation{{
		Match: harness.RequestTransformationMatch{
			Host:   "api2.cursor.sh",
			Path:   &harness.StringMatcher{Exact: "/auth/exchange_user_api_key"},
			Method: []string{"POST"},
			Headers: []harness.KeyValueMatcher{{
				Key:   &harness.StringMatcher{Exact: "Authorization"},
				Value: &harness.StringMatcher{Exact: "Bearer sandbox-cursor-secret"},
			}},
		},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"Authorization": "Bearer cursor-secret"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("route = %+v, want %+v", got, want)
	}
}

// TS "applies headers to configured model request routes": the x-tenant header
// is the route's transform, for the gateway and the direct (auto) route.
// TS: packages/harness-cursor/src/cursor-harness.test.ts :: createCursor > applies headers to configured model request routes
func TestR100toolsaHeaderRoutesCarryTransformHeaders(t *testing.T) {
	headers := map[string]string{"x-tenant": "acme"}
	gateway := CredentialBrokering(harness.AuthMode(harness.AuthModeAIGateway), map[string]string{}, nil, headers)
	wantGateway := []harness.RequestTransformation{{
		Match:     harness.RequestTransformationMatch{Host: "ai-gateway.vercel.sh", Path: &harness.StringMatcher{StartsWith: "/cursor/v1"}},
		Transform: harness.RequestTransformationTransform{Headers: headers},
	}}
	if !reflect.DeepEqual(gateway, wantGateway) {
		t.Fatalf("gateway = %+v, want %+v", gateway, wantGateway)
	}
	direct := CredentialBrokering(harness.Authentication{}, map[string]string{}, nil, headers)
	wantDirect := []harness.RequestTransformation{{
		Match:     harness.RequestTransformationMatch{Host: "api2.cursor.sh"},
		Transform: harness.RequestTransformationTransform{Headers: headers},
	}}
	if !reflect.DeepEqual(direct, wantDirect) {
		t.Fatalf("direct = %+v, want %+v", direct, wantDirect)
	}
}

// TS "accepts %s auth and warns ...": exactly one warning that names the auth
// mode and CURSOR_API_KEY.
// TS: packages/harness-cursor/src/cursor-harness.test.ts :: createCursor > accepts %s auth and warns that Cursor configuration controls routing
func TestR100toolsaWarningNamesAuthModeAndCredential(t *testing.T) {
	for _, mode := range []string{harness.AuthModeDirect, harness.AuthModeAIGateway} {
		var messages []string
		orig := Warn
		Warn = func(message string) { messages = append(messages, message) }
		cfg := BuildConfig(Settings{Auth: harness.AuthMode(mode)})
		Warn = orig
		if cfg.Auth.Mode != mode || cfg.ProviderAuthentication != nil {
			t.Fatalf("mode %q: auth %+v providerAuthentication %+v", mode, cfg.Auth, cfg.ProviderAuthentication)
		}
		if len(messages) != 1 {
			t.Fatalf("mode %q: %d warnings, want 1", mode, len(messages))
		}
		if !strings.Contains(messages[0], `auth: "`+mode+`"`) || !strings.Contains(messages[0], "CURSOR_API_KEY") {
			t.Fatalf("mode %q: warning = %q", mode, messages[0])
		}
	}
}

// TS "forwards user-configurable settings": credentialForwarding is the
// supplied function (called through, since Go cannot compare funcs).
func TestR100toolsaCredentialForwardingIsForwarded(t *testing.T) {
	cfg := BuildConfig(Settings{CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
		return "ephemeral-" + o.Credential, nil
	}})
	if cfg.CredentialForwarding == nil {
		t.Fatal("CredentialForwarding not forwarded")
	}
	got, err := cfg.CredentialForwarding(context.Background(), harness.CredentialForwardingOptions{Credential: "c"})
	if err != nil || got != "ephemeral-c" {
		t.Fatalf("forwarded func returned %q, %v", got, err)
	}
}
