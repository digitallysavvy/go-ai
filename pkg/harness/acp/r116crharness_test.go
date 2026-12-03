package acp

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

func TestR116ACPUnknownPermissionModeIsRefused(t *testing.T) {
	for _, mode := range []harness.PermissionMode{"bogus", "deny", "ALLOW-ALL", " allow-all"} {
		started := make(chan struct{}, 1)
		srv := newServer(t, "tok", func(turn *bridgetest.Turn, start map[string]any) {
			started <- struct{}{}
			turn.Emit(finishFrame())
		})
		h, err := CreateACP(testSettings())
		if err != nil {
			t.Fatal(err)
		}
		sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SessionWorkDir: "/w", SandboxSession: newFakeSandbox(srv), PermissionMode: mode})
		if err == nil {
			_ = sess.DoDestroy(context.Background())
			t.Fatalf("mode %q: session started", mode)
		}
		select {
		case <-started:
			t.Fatalf("mode %q: a start frame was sent", mode)
		default:
		}
	}
}
