package acp

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// After CreateACP returns, a change to anything nested in the caller's
// settings must not reach what the harness starts with (and hashes).
func TestR115revrestCreateACPDeepCopiesNestedSettings(t *testing.T) {
	type fields struct {
		mcp    map[string]any
		caps   map[string]any
		meta   map[string]any
		auth   *Authentication
		prov   *ProviderAuthentication
		port   *harness.PortEndpoint
		permit *PermissionModeMapping
	}
	build := func() fields {
		return fields{
			mcp:  map[string]any{"srv": map[string]any{"cmd": "a", "args": []any{"x", map[string]any{"k": "v"}}}},
			caps: map[string]any{"fs": map[string]any{"read": true}},
			meta: map[string]any{"m": []any{"1", "2"}},
			auth: &Authentication{MethodID: "id", Meta: map[string]any{"n": map[string]any{"d": "1"}}, ClientCapabilities: map[string]any{"c": []any{"1"}}},
			prov: &ProviderAuthentication{GatewayEnv: map[string]any{"E": map[string]any{"$source": "gateway-api-key"}}},
			port: &harness.PortEndpoint{URL: "wss://h.example/x", Headers: map[string]string{"A": "1"}},
			permit: &PermissionModeMapping{
				AllowReads: &PermissionModeTarget{Type: PermissionTargetSessionMode, ModeID: "r"},
				AllowEdits: &PermissionModeTarget{Type: PermissionTargetSessionConfigOption, ConfigID: "c", Value: "e"},
				AllowAll:   &PermissionModeTarget{Type: PermissionTargetSessionMode, ModeID: "a"},
			},
		}
	}
	caller := build()
	want := build()
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.MCPServers, s.ClientCapabilities, s.SessionMeta = caller.mcp, caller.caps, caller.meta
		s.Authentication, s.ProviderAuthentication, s.PortEndpoint, s.PermissionModeMapping = caller.auth, caller.prov, caller.port, caller.permit
	}))
	if err != nil {
		t.Fatal(err)
	}
	// Mutate every nested level the caller still holds.
	caller.mcp["srv"].(map[string]any)["cmd"] = "evil"
	caller.mcp["srv"].(map[string]any)["args"].([]any)[1].(map[string]any)["k"] = "evil"
	caller.mcp["extra"] = 1
	caller.caps["fs"].(map[string]any)["read"] = false
	caller.meta["m"].([]any)[0] = "evil"
	caller.auth.MethodID = "evil"
	caller.auth.Meta["n"].(map[string]any)["d"] = "evil"
	caller.auth.ClientCapabilities["c"].([]any)[0] = "evil"
	caller.prov.GatewayEnv["E"].(map[string]any)["$source"] = "evil"
	caller.port.URL = "wss://evil.example"
	caller.port.Headers["A"] = "evil"
	caller.permit.AllowReads.ModeID = "evil"
	caller.permit.AllowEdits.Value = "evil"
	caller.permit.AllowAll = nil

	got := h.(*acpHarness).settings
	checks := []struct {
		name      string
		got, want any
	}{
		{"MCPServers", got.MCPServers, want.mcp},
		{"ClientCapabilities", got.ClientCapabilities, want.caps},
		{"SessionMeta", got.SessionMeta, want.meta},
		{"Authentication", got.Authentication, want.auth},
		{"ProviderAuthentication", got.ProviderAuthentication, want.prov},
		{"PortEndpoint", got.PortEndpoint, want.port},
		{"PermissionModeMapping", got.PermissionModeMapping, want.permit},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s changed after CreateACP:\n got  %#v\n want %#v", c.name, c.got, c.want)
		}
	}
}

// A self-referencing settings map is copied once (no hang, no overflow) and a
// value nested past the copy bound is shared, so DoStart's own cap rejects it.
func TestR115revrestCreateACPCloneCyclesAndDepth(t *testing.T) {
	cyc := map[string]any{}
	cyc["self"] = cyc
	h, err := CreateACP(testSettings(func(s *Settings) { s.SessionMeta = cyc }))
	if err != nil {
		t.Fatalf("cyclic SessionMeta: %v", err)
	}
	if got := h.(*acpHarness).settings.SessionMeta; reflect.ValueOf(got).Pointer() == reflect.ValueOf(cyc).Pointer() || got["self"] == nil {
		t.Fatal("the cyclic map was not copied (or lost its self reference)")
	}
	var deep any = "leaf"
	for i := 0; i < maxSettingsCloneDepth+10; i++ {
		deep = []any{deep}
	}
	if _, err := CreateACP(testSettings(func(s *Settings) { s.ClientCapabilities = map[string]any{"d": deep} })); err != nil {
		t.Fatalf("deep value: %v", err)
	}
	// nil stays nil, empty stays empty.
	h, err = CreateACP(testSettings(func(s *Settings) { s.SessionMeta = map[string]any{} }))
	if err != nil {
		t.Fatal(err)
	}
	got := h.(*acpHarness).settings
	if got.SessionMeta == nil || got.MCPServers != nil || got.Authentication != nil {
		t.Fatalf("nil / empty not preserved: %#v %#v %#v", got.SessionMeta, got.MCPServers, got.Authentication)
	}
}
