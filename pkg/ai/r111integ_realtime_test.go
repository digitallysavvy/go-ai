package ai

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r111integSecretCounter struct {
	mockRealtimeModel
	secrets *atomic.Int32
}

func (m r111integSecretCounter) DoCreateClientSecret(ctx context.Context, o provider.ClientSecretOptions) (provider.ClientSecretResult, error) {
	m.secrets.Add(1)
	return m.mockRealtimeModel.DoCreateClientSecret(ctx, o)
}

type r111integCountingDialer struct{ dials atomic.Int32 }

func (d *r111integCountingDialer) Dial(context.Context, provider.WebSocketConfig) (RealtimeWebSocketConn, error) {
	d.dials.Add(1)
	return &mockRealtimeConn{}, nil
}

// cr-th-WS WS-6: a session provider option that contains itself fails
// ConnectRealtime before the client-secret request and before the dial (it
// used to be sent, or dropped, only after the socket was open), under the
// model's own key and under any other key; an ordinary option still connects.
func TestR111integRealtimeCyclicSessionOptionFailsBeforeAnyDial(t *testing.T) {
	cyc := map[string]interface{}{"x": 1}
	cyc["self"] = cyc
	nested := map[string]interface{}{"a": []interface{}{cyc}}
	for name, po := range map[string]map[string]interface{}{
		"own key":   {"mock": cyc},
		"nested":    {"mock": nested},
		"other key": {"mock": map[string]interface{}{"voice": "v"}, "zzz": cyc},
	} {
		var secrets atomic.Int32
		dialer := &r111integCountingDialer{}
		_, err := ConnectRealtime(context.Background(), r111integSecretCounter{secrets: &secrets}, RealtimeSessionOptions{
			Dialer:        dialer,
			SessionConfig: &provider.RealtimeSessionConfig{ProviderOptions: po},
		})
		if err == nil || !strings.Contains(err.Error(), "reference cycle") {
			t.Errorf("%s: err = %v, want a reference-cycle error", name, err)
		}
		if n, d := secrets.Load(), dialer.dials.Load(); n != 0 || d != 0 {
			t.Errorf("%s: %d client-secret request(s), %d dial(s); want none", name, n, d)
		}
	}
	var secrets atomic.Int32
	dialer := &r111integCountingDialer{}
	s, err := ConnectRealtime(context.Background(), r111integSecretCounter{secrets: &secrets}, RealtimeSessionOptions{
		Dialer:        dialer,
		SessionConfig: &provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{"mock": map[string]interface{}{"voice": "v", "list": []interface{}{"a", "b"}}}},
	})
	if err != nil || dialer.dials.Load() != 1 {
		t.Fatalf("ordinary options: err = %v, dials = %d; want a connection", err, dialer.dials.Load())
	}
	_ = s.Close()
}
