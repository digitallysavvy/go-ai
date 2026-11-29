package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// r105serPlacements wraps a string in the placements a config can hold it in:
// a field with a neutral name, a nested map, a list element, and a header
// value.
func r105serPlacements(s string) map[string]map[string]interface{} {
	return map[string]map[string]interface{}{
		"field":  {"Notes": s},
		"nested": {"Opts": map[string]interface{}{"note": s}},
		"list":   {"Lines": []string{"keep-me", s}},
		"map":    {"Labels": map[string]string{"note": s}},
	}
}

// r105serHolds reports whether the serialized config still holds sub.
func r105serHolds(cfg map[string]interface{}, sub string) bool {
	return strings.Contains(fmt.Sprint(SerializableConfig(cfg)), sub)
}

// Real credential forms under neutral names must not be serialized. The secret
// column is the part that must not appear in the output.
func TestR105serCredentialFormsDropped(t *testing.T) {
	for _, tc := range []struct{ value, secret string }{
		{"Authorization: Bearer abc", "abc"},
		{"Authorization: Token dg0123456789abcdef", "dg0123456789abcdef"},
		{"Authorization: Key fal0123456789abcdef:xyz", "fal0123456789abcdef"},
		{"Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{`Authorization: Digest realm="r", nonce="n", response="resp0123456789"`, "resp0123456789"},
		{`Authorization: Digest username="u", realm="r", response="resp0123456789"`, "resp0123456789"},
		{`Authorization: Digest realm="my realm", nonce="n n", response="resp0123456789"`, "resp0123456789"},
		{"Authorization: AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=host, Signature=sig0123456789", "sig0123456789"},
		{"Proxy-Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"Bearer abcdefghijklmnopqrstuvwxyzabcdef", "abcdefghijklmnopqrstuvwxyzabcdef"},
		{"Bearer abcdef123456", "abcdef123456"},
		{"Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{`Digest username="u", response="resp0123456789"`, "resp0123456789"},
		{"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request", "AKIDEXAMPLE"},
		{"X-Api-Key: tok0123456789", "tok0123456789"},
		{"x-functions-key:tok0123456789", "tok0123456789"},
		{"Ocp-Apim-Subscription-Key: tok0123456789", "tok0123456789"},
		{"API_KEY=tok0123456789", "tok0123456789"},
		{"password=tok0123456789", "tok0123456789"},
		{`password="two words here"`, "two words here"},
		{"password: hunter2", "hunter2"},
		{"token=abc", "abc"},
		{"GET /x\nAuthorization: Token dg0123456789abcdef\nAccept: */*", "dg0123456789abcdef"},
		{"user:pass@host", "pass"},
		{"//user:pass@host/path", "pass"},
		{"postgres://user:pass@host:5432/db", "pass"},
		{"docs: https://user:pass@host/x", "pass"},
		{"https://a.com https://u:secret1@b.com/x", "secret1"},
		{"see https://a.com/x and https://u:secret1@b.com/y?z=1, ok", "secret1"},
		{"https://a.com,https://u:secret1@b.com/x", "secret1"},
		{"https://a.com;https://u:secret1@b.com/x", "secret1"},
		{"https://a.com/r?to=https://u:secret1@b.com/x&q=1", "secret1"},
		{"https://user%40x:p%40ss@host/x", "p%40ss"},
		{"see https://host/x?api_key=abcdef0123 now", "abcdef0123"},
		{"https://a.com/r?to=https://b.com/x&token=abcdef0123", "abcdef0123"},
		{"https://a.com/r?to=https://b.com/x?key=abcdef0123", "abcdef0123"},
		{"https://h/x#access_token=abcdef0123", "abcdef0123"},
		{"https://h/x;token=abcdef0123/y", "abcdef0123"},
		{"MyBot/1.0 (+https://user:pass@example.com/bot)", "pass"},
		{"see https://u:pw12@[::1/x now", "pw12"},
	} {
		for place, cfg := range r105serPlacements(tc.value) {
			if r105serHolds(cfg, tc.secret) {
				t.Errorf("%q in %s leaked %q: %v", tc.value, place, tc.secret, SerializableConfig(cfg))
			}
		}
	}
}

// Credential-named fields, header names and map keys, in every case and
// separator style, with a value that is not a secret shape.
func TestR105serCredentialNamesDropped(t *testing.T) {
	const val = "abcDEF123456xyz"
	always := []string{"Authorization", "authorization", "X-Api-Key", "api-key", "api_key", "apiKey", "API-KEY", "APIKey", "x-functions-key",
		"Ocp-Apim-Subscription-Key", "clientSecret", "private_key", "apikey", "authKey", "accessKey", "subscriptionKey", "masterKey",
		"secretKey", "functionKey", "hostKey", "adminKey", "xi-api-key", "x-goog-api-key", "Token", "X-Key", "X-Amz-Security-Token",
		"licenseKey", "password", "Cookie", "sig"}
	for _, name := range always {
		for place, cfg := range map[string]map[string]interface{}{
			"top":     {name: val},
			"nested":  {"Opts": map[string]interface{}{name: val}},
			"headers": {"Headers": map[string]string{name: val}},
			"labels":  {"Labels": map[string]string{name: val}},
			"query":   {"URL": "https://h/x?" + name + "=" + val},
			"struct":  {"Headers": []map[string]string{{"name": name, "value": val}}},
		} {
			if r105serHolds(cfg, val) {
				t.Errorf("name %q in %s leaked: %v", name, place, SerializableConfig(cfg))
			}
		}
	}
	// Inside a container called headers / query / params every name ending in
	// key counts; the provider-specific ones are real placements (Google
	// ?key=, fal Key, Deepgram Token).
	for _, name := range []string{"key", "Key", "sessionKey", "sortKey", "x-custom-key"} {
		for _, container := range []string{"Headers", "Query", "Params"} {
			cfg := map[string]interface{}{container: map[string]string{name: val}}
			if r105serHolds(cfg, val) {
				t.Errorf("%q in %s leaked", name, container)
			}
		}
	}
	for _, q := range []string{"https://h/x?key=" + val, "/v1/models?key=" + val + "&alt=sse"} {
		if r105serHolds(map[string]interface{}{"URL": q}, val) {
			t.Errorf("query %q leaked", q)
		}
	}
}

// The ordinary values of earlier rounds survive.
func TestR105serOrdinaryValuesSurvive(t *testing.T) {
	long := "data:image/png;base64," + strings.Repeat("iVBORw0KGgoAAAANSUhEUgAA", 5000)
	for _, v := range []string{
		"Basic plan", "Basic subscription", "Bearer of good news", "Digest weekly", "Password: at least 8 characters", "auth: none",
		"Authorization: required", "Token: budget exceeded", "Task: write tests", "note: key=value", "mode=fast", "sortKey=name",
		"foo: bar, baz: qux", "10:30@home", "a:b@c", "12:30:45", "region=us-east-1", "region: us-east-1", `C:\Users\me\file.txt`,
		"ft:gpt-4o:org::id", "us.anthropic.claude-v2:0",
		"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-3-sonnet-20240229-v1:0",
		"http://localhost:8080/v1/chat", "https://api.example.com:8443/v1/models", "http://[::1]:8080/",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
		"Acme support bot (https://example.com/bot, contact team@example.com)", "see https://example.com/docs or mail team@example.com",
		"mail me@example.com https://example.com/x", "https://example.com/@handle", "docs: https://example.com",
		`{"a": "b", "c": 1}`, `^[a-z0-9]+@[a-z]+\.com$`, `^(?:https?://)?[\w.-]+:\d+/`, "//host/path", "https://a.com,https://b.com/x",
		"https://a.com/r?to=https://b.com/x&q=1", "Password: see https://example.com/docs", long,
	} {
		for place, cfg := range r105serPlacements(v) {
			out := fmt.Sprint(SerializableConfig(cfg))
			if place == "list" || place == "map" || place == "nested" || place == "field" {
				if !strings.Contains(out, v) && len(v) < 200 {
					t.Errorf("%q dropped in %s: %s", v, place, out)
				}
			}
		}
	}
	if got := SerializableConfig(map[string]interface{}{"Headers": map[string]string{"User-Agent": "Acme support bot (https://example.com/bot, contact team@example.com)"}}); got == nil {
		t.Error("User-Agent header dropped")
	}
}

// The in-place URL strip leaves the rest of the string byte-identical.
func TestR105serURLStripInPlace(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"see https://u:p@host/x now", "see https://host/x now"},
		{"a  https://u:p@h/x?b=1,  and (https://q:w@i/y).\nnext\tline", "a  https://h/x?b=1,  and (https://i/y).\nnext\tline"},
		{"https://a.com,https://u:p@b.com/x", "https://a.com,https://b.com/x"},
		{"https://a.com/r?to=https://u:p@b.com/x&q=1", "https://a.com/r?to=https://b.com/x&q=1"},
		{"x https://h/p?token=abcdef0123&k=v y", "x https://h/p?k=v y"},
	} {
		got, ok := stripConfigURLs(tc.in)
		if !ok || got != tc.want {
			t.Errorf("stripConfigURLs(%q) = %q, %v; want %q", tc.in, got, ok, tc.want)
		}
	}
	// A malformed URL neither panics nor loops, and a string without
	// credentials comes back unchanged.
	for _, s := range []string{"://", "a://", "https://", "https://%zz/", "x:// y:// z://", "https://[::1", "h://@", strings.Repeat("a://", 1000)} {
		got, ok := stripConfigURLs(s)
		if ok && got != s && !strings.Contains(s, "@") {
			t.Errorf("stripConfigURLs(%q) changed to %q", s, got)
		}
	}
}

// Many "://" in one long string cost linear time.
func TestR105serURLStripLinear(t *testing.T) {
	cost := func(n int) time.Duration {
		s := strings.Repeat("a://b https://u:p@h/x?a=1,", n)
		start := time.Now()
		for i := 0; i < 2; i++ {
			SerializableConfig(map[string]interface{}{"Notes": s})
		}
		return time.Since(start)
	}
	cost(200) // warm up
	small, large := cost(1500), cost(12000)
	// 8x the input must stay far below the 64x of a quadratic walk.
	if large > 24*small+300*time.Millisecond {
		t.Errorf("walk is not linear: %v for 1500, %v for 12000", small, large)
	}
}

type r105serNeutral struct {
	Auth       string  `json:"authMode"`
	AuthType   *string `json:"authType,omitempty"`
	AuthSch    string  `json:"authScheme"`
	AuthMeth   string  `json:"authMethod"`
	AuthEndpt  string  `json:"authUrl"`
	AuthorName string  `json:"author"`
	AuthMode   string
}

type r105serCredentialFields struct {
	Auth    string `json:"authToken"`
	AuthA   string `json:"auth"`
	AuthB   string `json:"authorization"`
	AuthC   string `json:"authKey"`
	Token   string `json:"t"`
	AuthTok string
}

// A struct field and a map key of the same spelling are judged the same way:
// the neutral auth names are kept in both forms, the credential ones dropped.
func TestR105serStructFieldMatchesMapKey(t *testing.T) {
	ty := "x"
	got := SerializableConfig(r105serNeutral{"a", &ty, "a", "a", "a", "a", "a"})
	for _, k := range []string{"authMode", "authType", "authScheme", "authMethod", "authUrl", "author", "AuthMode"} {
		if _, ok := got[k]; !ok {
			t.Errorf("struct field %q dropped: %v", k, got)
		}
		if k == "AuthMode" {
			continue
		}
		if m := SerializableConfig(map[string]interface{}{k: "a"}); m[k] == nil {
			t.Errorf("map key %q dropped", k)
		}
	}
	const val = "r105serval0123"
	cred := SerializableConfig(r105serCredentialFields{val, val, val, val, val, val})
	if len(cred) != 0 {
		t.Errorf("credential fields serialized: %v", cred)
	}
	for _, k := range []string{"authToken", "auth", "authorization", "authKey"} {
		if m := SerializableConfig(map[string]interface{}{k: val}); len(m) != 0 {
			t.Errorf("map key %q serialized", k)
		}
	}
}
