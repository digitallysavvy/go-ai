package fx

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r123isPanics struct{}

func (r123isPanics) Error() string        { return "tool failed" }
func (r123isPanics) Is(target error) bool { panic("Is boom") }

// A host tool whose error cannot be inspected (its Is panics) is treated as a
// write-protection violation END TO END: the turn is cancelled with the fixed
// error, not just flagged on the unit's return value.
func TestR123UninspectableToolErrorCancelsTheTurn(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	sb := newFakeSandbox()
	sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		return providerutils.SandboxRunResult{}, r123isPanics{}
	}
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		defer func() { _ = recover() }()
		_, _ = invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
		return nil
	})
	s, err := h.DoStart(context.Background(), startOpts(sb, "uninspectable"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, c.Done())
	if c.Err() == nil || !strings.Contains(c.Err().Error(), "could not be inspected") {
		t.Fatalf("turn error = %v, want the uninspectable-tool-error cancellation", c.Err())
	}
}

type r123violationErrorPanics struct{}

func (r123violationErrorPanics) Error() string { panic("Error boom") }
func (r123violationErrorPanics) Is(target error) bool {
	return target == harnessutil.ErrWriteProtectionViolation
}

// A real violation whose Error panics still cancels the turn: the cause carries
// the fixed text (the error's own text could not be read) and errors.Is still
// finds the sentinel; formatting the cause never calls the caller's Error.
func TestR123ProtectedCauseNeverCallsTheCallersError(t *testing.T) {
	_, failure := callHostTool(func(context.Context, json.RawMessage) (any, error) { return nil, r123violationErrorPanics{} }, context.Background(), nil)
	if failure == nil || !failure.protected {
		t.Fatalf("failure = %+v", failure)
	}
	cause := protectedCause(failure)
	if !errors.Is(cause, harnessutil.ErrWriteProtectionViolation) {
		t.Fatal("the sentinel is not reachable from the cause")
	}
	if !strings.Contains(cause.Error(), "could not be inspected") {
		t.Fatalf("cause text = %q", cause.Error())
	}
}
