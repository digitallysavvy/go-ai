package telemetry

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

var r115redactCredentialHeaders = []string{"Authorization", "authorization", "PROXY-AUTHORIZATION", "Cookie", "Set-Cookie", "X-Api-Key", "api-key",
	"X-Goog-Api-Key", "X-Amz-Security-Token", "X-Auth-Token", "X-Access-Token", "Refresh-Token", "X-Client-Secret", "X-Password", "X-Credentials",
	"X-Amz-Signature", "X-Functions-Key", "Some_Key", "x-vendor-apikey", "Openai-Api-Key"}

var r115redactOrdinaryHeaders = []string{"Content-Type", "User-Agent", "Accept", "X-Request-Id", "OpenAI-Organization", "Retry-After", "X-Trace-Id",
	"Content-Length", "X-Idempotency-Key", "Idempotency-Key", "X-Forwarded-For", "Cache-Control", "Keyboard", "X-Monkey-Id"}

func TestR115redactIsCredentialHeader(t *testing.T) {
	for _, n := range r115redactCredentialHeaders {
		if !IsCredentialHeader(n) {
			t.Errorf("%q not a credential header", n)
		}
	}
	for _, n := range r115redactOrdinaryHeaders {
		if IsCredentialHeader(n) {
			t.Errorf("%q is a credential header", n)
		}
	}
}

// Marker in every credential header (a different name each) and ordinary
// headers beside them: no sink (legacy spans, GenAI spans with Headers on,
// integrations, subscribers, request / response metadata, provider error
// response headers) gets a marker; every ordinary header arrives unchanged
// at the subscriber and the integration.
func TestR115redactHeadersSinks(t *testing.T) {
	headers := map[string]string{}
	for i, n := range r115redactCredentialHeaders {
		headers[n] = fmt.Sprintf("%s-%d", r115redactMarker, i)
	}
	ordinary := map[string]string{}
	for i, n := range r115redactOrdinaryHeaders {
		v := fmt.Sprintf("ordinary-value-%d", i)
		headers[n], ordinary[n] = v, v
	}
	spans, integ, diag := r115redactFlow(t, "r115headers", r115redactInput{Headers: headers})
	for name, text := range map[string]string{"spans": spans, "integration": integ, "subscriber": diag} {
		if r115redactHas(text) {
			t.Errorf("%s: a credential header value reached the sink", name)
		}
	}
	for n, v := range ordinary {
		if !r115redactHasText(integ, v) || !r115redactHasText(diag, v) {
			t.Errorf("ordinary header %s=%s missing from integration/subscriber", n, v)
		}
	}
	if !r115redactHasText(spans, "ai.request.headers.Content-Type=ordinary-value-0") {
		t.Errorf("ordinary header attribute missing from spans")
	}
	if !r115redactHasText(spans, "ai.request.headers.Authorization=[redacted]") {
		t.Errorf("credential header attribute should keep its name with a redacted value")
	}
}

func TestR115redactHeaderMapKinds(t *testing.T) {
	h := http.Header{"Authorization": {"Bearer " + r115redactMarker}, "Content-Type": {"x"}}
	got, ok := redactHeaderMap(reflect.ValueOf(h))
	out := got.Interface().(http.Header)
	if !ok || out["Authorization"][0] != "[redacted]" || out["Content-Type"][0] != "x" || h["Authorization"][0] == "[redacted]" {
		t.Errorf("http.Header: %v changed=%v input=%v", out, ok, h)
	}
	m := map[string]interface{}{"Cookie": []string{"a=" + r115redactMarker}, "X": 1}
	got, ok = redactHeaderMap(reflect.ValueOf(m))
	if !ok || got.Interface().(map[string]interface{})["Cookie"] != "[redacted]" {
		t.Errorf("interface map: %v", got)
	}
	if _, ok := redactHeaderMap(reflect.ValueOf(map[string]string{"A": "b"})); ok {
		t.Errorf("ordinary map changed")
	}
}
