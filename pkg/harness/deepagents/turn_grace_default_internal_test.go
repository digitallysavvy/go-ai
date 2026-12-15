package deepagents

import (
	"testing"
	"time"
)

// The session waits for the owed terminal of a cancelled turn for the
// production grace (ten seconds) unless a test shortened it.
func TestAbortedTurnGraceDefaultIsTenSeconds(t *testing.T) {
	if abortedTurnGrace != 10*time.Second {
		t.Fatalf("abortedTurnGrace = %v, want 10s", abortedTurnGrace)
	}
}
