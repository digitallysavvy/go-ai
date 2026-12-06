package acp

// Round 120 closeout: the ACP adapter callbacks (askUserQuestions functions,
// the tool call classifiers, the host tool resolver) run under guard.Call and
// the error of a fault is built from Fault.Value: the panic value itself when it
// is an error (errors.As / identity), the value's rendering otherwise, and a
// Goexit ends the SDK goroutine that was started by guard.Go (reported there).

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r120coErr struct{ s string }

func (e *r120coErr) Error() string { return e.s }

type r120coFault struct {
	name string
	v    any
	exit bool
}

func (f r120coFault) fire() {
	if f.exit {
		runtime.Goexit()
	}
	panic(f.v)
}

func r120coFaults() []r120coFault {
	out := []r120coFault{
		{name: "panic-error", v: &r120coErr{"boom error"}},
		{name: "panic-string", v: "boom string"},
		{name: "panic-map", v: map[string]any{"k": 1}},
		{name: "goexit", exit: true},
	}
	for _, pv := range panicvals.All() {
		if strings.HasPrefix(pv.Name, "error-") {
			out = append(out, r120coFault{name: pv.Name, v: pv.V})
		}
	}
	return out
}

// check: the error is the panic value itself for an error value, carries the
// text for a string, and is some error otherwise. No method of an error value
// is called.
func (f r120coFault) check(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error", f.name)
	}
	if _, isErr := f.v.(error); isErr {
		if any(err) != f.v {
			t.Fatalf("%s: the error is not the panic value itself", f.name)
		}
		return
	}
	if s, ok := f.v.(string); ok && !strings.Contains(err.Error(), s) {
		t.Fatalf("%s: error %q lacks the panic text", f.name, err.Error())
	}
	if _, ok := f.v.(map[string]any); ok && !strings.Contains(err.Error(), `"k"`) {
		t.Fatalf("%s: error %q is not the JSON rendering of the value", f.name, err.Error())
	}
}

// r120coRooted runs fn on a goroutine started by guard.Go (the rooting the
// sites have) and returns what fn returned and the fault of that goroutine.
func r120coRooted(t *testing.T, fn func() error) (*guard.Fault, error) {
	t.Helper()
	type res struct {
		err error
		f   *guard.Fault
		ran bool
	}
	got := make(chan res, 1)
	var r res
	guard.Go("r120 closeout cell", func() { r.err = fn(); r.ran = true }, func(f *guard.Fault) { r.f = f; got <- r })
	select {
	case r = <-got:
		return r.f, r.err
	case <-time.After(30 * time.Second): // failure net only
		t.Fatal("HANG")
		return nil, nil
	}
}

func TestR120closeoutAdapterCallbacksBecomeErrors(t *testing.T) {
	askWith := func(f r120coFault) *AskUserQuestionsSettings {
		return &AskUserQuestionsSettings{
			IsNativeToolCall: func(ToolCall) bool { f.fire(); return false },
			ToNativeResponse: func(any, types.ToolResultContent) any { f.fire(); return nil },
		}
	}
	sites := map[string]func(f r120coFault) error{
		"ToNativeResponse": func(f r120coFault) error {
			c := &promptControl{s: &session{p: sessionParams{askUserQuestions: askWith(f)}}}
			_, err := c.toNativeResponse(nil, types.ToolResultContent{})
			return err
		},
		"IsNativeToolCall": func(f r120coFault) error {
			_, _, err := classifyToolCallCandidate(askWith(f), nil, ToolCall{})
			return err
		},
		"IsMcpToolCall": func(f r120coFault) error {
			_, _, err := classifyToolCallCandidate(nil, func(ToolCall) bool { f.fire(); return false }, ToolCall{})
			return err
		},
		"ResolveHostToolCall": func(f r120coFault) error {
			_, err := resolveHostToolCall("h", func(ResolveHostToolCallOptions) *ResolvedHostToolCall { f.fire(); return nil }, HostToolCallResolutionRequestFrame{})
			return err
		},
	}
	for name, call := range sites {
		for _, f := range r120coFaults() {
			t.Run(name+"/"+f.name, func(t *testing.T) {
				fault, err := r120coRooted(t, func() error { return call(f) })
				if fault != nil {
					t.Fatalf("the fault escaped the site: %v", fault)
				}
				if f.exit {
					// A Goexit is survived (CallIsolated) and becomes the error.
					if err == nil || !strings.Contains(err.Error(), "runtime.Goexit") {
						t.Fatalf("a Goexit of the adapter returned %v", err)
					}
					return
				}
				f.check(t, err)
			})
		}
	}
}

// The question-request handler runs the adapter's FromNativeRequest on the
// bridge delivery goroutine: every fault settles the turn (no hang); a panic
// value that is an error is the turn's error as is.
func TestR120closeoutQuestionRequestFaultSettlesTurn(t *testing.T) {
	for _, f := range r120coFaults() {
		t.Run(f.name, func(t *testing.T) {
			started := make(chan *bridgetest.Turn, 1)
			srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey,
				OnStart: func(turn *bridgetest.Turn, _ map[string]any) { started <- turn }})
			t.Cleanup(srv.Close)
			h, err := CreateACP(testSettings(func(s *Settings) {
				s.AskUserQuestions = &AskUserQuestionsSettings{
					RequestMethod:     "test/ask",
					FromNativeRequest: func(any, *ToolCall) *harness.ToolCallPart { f.fire(); return nil },
					ToNativeResponse:  func(any, types.ToolResultContent) any { return nil },
				}
			}))
			if err != nil {
				t.Fatal(err)
			}
			sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SandboxSession: newFakeSandbox(srv), SessionWorkDir: "/w"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
			control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Ask."), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			turn, _ := testwait.Recv(t, started)
			turn.Emit(map[string]any{"type": "acp-question-request", "requestId": "request-1", "nativeRequest": map[string]any{}})
			select {
			case <-control.Done():
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG: the turn never settled")
			}
			if f.exit {
				if control.Err() == nil {
					t.Fatal("a Goexit of the adapter settled the turn cleanly")
				}
				return
			}
			f.check(t, control.Err())
		})
	}
}
