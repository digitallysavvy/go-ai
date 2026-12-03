package xai

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r116sweepdropped2XAIRealtimeFails struct{}

func (r116sweepdropped2XAIRealtimeFails) MarshalJSON() ([]byte, error) {
	return nil, errors.New("refuses")
}

// Round 116, sweep-dropped2: the providerOptions of a realtime session config
// are provider OPTIONS: a func or chan member is left out (JS JSON.stringify) and
// the rest of the session applies; a member that cannot be encoded for another
// reason fails the frame, with zero frames.
func TestR116sweepdropped2XAIRealtimeSessionOptionsOmitFuncAndChanMembers(t *testing.T) {
	m := NewRealtimeModel(New(Config{APIKey: "test-key"}), "grok-voice")
	instr := "be brief"
	ev := func(po map[string]interface{}) (string, error) {
		raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-update", Config: provider.RealtimeSessionConfig{Instructions: &instr, ProviderOptions: po}})
		return string(raw), err
	}
	want, err := ev(map[string]interface{}{"keep": "yes"})
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{"func": func() {}, "chan": make(chan int)} {
		got, err := ev(map[string]interface{}{"keep": "yes", "bad": v})
		if err != nil || got != want {
			t.Errorf("%s member: err=%v\n got %s\nwant %s", name, err, got, want)
		}
	}
	if _, err := ev(map[string]interface{}{"bad": r116sweepdropped2XAIRealtimeFails{}}); err == nil {
		t.Error("a marshaler that fails was sent")
	}
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	if _, err := ev(map[string]interface{}{"bad": cyc}); err == nil {
		t.Error("a cycle was sent")
	}
}
