package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Pin the existing server WebSocket contract independently of WebRTC.
func TestTSPortCodexTailLiveRealtimeWebSocketContract(t *testing.T) {
	p := New(Config{})
	m, err := p.ExperimentalRealtimeModel("gpt-live-1")
	if err != nil {
		t.Fatal(err)
	}
	if m.SpecificationVersion() != "v4" || m.Provider() != "openai.live" || m.ModelID() != "gpt-live-1" {
		t.Errorf("metadata = %s/%s/%s", m.SpecificationVersion(), m.Provider(), m.ModelID())
	}
	ordinary, err := p.ExperimentalRealtimeModel("gpt-realtime")
	if err != nil {
		t.Fatal(err)
	}
	if ordinary.Provider() != "openai.realtime" {
		t.Errorf("ordinary realtime provider = %s", ordinary.Provider())
	}
	if framing := m.(provider.RealtimeLifecycleProvider).RealtimeLifecycle(); framing.StartupEventType != "session-start" || framing.FinalizationEventType != "session-close" {
		t.Errorf("framing = %+v", framing)
	}
	if _, ok := m.(provider.RealtimeServerWebSocketConfigProvider); !ok {
		t.Error("missing server WebSocket capability")
	}
}
