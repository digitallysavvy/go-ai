package provider

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/credname"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Round 117 telemetry slice: names x containers against the documented rule.
// The rule (telemetry.IsCredentialHeader doc, SerializableConfig):
//   - inside an HTTP header container (a field or key named *Headers / *Header)
//     an entry is dropped when telemetry.IsCredentialHeader says so OR the
//     provider's own name rules say so (union);
//   - outside a header container the telemetry rule does not apply (MaxTokens,
//     a "tokenizer" parameter stay);
//   - a number or a bool is a setting, never dropped by name, in any container.

func r117names() []string {
	words := []string{"token", "tokens", "secret", "password", "credential", "signature", "authorization", "key", "auth",
		"api", "apikey", "cache", "idempotency", "ratelimit", "rate-limit", "max", "budget", "count", "limit", "remaining", "ttl",
		"id", "request", "session", "x", "goog", "amz", "security", "monkey", "tokenizer", "author", "usage", "reset", "sec-websocket"}
	seps := []string{"-", "_", ""}
	var names []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, a := range words {
		add(a)
		add(strings.ToUpper(a))
		add(r117title(a))
		for _, b := range words {
			for _, sep := range seps {
				add(a + sep + b)
				add(r117title(a) + sep + r117title(b))
			}
		}
	}
	for _, p := range []string{"X-", "x_", "X", ""} {
		for _, a := range words[:12] {
			for _, b := range words[:12] {
				add(p + r117title(a) + "-" + r117title(b))
				add(p + a + b)
			}
		}
	}
	for _, n := range []string{"MaxTokens", "max_tokens", "maxTokens", "budget_tokens", "BudgetTokens", "tokenizer", "X-Credential-Id", "X-Token-Id",
		"X-Cache-Key", "X-Ratelimit-Token-Secret", "Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "api-key",
		"x-goog-api-key", "x-amz-security-token", "x-auth-token", "Sec-WebSocket-Key", "Idempotency-Key", "x-functions-key", " Authorization ", "AUTHORIZATION"} {
		add(n)
	}
	return names
}

type r117hdrStruct struct {
	Headers      map[string]string
	Header       http.Header
	ExtraHeaders map[string][]string
	AnyHeaders   map[string]interface{}
	PtrHeaders   *map[string]string
	IfaceHeaders interface{}
	NamedHeaders r117hdrMap
	IntHeaders   map[string]int
}
type r117hdrMap map[string]string

type r117plainStruct struct {
	Parameters map[string]interface{}
	Options    map[string]string
	Extra      map[string][]string
	Settings   map[string]int
	Flags      map[string]bool
}

func r117present(m map[string]interface{}, field, name string) bool {
	switch v := m[field].(type) {
	case map[string]interface{}:
		_, ok := v[name]
		return ok
	case map[string]string:
		_, ok := v[name]
		return ok
	}
	return false
}

func TestR117telemetryNamesTimesContainers(t *testing.T) {
	names := r117names()
	headerFields := []string{"Headers", "Header", "ExtraHeaders", "AnyHeaders", "PtrHeaders", "IfaceHeaders", "NamedHeaders"}
	cells := 0
	for _, n := range names {
		pm := map[string]string{n: "v1"}
		hs := r117hdrStruct{
			Headers: map[string]string{n: "v1"}, Header: http.Header{n: {"v1"}}, ExtraHeaders: map[string][]string{n: {"v1"}},
			AnyHeaders: map[string]interface{}{n: "v1"}, PtrHeaders: &pm, IfaceHeaders: map[string]string{n: "v1"}, NamedHeaders: r117hdrMap{n: "v1"}, IntHeaders: map[string]int{n: 5},
		}
		ps := r117plainStruct{Parameters: map[string]interface{}{n: "v1"}, Options: map[string]string{n: "v1"}, Extra: map[string][]string{n: {"v1"}},
			Settings: map[string]int{n: 5}, Flags: map[string]bool{n: true}}
		ho := SerializableConfig(hs)
		po := SerializableConfig(ps)
		if ho == nil || po == nil {
			t.Fatalf("%q: config dropped whole", n)
		}
		tel := telemetry.IsCredentialHeader(n)
		// the provider's own rule alone, observed in a string-list map that is no header container
		ownDrop := !r117present(po, "Options", n)
		for _, f := range headerFields {
			cells++
			gotDrop := !r117present(ho, f, n) && r117headerEntry(ho, f, n) == false
			// every header container obeys the same rule
			if tel && !gotDrop {
				t.Errorf("%s[%q]: telemetry treats the name as a credential, serialized", f, n)
			}
			if ownDrop && !gotDrop {
				t.Errorf("%s[%q]: the provider rule drops it in a plain string map, a header container serialized it", f, n)
			}
		}
		// a number or a bool is a setting: it is dropped only by the key rule that
		// applies to every map key (isSensitiveConfigField), never by the telemetry
		// rule or the word rules (MaxTokens, tokenizer, X-Credential-Id)
		cells += 3
		for _, c := range []struct {
			f string
			p bool
		}{{"Settings", r117present(po, "Settings", n)}, {"Flags", r117present(po, "Flags", n)}, {"IntHeaders", r117present(ho, "IntHeaders", n)}} {
			if !c.p && !isSensitiveConfigField(n) {
				t.Errorf("%s[%q]: a number or bool dropped by a rule that is not the key rule", c.f, n)
			}
		}
		// same entries of a header container: the union is exact against the provider's header-like rule
		for _, f := range []string{"Headers", "Header"} {
			want := tel || ownDrop || isSensitiveHeaderLikeName(compactConfigName(n), true)
			if got := !r117headerEntry(ho, f, n); got != want {
				t.Errorf("%s[%q]: dropped=%v, the union of the rules says %v", f, n, got, want)
			}
		}
	}
	t.Logf("%d names, %d cells", len(names), cells)
	_ = credname.IsCredential
	_ = reflect.TypeOf
}

// r117headerEntry reports whether the entry n of container field f is present.
func r117headerEntry(out map[string]interface{}, f, n string) bool {
	return r117present(out, f, n)
}

// Struct fields named by every generated word pair: a number or bool field
// (MaxTokens, BudgetTokens, NoAPIKey) is never dropped; a string field whose
// name credname calls a credential is never serialized.
func TestR117telemetryStructFieldNames(t *testing.T) {
	words := []string{"Token", "Tokens", "Secret", "Password", "Credential", "Key", "Auth", "Api", "API", "Max", "Budget", "Count", "Limit",
		"Session", "ID", "Id", "Connection", "String", "Dsn", "Pat", "Priv", "Private", "Sort", "Cache", "Idempotency", "Rate", "Env", "Var", "File", "Url", "URL", "No", "Is", "Has"}
	n := 0
	for _, a := range words {
		for _, b := range append([]string{""}, words...) {
			name := a + b
			if b != "" && a == b {
				continue
			}
			n++
			st := reflect.StructOf([]reflect.StructField{
				{Name: "S" + "_" + name, Type: reflect.TypeOf("")},
				{Name: name, Type: reflect.TypeOf("")},
				{Name: "I" + name, Type: reflect.TypeOf(0)},
				{Name: name + "N", Type: reflect.TypeOf(0)},
				{Name: "B" + name, Type: reflect.TypeOf(true)},
			})
			// field name for the number is the bare name too
			stN := reflect.StructOf([]reflect.StructField{{Name: name, Type: reflect.TypeOf(0)}})
			stB := reflect.StructOf([]reflect.StructField{{Name: name, Type: reflect.TypeOf(true)}})
			for _, v := range []reflect.Value{reflect.New(stN).Elem(), reflect.New(stB).Elem()} {
				if v.Field(0).Kind() == reflect.Int {
					v.Field(0).SetInt(7)
				} else {
					v.Field(0).SetBool(true)
				}
				out := SerializableConfig(v.Interface())
				if _, ok := out[name]; !ok && !isSensitiveConfigField(name) {
					t.Errorf("%T field %s dropped by a rule that is not the key rule (a number or bool is a setting)", v.Interface(), name)
				}
			}
			sv := reflect.New(stN.Field(0).Type)
			_ = sv
			ss := reflect.StructOf([]reflect.StructField{{Name: name, Type: reflect.TypeOf("")}})
			v := reflect.New(ss).Elem()
			v.Field(0).SetString("plain-value-xyz")
			out := SerializableConfig(v.Interface())
			if credname.IsCredential(name) {
				if _, ok := out[name]; ok {
					t.Errorf("string field %s: credname says credential, serialized", name)
				}
			}
			_ = st
		}
	}
	t.Logf("%d names", n)
}

func r117title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
