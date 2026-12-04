package provider

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Round 117 telemetry slice: the config sanitiser (SerializableConfig) is a
// non-telemetry walk over caller Go values that filters. The same generated
// holders (84 embedding chains per key, wrapped by pointers, lists, arrays and
// maps) carry a credential under a credential name: it must not reach the
// output, the non-credential members must, and the caller's value must be
// untouched.

const r117telKeep = "keepme-117"
const r117Secret = "R117-SECRET-credential-abcdef0123456789"

type r117telRoot struct {
	name  string
	v     any
	empty bool
}

type r117inner struct {
	APIKey      string `json:"apiKey"`
	AccessToken string
	Name        string `json:"name"`
	MaxTokens   int
	Nested      map[string]any
}

func r117build() []any {
	mk := func() r117inner {
		return r117inner{APIKey: r117Secret, AccessToken: r117Secret, Name: r117telKeep, MaxTokens: 9,
			Nested: map[string]any{"password": r117Secret, "client_secret": r117Secret, "keep": r117telKeep}}
	}
	m := func() map[string]any {
		return map[string]any{"apiKey": r117Secret, "api_key": r117Secret, "name": r117telKeep, "headers": map[string]any{"Authorization": "Bearer " + r117Secret, "X-Keep": r117telKeep}}
	}
	return []any{mk(), &[]r117inner{mk()}, m()}
}

func TestR117telemetryConfigHolders(t *testing.T) {
	// builders so the caller's value can be rebuilt for the unchanged check
	type builder func() []r117telRoot
	var builders []builder
	for i := range r117build() {
		i := i
		builders = append(builders,
			func() []r117telRoot { return r117telChains_tools(r117build()[i]) },
			func() []r117telRoot { return r117telChains_byok(r117build()[i]) })
	}
	wraps := []func(v any) any{
		func(v any) any { return v },
		func(v any) any { return &v },
		func(v any) any { return []any{v} },
		func(v any) any { return map[string]any{"cfg": v} },
		func(v any) any { return struct{ Cfg any }{v} },
		func(v any) any { return &struct{ Cfg *any }{&v} },
	}
	runs, kept, dropped := 0, 0, 0
	for bi, b := range builders {
		n := len(b())
		for ri := 0; ri < n; ri++ {
			for wi, w := range wraps {
				cfg := w(b()[ri].v)
				ref := w(b()[ri].v)
				name := b()[ri].name
				var out map[string]interface{}
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("builder %d %s wrap %d: panic %v", bi, name, wi, r)
						}
					}()
					out = SerializableConfig(cfg)
				}()
				runs++
				if !reflect.DeepEqual(cfg, ref) {
					t.Errorf("builder %d %s wrap %d: the caller's value was modified", bi, name, wi)
				}
				enc, _ := json.Marshal(out)
				if strings.Contains(string(enc), r117telKeep) {
					kept++
				} else {
					dropped++
					// the value itself (no wrapper) keeps its non-credential members
					if wi == 0 && !strings.HasSuffix(name, "/nil") {
						t.Errorf("builder %d %s: the non-credential members are gone: %s", bi, name, enc)
					}
				}
				if strings.Contains(string(enc), r117Secret) {
					t.Errorf("builder %d %s wrap %d: credential serialized: %s", bi, name, wi, enc)
				}
			}
		}
	}
	if kept < 2000 {
		t.Errorf("only %d runs kept the non-credential members", kept)
	}
	t.Logf("%d runs, %d kept the non-credential members, %d did not", runs, kept, dropped)
}
