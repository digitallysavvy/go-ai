package telemetry

import (
	"reflect"
	"testing"
)

// Ports of packages/ai/src/telemetry/telemetry-registry.test.ts.
//
// TS keeps the registry on globalThis and resets it with
// `globalThis.AI_SDK_TELEMETRY_INTEGRATIONS = undefined`; Go resets it with
// ClearTelemetryIntegrations. The registry is read through snapshot() (TS
// getGlobalTelemetryIntegrations). TS compares integrations with toEqual (deep
// equality); Go compares the pointers, which is the stricter check.

type v060c4RegistryIntegration struct {
	NoopTelemetryIntegration
	name string
}

func v060c4ResetRegistry(t *testing.T) {
	t.Helper()
	saved := snapshot()
	ClearTelemetryIntegrations()
	t.Cleanup(func() {
		ClearTelemetryIntegrations()
		for _, i := range saved {
			AddTelemetryIntegration(i)
		}
	})
}

func TestV060Core4TelemetryRegistry(t *testing.T) {
	// TS: packages/ai/src/telemetry/telemetry-registry.test.ts :: registerTelemetry > adds an integration to the global registry
	t.Run("adds an integration", func(t *testing.T) {
		v060c4ResetRegistry(t)
		a := &v060c4RegistryIntegration{name: "a"}
		RegisterTelemetryIntegration(a)
		if got := snapshot(); !reflect.DeepEqual(got, []TelemetryIntegration{a}) || got[0] != TelemetryIntegration(a) {
			t.Fatalf("registry = %#v", got)
		}
	})

	// TS: packages/ai/src/telemetry/telemetry-registry.test.ts :: registerTelemetry > adds multiple integrations in registration order
	t.Run("registration order", func(t *testing.T) {
		v060c4ResetRegistry(t)
		a, b := &v060c4RegistryIntegration{name: "a"}, &v060c4RegistryIntegration{name: "b"}
		RegisterTelemetryIntegration(a)
		RegisterTelemetryIntegration(b)
		got := snapshot()
		if len(got) != 2 || got[0] != TelemetryIntegration(a) || got[1] != TelemetryIntegration(b) {
			t.Fatalf("registry = %#v", got)
		}
	})

	// TS: packages/ai/src/telemetry/telemetry-registry.test.ts :: registerTelemetry > adds multiple integrations passed in a single call
	t.Run("single call", func(t *testing.T) {
		v060c4ResetRegistry(t)
		a, b, c := &v060c4RegistryIntegration{name: "a"}, &v060c4RegistryIntegration{name: "b"}, &v060c4RegistryIntegration{name: "c"}
		RegisterTelemetryIntegration(a, b, c)
		got := snapshot()
		if len(got) != 3 || got[0] != TelemetryIntegration(a) || got[1] != TelemetryIntegration(b) || got[2] != TelemetryIntegration(c) {
			t.Fatalf("registry = %#v", got)
		}
	})

	// TS: packages/ai/src/telemetry/telemetry-registry.test.ts :: registerTelemetry > is a no-op when called with no integrations
	t.Run("no integrations", func(t *testing.T) {
		v060c4ResetRegistry(t)
		RegisterTelemetryIntegration()
		if got := snapshot(); len(got) != 0 {
			t.Fatalf("registry = %#v, want empty", got)
		}
		// A no-op also when integrations are registered: the list is kept.
		a := &v060c4RegistryIntegration{name: "a"}
		RegisterTelemetryIntegration(a)
		RegisterTelemetryIntegration()
		if got := snapshot(); len(got) != 1 || got[0] != TelemetryIntegration(a) {
			t.Fatalf("registry = %#v, want [a]", got)
		}
	})

	// TS: packages/ai/src/telemetry/telemetry-registry.test.ts :: getGlobalTelemetryIntegrations > returns an empty array when no integrations are registered
	t.Run("empty", func(t *testing.T) {
		v060c4ResetRegistry(t)
		if got := snapshot(); len(got) != 0 {
			t.Fatalf("registry = %#v, want empty", got)
		}
	})
}
