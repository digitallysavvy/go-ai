package bridge_test

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// tsNetSandbox is the Go form of the TS createNetworkSandboxSession helper in
// bridge-endpoint.test.ts: ports, plus a getPortEndpoint that records its
// calls and returns wss://sandbox.example/<port> with a traffic-token header.
type tsNetSandbox struct {
	*bridgetest.Sandbox
	ports []int
	calls []harness.PortEndpointOptions
}

func (s *tsNetSandbox) ID() string                      { return "sandbox-1" }
func (s *tsNetSandbox) DefaultWorkingDirectory() string { return "/work" }
func (s *tsNetSandbox) Ports() []int                    { return s.ports }
func (s *tsNetSandbox) GetPortEndpoint(_ context.Context, o harness.PortEndpointOptions) (harness.PortEndpoint, error) {
	s.calls = append(s.calls, o)
	return harness.PortEndpoint{
		URL:     "wss://sandbox.example/" + itoa(o.Port),
		Headers: map[string]string{"x-access-token": "traffic-token"},
	}, nil
}
func (s *tsNetSandbox) GetPortURL(context.Context, harness.PortEndpointOptions) (string, error) {
	return "", errors.New("unused")
}
func (s *tsNetSandbox) Stop(context.Context) error    { return nil }
func (s *tsNetSandbox) Destroy(context.Context) error { return nil }
func (s *tsNetSandbox) Restricted() providerutils.SandboxSession {
	return basicSandbox{s.Sandbox}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func newTSNetSandbox(ports ...int) *tsNetSandbox {
	if ports == nil {
		ports = []int{4000}
	}
	return &tsNetSandbox{Sandbox: bridgetest.NewSandbox(), ports: ports}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: validateBridgeSandboxSettings > accepts a network sandbox session without settings
func TestTSBridgeEndpointValidateAcceptsNetworkSandbox(t *testing.T) {
	if err := bridge.ValidateBridgeSandboxSettings(newTSNetSandbox(), "sandbox-1", 0, nil, nil, "h"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: resolveBridgePort > prefers the port setting
func TestTSBridgeEndpointResolvePortPrefersSetting(t *testing.T) {
	if got, err := bridge.ResolveBridgePortOrUnsupported(newTSNetSandbox(), 5000, "h"); err != nil || got != 5000 {
		t.Fatalf("port = %d, %v", got, err)
	}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: resolveBridgePort > falls back to the first sandbox port
func TestTSBridgeEndpointResolvePortFirstSandboxPort(t *testing.T) {
	if got, err := bridge.ResolveBridgePortOrUnsupported(newTSNetSandbox(4100, 4200), 0, "h"); err != nil || got != 4100 {
		t.Fatalf("port = %d, %v", got, err)
	}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: resolveBridgePort > throws when no port is available
func TestTSBridgeEndpointResolvePortNoneThrows(t *testing.T) {
	_, err := bridge.ResolveBridgePortOrUnsupported(newTSNetSandbox([]int{}...), 0, "h")
	var cu *harness.CapabilityUnsupportedError
	if !errors.As(err, &cu) {
		t.Fatalf("err = %T %v, want *CapabilityUnsupportedError", err, err)
	}
	want := "The harness needs a TCP port exposed by the sandbox. Create the sandbox with `ports: [<port>]` or configure the harness `port` setting."
	if err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: resolveBridgeEndpoint > resolves the sandbox endpoint without credentials in the URL
func TestTSBridgeEndpointResolvesSandboxEndpoint(t *testing.T) {
	sb := newTSNetSandbox()
	got, err := bridge.ResolveBridgeEndpointOrUnsupported(context.Background(), sb, nil, 4321, "h")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "wss://sandbox.example/4321" || len(got.Headers) != 1 || got.Headers["x-access-token"] != "traffic-token" {
		t.Fatalf("endpoint = %+v", got)
	}
	if len(sb.calls) != 1 || sb.calls[0].Port != 4321 || sb.calls[0].Protocol != harness.PortProtocolWS {
		t.Fatalf("GetPortEndpoint calls = %+v, want one {4321 ws}", sb.calls)
	}
}

// TS: packages/harness/src/utils/bridge-endpoint.test.ts :: resolveBridgeEndpoint > prefers the portEndpoint setting as-is
func TestTSBridgeEndpointPrefersPortEndpointSetting(t *testing.T) {
	sb := newTSNetSandbox()
	override := &harness.PortEndpoint{URL: "wss://custom.example/bridge?a=b"}
	got, err := bridge.ResolveBridgeEndpointOrUnsupported(context.Background(), sb, override, 4321, "h")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "wss://custom.example/bridge?a=b" || got.Headers != nil {
		t.Fatalf("endpoint = %+v", got)
	}
	if len(sb.calls) != 0 {
		t.Fatalf("GetPortEndpoint was called: %+v", sb.calls)
	}
}
