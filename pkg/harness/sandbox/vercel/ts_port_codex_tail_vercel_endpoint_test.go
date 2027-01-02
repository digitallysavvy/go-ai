package vercel

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func TestTSPortCodexTailVercelLegacyHTTPSRouteKeepsWSS(t *testing.T) {
	// Native routes always derive an HTTPS domain from the subdomain.
	// Check the wrapped session preserves security when WebSocket is requested.
	sandbox := &Sandbox{routes: []sandboxRouteWire{{Port: 4000, Subdomain: "sub"}}}
	provider := NewLegacyProvider(LegacySettings{Sandbox: sandbox}) //nolint:staticcheck // tests the legacy wrapper API
	session, err := provider.CreateSession(t.Context(), harness.CreateSandboxSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := session.GetPortEndpoint(t.Context(), harness.PortEndpointOptions{Port: 4000, Protocol: harness.PortProtocolWS})
	if err != nil || got.URL != "wss://sub.vercel.run/" || len(got.Headers) != 0 {
		t.Fatalf("endpoint = %+v, err = %v, want wss://sub.vercel.run/ without headers", got, err)
	}
}
