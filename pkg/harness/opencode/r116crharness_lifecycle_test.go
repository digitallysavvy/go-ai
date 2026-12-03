package opencode

import (
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

func TestR116crharnessOpencodeSessionLifecycle(t *testing.T) {
	bridgetest.RunSessionLifecycle(t, func(t *testing.T, ch *bridge.Channel) harness.Session {
		return newSession(sessionParams{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	}, bridgetest.LifecycleOptions{FinishAfterError: true, DrainAbortedTurn: true})
}

// failOnPanic formats the recovered value with cycleguard.Errorf: a panic value
// that contains itself must fail the turn with an error (no stack overflow
// while formatting) and the panic must continue.
func TestR116crharnessFailOnPanicFormatsASelfContainingValue(t *testing.T) {
	g := r116fsmNew(t, tsWired, "")
	self := map[string]any{}
	self["self"] = self
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		defer g.c.failOnPanic()
		panic(self)
	}()
	if recovered == nil {
		t.Fatal("the panic did not continue")
	}
	select {
	case <-g.c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the turn was not failed")
	}
	if err := g.c.Err(); err == nil || !strings.Contains(err.Error(), "the turn could not start") {
		t.Fatalf("Err = %v", err)
	}
}
