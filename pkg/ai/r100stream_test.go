package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r100streamBlockedStream sends a stream start, then blocks in Next until it
// is closed (viaClose) or its context is cancelled (!viaClose), and counts
// the Next calls that entered and returned.
type r100streamBlockedStream struct {
	ctx      context.Context
	viaClose bool
	sent     atomic.Bool
	closed   chan struct{}
	once     sync.Once
	entered  *atomic.Int64
	returned *atomic.Int64
}

func (s *r100streamBlockedStream) Next() (*provider.StreamChunk, error) {
	s.entered.Add(1)
	defer s.returned.Add(1)
	if s.sent.CompareAndSwap(false, true) {
		return &provider.StreamChunk{Type: provider.ChunkTypeStreamStart}, nil
	}
	if s.viaClose {
		<-s.closed
		return nil, io.EOF
	}
	<-s.ctx.Done()
	return nil, context.Cause(s.ctx)
}

func (s *r100streamBlockedStream) Err() error { return nil }
func (s *r100streamBlockedStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// r100streamAwaitReturned waits until every Next that entered has returned.
func r100streamAwaitReturned(t *testing.T, entered, returned *atomic.Int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if e := entered.Load(); e > 0 && returned.Load() == e {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("reader goroutine of the cancelled stream still blocked: entered %d, returned %d", entered.Load(), returned.Load())
}

// The reader goroutine of a model call a steering interrupt cancelled ends:
// the cancelled stream is closed and the call's context cancelled, so a Next
// that waits on either returns. Covers the first step's open and a later
// step's open.
func TestR100streamInterruptReaderGoroutineEnds(t *testing.T) {
	for _, viaClose := range []bool{true, false} {
		for _, laterStep := range []bool{false, true} {
			name := "ctx"
			if viaClose {
				name = "close"
			}
			if laterStep {
				name += "/later-step"
			}
			t.Run(name, func(t *testing.T) {
				steering := NewSteering()
				handleCh := make(chan *SteerHandle, 1)
				var entered, returned atomic.Int64
				hangAt := 1
				if laterStep {
					hangAt = 2
				}
				calls := &port2streamCalls{}
				model := port2streamModel(calls, func(n int, ctx context.Context) (provider.TextStream, error) {
					switch n {
					case hangAt:
						stream := &r100streamBlockedStream{ctx: ctx, viaClose: viaClose, closed: make(chan struct{}), entered: &entered, returned: &returned}
						// Interrupt once the reader is blocked in the second Next.
						go func() {
							for entered.Load() < 2 {
								time.Sleep(time.Millisecond)
							}
							handleCh <- steering.Steer(port2streamSteerText, WithSteerInterrupt())
						}()
						return stream, nil
					case 1:
						return testutil.NewMockTextStream(port2streamWeatherCall()), nil
					}
					return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
				})
				tools := []types.Tool{{
					Name: "weather",
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						return map[string]interface{}{"temperature": 72}, nil
					},
				}}
				result, err := StreamText(context.Background(), StreamTextOptions{
					Model: model, Prompt: "hi", Tools: tools,
					StopWhen: []StopCondition{IsStepCount(3)}, ExperimentalSteering: steering,
				})
				if err != nil {
					t.Fatal(err)
				}
				port2streamCollect(t, result)
				if o := waitOutcome(t, <-handleCh); !o.Delivered {
					t.Fatalf("outcome = %+v", o)
				}
				r100streamAwaitReturned(t, &entered, &returned)
			})
		}
	}
}

// A system message a PrepareStep returned for one step stays in the messages
// of the steps after it (TS stepMessagesForNextStep = [...stepMessages,
// ...response messages]). TS streamText checks every step's messages with the
// call's allowSystemInMessages, so this only runs with the opt-in
// (TestR101genbStreamPrepareStepSystemNeedsOptIn covers the rejection).
func TestR100streamPreparedSystemMessageSurvivesIntoLaterSteps(t *testing.T) {
	calls := &port2streamCalls{}
	model := port2streamModel(calls, func(n int, ctx context.Context) (provider.TextStream, error) {
		if n == 1 {
			return testutil.NewMockTextStream(port2streamWeatherCall()), nil
		}
		return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
	})
	tools := []types.Tool{{
		Name: "weather",
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"temperature": 72}, nil
		},
	}}
	result, err := StreamText(context.Background(), StreamTextOptions{
		Model: model, Prompt: "hi", Tools: tools, StopWhen: []StopCondition{IsStepCount(3)},
		AllowSystemInMessages: true,
		PrepareStep: func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
			if o.StepNumber == 0 {
				return integPort2SystemPrepareStep(ctx, o)
			}
			return PrepareStepOptions{}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := result.ConsumeStream(); err != nil {
		t.Fatalf("ConsumeStream: %v", err)
	}
	if calls.len() != 2 || !integPort2PromptHasSystem(calls.opts[1], "prepared system rule") {
		t.Fatalf("calls = %d, second call prompt: %+v", calls.len(), calls.opts)
	}
}

// TS create-agent-ui-stream-response.test.ts 18 "should reject repeated
// malformed parts before running the agent": the validation error is bounded
// (< 40_000 characters) and holds the issue of the first malformed part only.
func TestR100streamValidateUIMessagesRepeatedMalformedPartsOneIssue(t *testing.T) {
	msg := portstreamValidationMessage(t, `[{"id":"m1","role":"user","parts":`+portstreamRepeat(2500, `{}`)+`}]`)
	t.Logf("message: %.300q", msg)
	if !strings.Contains(msg, "[0].parts[0].type") {
		t.Fatalf("message does not report the first malformed part: %.300q", msg)
	}
	if strings.Contains(msg, "parts[1]") || strings.Contains(msg, "parts[2499]") {
		t.Fatalf("message reports more than the first malformed part: %.300q", msg)
	}
}

// TS create-agent-ui-stream-response.test.ts 43 "should run the agent with
// nested provider metadata without copying it": a denied tool part whose
// callProviderMetadata holds deeply nested values passes validation and
// conversion, and the model gets it as the tool call's providerOptions.
func TestR100streamNestedCallProviderMetadataReachesTheModel(t *testing.T) {
	nested := portstreamNestedArrays()
	raw := `[{"id":"m1","role":"assistant","parts":[{"type":"tool-x","toolCallId":"call-1","state":"output-denied","input":{},` +
		`"approval":{"id":"approval-1","approved":false},"callProviderMetadata":{"p":{"value":` + nested + `}}}]}]`
	ui, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(raw)})
	if err != nil {
		t.Fatal(err)
	}
	messages, err := ConvertToModelMessages(context.Background(), ui)
	if err != nil {
		t.Fatal(err)
	}
	model := &testutil.MockLanguageModel{}
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Messages: messages})
	if err != nil {
		t.Fatal(err)
	}
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if len(model.StreamCalls) != 1 {
		t.Fatalf("stream calls = %d", len(model.StreamCalls))
	}
	var want interface{}
	if err := json.Unmarshal([]byte(nested), &want); err != nil {
		t.Fatal(err)
	}
	for _, m := range model.StreamCalls[0].Prompt.Messages {
		for _, p := range m.Content {
			call, ok := p.(types.ToolCallContent)
			if !ok {
				continue
			}
			got := call.ProviderOptions["p"].(map[string]interface{})["value"]
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("tool call providerOptions.p.value = %.120v", got)
			}
			return
		}
	}
	t.Fatalf("no tool call in the prompt: %+v", model.StreamCalls[0].Prompt.Messages)
}

// TS stopped-by.test.ts 248 "rejects like finishReason when a stream is
// aborted during a step / after a step finished": the run ends with the abort,
// there is no stoppedBy (Go: empty, TS: the promise rejects) and onEnd is not
// called.
func TestR100streamStoppedByAfterAbort(t *testing.T) {
	for _, timing := range []string{"during a step", "after a step finished"} {
		t.Run(timing, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := &port2streamCalls{}
			model := port2streamModel(calls, func(n int, _ context.Context) (provider.TextStream, error) {
				if n == 1 {
					return testutil.NewMockTextStream(port2streamWeatherCall()), nil
				}
				return testutil.NewMockTextStream(port2streamTextChunks("It is sunny.")), nil
			})
			var onEnd atomic.Int32
			tools := []types.Tool{{
				Name: "weather",
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					if timing == "during a step" {
						cancel()
					}
					return "sunny", nil
				},
			}}
			result, err := StreamText(ctx, StreamTextOptions{
				Model: model, Prompt: "What is the weather in Paris?", Tools: tools,
				StopWhen: []StopCondition{IsStepCount(5)},
				OnStepEnd: func(context.Context, types.StepResult, interface{}) {
					if timing == "after a step finished" {
						cancel()
					}
				},
				OnEndEvent: func(context.Context, OnFinishEvent) { onEnd.Add(1) },
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = result.ConsumeStream()
			if !errors.Is(result.Err(), context.Canceled) {
				t.Fatalf("Err() = %v, want the abort", result.Err())
			}
			if got := result.StoppedBy(); got != "" {
				t.Fatalf("StoppedBy() = %q, want none", got)
			}
			if onEnd.Load() != 0 {
				t.Fatal("onEnd was called")
			}
		})
	}
}
