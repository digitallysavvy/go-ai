package gateway

import "testing"

type r110provfixOpts struct{ A string }

func TestR110provfixWireProviderOptionsAbsentMembers(t *testing.T) {
	if got := gatewayWireProviderOptions(nil); got != nil {
		t.Fatalf("nil map = %v, want nil", got)
	}
	// A caller's own empty map is sent as {}.
	if got := gatewayWireProviderOptions(map[string]interface{}{}); got == nil || len(got) != 0 {
		t.Fatalf("empty map = %#v, want an empty non-nil map", got)
	}
	for name, v := range map[string]interface{}{
		"typedNilPtr":     (*r110provfixOpts)(nil),
		"typedNilGateway": (*GatewayProviderOptions)(nil),
		"nilMap":          map[string]interface{}(nil),
		"nilSlice":        []string(nil),
	} {
		if got := gatewayWireProviderOptions(map[string]interface{}{"gateway": v}); got != nil {
			t.Errorf("%s: got %#v, want nil (no providerOptions)", name, got)
		}
	}
	got := gatewayWireProviderOptions(map[string]interface{}{"gateway": (*r110provfixOpts)(nil), "openai": map[string]interface{}{"a": 1}})
	if len(got) != 1 || got["openai"] == nil {
		t.Fatalf("mixed = %#v, want only the openai member", got)
	}
}
