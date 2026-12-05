package fx

import "testing"

// TS fx-session.ts onEvent (acp.receive): the tool identity falls back with
// `??` (an empty name is kept, not skipped), and a user_message_chunk is
// recorded whatever the notification method is; only the output and tool_call
// branches check `method === 'session/update'`.
func TestR100toolsaOnReceiveNullishChainAndMethodGate(t *testing.T) {
	a := &activeTurn{
		s:              &libfxSession{},
		turn:           &fxTurnState{},
		seenIdentities: map[string]bool{},
		pendingSteers:  []string{"steer me"},
	}
	a.onReceive("session/update", []byte(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"","toolName":"ignored","title":"t"}}`))
	a.onReceive("session/update", []byte(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c2","title":"My Title"}}`))
	a.onReceive("session/update", []byte(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c3"}}`))
	a.onReceive("other/method", []byte(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c4","name":"nope"}}`))
	if len(a.identities) != 3 {
		t.Fatalf("identities = %+v, want 3 (c4 is not a session/update)", a.identities)
	}
	for i, want := range []string{"", "My Title", "tool"} {
		if a.identities[i].name != want {
			t.Fatalf("identity %d name = %q, want %q", i, a.identities[i].name, want)
		}
	}
	a.onReceive("other/method", []byte(`{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"steer me"}}}`))
	if len(a.pendingSteers) != 0 || len(a.turn.Steers) != 1 || a.turn.Steers[0].Text != "steer me" {
		t.Fatalf("steer not recorded: pending=%v steers=%+v", a.pendingSteers, a.turn.Steers)
	}
}
