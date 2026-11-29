package acp

import (
	"context"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// r106rtResolveRef is resolveProfileValue at 4f4eb4625 (before the guard).
func r106rtResolveRef(value any, gw gatewayValues) any {
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = r106rtResolveRef(item, gw)
		}
		return out
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = item
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = item
		}
		return out
	case map[string]any:
		if source, ok := v["$source"].(string); ok {
			prefix, _ := v["prefix"].(string)
			suffix, _ := v["suffix"].(string)
			resolved := prefix + resolveProfileSource(source, gw)
			if ensure, ok := v["ensureSuffix"].(string); ok {
				normalized := trailingSlashes.ReplaceAllString(resolved, "")
				if strings.HasSuffix(normalized, ensure) {
					return normalized
				}
				return normalized + ensure
			}
			return resolved + suffix
		}
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = r106rtResolveRef(item, gw)
		}
		return out
	}
	return value
}

// r106rtCredentialRef is containsProviderCredential at 4f4eb4625.
func r106rtCredentialRef(value any) bool {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if r106rtCredentialRef(item) {
				return true
			}
		}
	case map[string]any:
		if source, ok := v["$source"]; ok {
			return source == "gateway-api-key" || source == "gateway-authorization"
		}
		for _, item := range v {
			if r106rtCredentialRef(item) {
				return true
			}
		}
	}
	return false
}

func TestR106rtProfileWalkersDifferential(t *testing.T) {
	gw := gatewayValues{APIKey: "k", BaseURL: "https://x/", ClientAppName: "n", ClientAppVersion: "1"}
	credHits := 0
	for seed := int64(0); seed < 600; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v := g.value(5)
		profile := map[string]any{
			"v":    v,
			"list": []string{"a", "b"},
			"strs": map[string]string{"k": "v"},
			"src":  map[string]any{"$source": "gateway-base-url", "ensureSuffix": "/v1"},
			"s":    "plain",
			"n":    3.5,
			"nil":  nil,
			"nm":   map[string]any(nil),
		}
		if got, want := resolveProfileValue(profile, gw), r106rtResolveRef(profile, gw); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: resolveProfileValue differs\n got  %#v\n want %#v", seed, got, want)
		}
		for k, item := range profile {
			got, want := containsProviderCredential(item), r106rtCredentialRef(item)
			if got != want {
				t.Fatalf("seed %d key %s: containsProviderCredential = %v, was %v", seed, k, got, want)
			}
			if want {
				credHits++
			}
		}
		if got, want := containsProviderCredential(profile), r106rtCredentialRef(profile); got != want {
			t.Fatalf("seed %d: whole profile: got %v want %v", seed, got, want)
		}
	}
	if credHits == 0 {
		t.Fatal("generator never produced a credential: the differential proves nothing")
	}
}

// A shared sub-profile is resolved at every place it appears, and a shared
// credential-bearing value is found through either path.
func TestR106rtProfileSharedValue(t *testing.T) {
	gw := gatewayValues{APIKey: "key"}
	shared := map[string]any{"$source": "gateway-api-key"}
	profile := map[string]any{"A": shared, "B": []any{shared, shared}}
	env, err := resolveLaunchEnvironment(profile, gw)
	if err != nil {
		t.Fatal(err)
	}
	if env["A"] != "key" || env["B"] != `["key","key"]` {
		t.Fatalf("env = %#v", env)
	}
	if !containsProviderCredential(profile["B"]) || !containsProviderCredential(profile["A"]) {
		t.Fatal("shared credential not found")
	}
	// Siblings after a finished walk of the same value are not cycles.
	if containsProviderCredential(map[string]any{"x": []any{map[string]any{"y": 1}}, "z": []any{map[string]any{"y": 1}}}) {
		t.Fatal("false credential")
	}
}

// r106rtGen builds a random acyclic JSON-like value. A pool of earlier
// containers is reused so some sub-values are shared (same map or slice
// reachable twice, never a cycle).
type r106rtGen struct {
	r    *rand.Rand
	pool []interface{}
}

func (g *r106rtGen) value(depth int) interface{} {
	n := g.r.Intn(12)
	if depth <= 0 && n > 5 {
		n = g.r.Intn(6)
	}
	switch n {
	case 0:
		return nil
	case 1:
		return g.str()
	case 2:
		return float64(g.r.Intn(100)) / 4
	case 3:
		return g.r.Intn(2) == 0
	case 4:
		return g.str()
	case 5:
		return g.str()
	case 6, 7:
		m := map[string]interface{}{}
		for i, c := 0, g.r.Intn(5); i < c; i++ {
			m[g.key()] = g.value(depth - 1)
		}
		g.pool = append(g.pool, m)
		return m
	case 8, 9:
		s := make([]interface{}, g.r.Intn(5))
		for i := range s {
			s[i] = g.value(depth - 1)
		}
		g.pool = append(g.pool, s)
		return s
	default:
		if len(g.pool) > 0 {
			return g.pool[g.r.Intn(len(g.pool))]
		}
		return g.str()
	}
}

func (g *r106rtGen) key() string {
	keys := []string{"a", "b", "type", "value", "$ref", "properties", "items", "$source", "0", "1", "10", "z", "x-mcp-header"}
	return keys[g.r.Intn(len(keys))]
}

func (g *r106rtGen) str() string {
	strs := []string{"", "x", "/work/dir/file.txt", "/work/dir", "a,b", "gateway-api-key", "héllo", "1", "string", "object", "$ref"}
	return strs[g.r.Intn(len(strs))]
}

// A self-referencing setting makes DoStart return an error. The identity
// digests encode these values canonically and that encoding panicked.
func TestR106rtDoStartRejectsSelfReferencingSettings(t *testing.T) {
	cyc := func() map[string]any {
		m := map[string]any{"a": 1}
		m["self"] = m
		return m
	}
	for name, mut := range map[string]func(*Settings){
		"providerAuthentication": func(s *Settings) { s.ProviderAuthentication = &ProviderAuthentication{GatewayEnv: cyc()} },
		"clientCapabilities":     func(s *Settings) { s.ClientCapabilities = cyc() },
		"mcpServers":             func(s *Settings) { s.MCPServers = cyc() },
		"sessionMeta":            func(s *Settings) { s.SessionMeta = cyc() },
	} {
		h, err := CreateACP(testSettings(mut))
		if err != nil {
			t.Fatalf("%s: CreateACP: %v", name, err)
		}
		sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s", SessionWorkDir: "/w"})
		if err == nil || !strings.Contains(err.Error(), "reference cycle") || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: DoStart = %v, %v; want a reference cycle error", name, sess, err)
		}
	}
	// Shared, acyclic settings still start (the error must not appear).
	shared := map[string]any{"k": 1}
	if err := rejectCyclicSettings(Settings{ClientCapabilities: map[string]any{"a": shared, "b": shared}, SessionMeta: map[string]any{"a": shared}}); err != nil {
		t.Fatalf("shared value rejected: %v", err)
	}
}
