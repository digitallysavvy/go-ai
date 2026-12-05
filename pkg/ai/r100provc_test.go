package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS realtime-live-websocket.test.ts 'opens no socket when disconnected during
// the token request': the token request resolves successfully after the
// disconnect and still no socket opens. The Go twin
// (TestPortProvcNoSocketWhenCancelledDuringTokenRequest) fails the request on
// cancel, so it never reached the dial for a request that succeeds.
func TestR100provcNoSocketWhenTokenRequestSucceedsAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dialer := &mockRealtimeDialer{conn: &mockRealtimeConn{}}
	model := portprovcLiveDeclared{portprovcLiveModel{
		connections: []string{"client-secret-websocket"},
		mintFn: func(context.Context) (provider.ClientSecretResult, error) {
			cancel() // disconnect while the setup request is in flight
			return provider.ClientSecretResult{Token: "vcst_x", URL: "wss://gateway.example/live"}, nil
		},
	}}
	_, err := ConnectRealtime(ctx, model, RealtimeSessionOptions{Dialer: dialer})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if dialer.config.URL != "" {
		t.Fatalf("socket dialed after the disconnect: %+v", dialer.config)
	}
}
