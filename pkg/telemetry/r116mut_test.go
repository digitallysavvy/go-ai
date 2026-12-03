package telemetry

import (
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Each count / limit / identifier exemption of the credential header rule
// holds on its own: the name mentions a token or key word but is not secret.
// Kills redact_headers.go isCountOrLimitHeader `||` -> `&&`.
func TestR116mutCountOrLimitExemptionsAreIndependent(t *testing.T) {
	for _, n := range []string{"x-ratelimit-token", "x-rate-limit-token", "x_rate_limit_token", "x-idempotency-key", "x-cache-key",
		"sec-websocket-key", "sec-websocket-protocol-key", "x-tokens", "x-token-count", "x-token-ttl", "x-token-limit", "x-token-remaining", "x-token-reset", "x-token-usage"} {
		if IsCredentialHeader(n) {
			t.Errorf("%q must stay visible", n)
		}
	}
	for _, n := range []string{"x-my-token", "x-token-value", "x-token", "x-sec-websocket-key", "x-limit-key", "x-count-token"} {
		if !IsCredentialHeader(n) {
			t.Errorf("%q must be redacted", n)
		}
	}
}

type r116mutHeaderValue string

// redactHeaderMap leaves everything that is not a string-keyed non-nil map
// alone (no panic), and redacts values of every header value type.
// Kills redact_headers.go redactHeaderMap guard / `||` mutants and
// redactedHeaderValue's string case.
func TestR116mutRedactHeaderMap(t *testing.T) {
	var nilMap map[string]string
	for name, v := range map[string]reflect.Value{
		"invalid": {}, "string": reflect.ValueOf("Authorization"), "nil map": reflect.ValueOf(nilMap),
		"int keys": reflect.ValueOf(map[int]string{1: "secret"}), "nil interface map": reflect.ValueOf(map[string]interface{}(nil)),
	} {
		out, changed := redactHeaderMap(v)
		if changed || out.IsValid() != v.IsValid() {
			t.Errorf("%s: changed %v", name, changed)
		}
	}
	out, changed := redactHeaderMap(reflect.ValueOf(map[string]r116mutHeaderValue{"Authorization": "s3cret", "Accept": "x"}))
	got := out.Interface().(map[string]r116mutHeaderValue)
	if !changed || got["Authorization"] != redactedToolValue || got["Accept"] != "x" {
		t.Errorf("named string values: %v", got)
	}
	out, _ = redactHeaderMap(reflect.ValueOf(map[string][]string{"Set-Cookie": {"a", "b"}}))
	if got := out.Interface().(map[string][]string)["Set-Cookie"]; !reflect.DeepEqual(got, []string{redactedToolValue}) {
		t.Errorf("list: %v", got)
	}
	out, _ = redactHeaderMap(reflect.ValueOf(map[string]interface{}{"X-Api-Key": 42}))
	if got := out.Interface().(map[string]interface{})["X-Api-Key"]; got != redactedToolValue {
		t.Errorf("interface: %v", got)
	}
	in := map[string]string{"Authorization": "s3cret"}
	redactHeaderMap(reflect.ValueOf(in))
	if in["Authorization"] != "s3cret" {
		t.Error("input modified")
	}
}

func TestR116mutRedactProviderErrorHeadersNil(t *testing.T) {
	if p, ok := redactProviderErrorHeaders(nil); p != nil || ok {
		t.Fatalf("%v %v", p, ok)
	}
	e := &providererrors.ProviderError{ResponseHeaders: map[string]string{"Set-Cookie": "sid=1", "Accept": "x"}}
	p, ok := redactProviderErrorHeaders(e)
	if !ok || p.ResponseHeaders["Set-Cookie"] != redactedToolValue || e.ResponseHeaders["Set-Cookie"] != "sid=1" {
		t.Fatalf("%v %v", p, ok)
	}
}
