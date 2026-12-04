package workflow

import (
	"context"
	"testing"
)

// Round 117 core2: a whitespace-only approval secret on a WorkflowAgent (or
// passed per call) fails the call, with no model call.
func TestR117core2WhitespaceApprovalSecret(t *testing.T) {
	for _, secret := range []string{" ", "\t\n", "   "} {
		for _, where := range []string{"agent", "call"} {
			for _, entry := range []string{"Generate", "Stream"} {
				m := &portcarryModel{}
				cfg := WorkflowAgent{Model: m}
				if where == "agent" {
					cfg.ExperimentalToolApprovalSecret = []byte(secret)
				}
				a, err := NewWorkflowAgent(cfg)
				if err != nil {
					t.Fatal(err)
				}
				var runErr error
				switch entry {
				case "Generate":
					o := WorkflowGenerateOptions{Prompt: "p"}
					if where == "call" {
						o.ExperimentalToolApprovalSecret = []byte(secret)
					}
					_, runErr = a.GenerateWithOptions(context.Background(), o)
				case "Stream":
					o := WorkflowStreamOptions{Prompt: "p"}
					if where == "call" {
						o.ExperimentalToolApprovalSecret = []byte(secret)
					}
					var res *WorkflowStreamResult
					res, runErr = a.StreamWithOptions(context.Background(), o)
					if runErr == nil {
						_ = res.Messages() // waits for the run
						runErr = res.Err()
					}
				}
				if runErr == nil {
					t.Errorf("%s/%s with secret %q: no error", where, entry, secret)
				}
				m.mu.Lock()
				n := len(m.reqs)
				m.mu.Unlock()
				if n != 0 {
					t.Errorf("%s/%s with secret %q: the model was called %d times", where, entry, secret, n)
				}
			}
		}
	}
}
