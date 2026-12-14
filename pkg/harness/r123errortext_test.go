package harness

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

type r123errPanicsInError struct{}

// Error panics; the turn's failure path reads the text of an adapter error
// once, through guard.ErrorText, and passes the text on (log line, stream
// error text, abort reason).

func (r123errPanicsInError) Error() string { panic("Error boom") }

// Docs note 9 / site row run_prompt.go endedByOwnCancel: "a cancelled turn whose
// error has an Is, Unwrap or Error method that panics now keeps its own error ...
// The error is also logged as 'harness turn failed'". With Error panicking, the
// log line is never written: FormatBridgeError calls Error() unguarded on the
// turn goroutine right after the guarded Is.
func TestR123CancelledTurnErrorWhoseErrorPanicsIsStillLogged(t *testing.T) {
	logs := captureTurnLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess := &mockSession{id: "r123"}
	sess.doPromptTurn = func(context.Context, PromptTurnOptions) (PromptControl, error) {
		cancel()
		return nil, r123errPanicsInError{}
	}
	h := &mockHarnessAdapter{id: "mock", session: sess}
	out := runPrompt(ctx, runPromptInput{Harness: h, Session: sess, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	stream := out.Result.Stream()
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	testwait.Recv(t, out.Done)
	var found bool
	for _, l := range logs() {
		if strings.Contains(l, "harness turn") {
			found = true
		}
	}
	t.Logf("logs = %q", logs())
	if !found {
		t.Fatalf("no harness-turn log line; logs = %q", logs())
	}
}

// Control: the same turn with an ordinary error is logged.
func TestR123CancelledTurnPlainErrorIsLogged(t *testing.T) {
	logs := captureTurnLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess := &mockSession{id: "r123"}
	sess.doPromptTurn = func(context.Context, PromptTurnOptions) (PromptControl, error) {
		cancel()
		return nil, errors.New("plain adapter error")
	}
	h := &mockHarnessAdapter{id: "mock", session: sess}
	out := runPrompt(ctx, runPromptInput{Harness: h, Session: sess, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	stream := out.Result.Stream()
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	testwait.Recv(t, out.Done)
	t.Logf("logs = %q", logs())
	if len(logs()) == 0 {
		t.Fatal("control not logged: the test does not reach the path")
	}
}
