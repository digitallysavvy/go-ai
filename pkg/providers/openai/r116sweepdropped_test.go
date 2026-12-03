package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, class "dropped": BuildSessionConfigForIntent returned (nil, nil)
// for a session configuration Live rejects, because it went through
// BuildSessionConfig, which has no error result.
func TestR116sweepdroppedLiveBuildSessionConfigForIntentReportsARejectedConfig(t *testing.T) {
	live := NewRealtimeModelLive(New(Config{APIKey: "k"}), "gpt-live-1")
	cfg := provider.RealtimeSessionConfig{TurnDetection: &provider.RealtimeTurnDetection{}}
	got, err := live.BuildSessionConfigForIntent(cfg, provider.RealtimeSessionIntentConversation)
	if err == nil {
		t.Fatalf("BuildSessionConfigForIntent(turnDetection) = %#v, nil; want the unsupported-setting error", got)
	}
}
