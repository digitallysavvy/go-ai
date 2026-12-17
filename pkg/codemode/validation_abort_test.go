package codemode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// heldInputValidator blocks in Validate until release is closed.
type heldInputValidator struct{ entered, release chan struct{} }

func (v heldInputValidator) Validate(interface{}) error {
	close(v.entered)
	<-v.release
	return nil
}

func (v heldInputValidator) JSONSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}

// TS invokeHostTool races validateToolInput against the abort signal, as it
// races needsApproval, the approval callback and execute: a run cancelled while
// a tool's input validation is still running ends with the abort at once. Go
// ran the validator on the call's goroutine without the race, so the cancelled
// run waited for the validator (shutdown joins the call), for ever if it never
// returned. Both validator forms: a Parameters validator and ValidateInput.
func TestRunCodeModeCancelDoesNotWaitForAToolInputValidator(t *testing.T) {
	for _, form := range []string{"parameters", "validateInput"} {
		t.Run(form, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			t.Cleanup(func() { close(release) })
			executed := make(chan struct{}, 1)
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed <- struct{}{}
					return 1, nil
				}}
			switch form {
			case "parameters":
				tool.Parameters = heldInputValidator{entered: entered, release: release}
			case "validateInput":
				tool.ValidateInput = func(v interface{}) (interface{}, error) {
					close(entered)
					<-release
					return v, nil
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				v   interface{}
				err error
			}
			done := make(chan result, 1)
			go func() {
				v, err := RunCodeMode(ctx, RunInput{JS: `return await tools.t({});`, Tools: ToolSet{"t": tool}})
				done <- result{v, err}
			}()
			<-entered // the call is inside its input validation
			cancel()
			var r result
			select {
			case r = <-done:
			case <-time.After(10 * time.Second): // failure net only: a passing run returns at once
				t.Fatal("RunCodeMode did not return after the cancel: it waits for the tool's input validator")
			}
			var aborted *AbortedError
			if !errors.As(r.err, &aborted) {
				t.Fatalf("RunCodeMode = %v, %v; want the abort", r.v, r.err)
			}
			select {
			case <-executed:
				t.Fatal("the tool ran after the run was cancelled")
			default:
			}
		})
	}
}
