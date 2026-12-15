package ai

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// generate-text-steering-interrupt.test.ts ports (the rest of this file's
// cases are cited on the Portgen steering interrupt tests). The hanging first
// call is portgenHangingModel: it blocks until its context is cancelled.

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should keep steering messages that the step already delivered in the redo
func TestTSPortCore8_GenInterruptKeepsDeliveredMessages(t *testing.T) {
	steering := NewSteering()
	earlier := steering.Steer("Answer in Celsius.")
	var interrupt *SteerHandle
	h := &portgenHangingModel{}
	model := h.model(func() { interrupt = steering.Steer("Use Paris, Texas instead.", WithSteerInterrupt()) },
		func(*provider.GenerateOptions) *types.GenerateResult {
			return portgenText("It is 22 degrees in Paris, Texas.", 10)
		})
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering})
	if err != nil {
		t.Fatal(err)
	}
	if got := portgenUserTexts(h.calls[1]); !reflect.DeepEqual(got, []string{"What is the weather in Paris?", "Answer in Celsius.", "Use Paris, Texas instead."}) {
		t.Fatalf("redo user texts = %q", got)
	}
	if !reflect.DeepEqual(res.Steps[0].ExperimentalSteeringMessages, []types.Message{tsp8UserText("Answer in Celsius."), tsp8UserText("Use Paris, Texas instead.")}) {
		t.Fatalf("steering messages = %+v", res.Steps[0].ExperimentalSteeringMessages)
	}
	for _, o := range []SteeringOutcome{waitOutcome(t, earlier), waitOutcome(t, interrupt)} {
		if !o.Delivered || o.StepNumber != 0 {
			t.Fatalf("outcome = %+v", o)
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should redo the step for every interrupt and keep the messages in order
func TestTSPortCore8_GenInterruptRedoForEveryInterrupt(t *testing.T) {
	steering := NewSteering()
	var mu sync.Mutex
	var outcomes []*SteerHandle
	calls := 0
	model := &testutil.MockLanguageModel{ProviderName: "p", ModelName: "m", ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n <= 2 {
				h := steering.Steer(fmt.Sprintf("Correction %d.", n), WithSteerInterrupt())
				mu.Lock()
				outcomes = append(outcomes, h)
				mu.Unlock()
				<-ctx.Done()
				return nil, context.Cause(ctx)
			}
			return portgenText("It is sunny in Paris, Texas.", 10), nil
		}}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(res.Steps) != 1 {
		t.Fatalf("calls = %d, steps = %d", calls, len(res.Steps))
	}
	if !reflect.DeepEqual(res.Steps[0].ExperimentalSteeringMessages, []types.Message{tsp8UserText("Correction 1."), tsp8UserText("Correction 2.")}) {
		t.Fatalf("steering messages = %+v", res.Steps[0].ExperimentalSteeringMessages)
	}
	if len(outcomes) != 2 {
		t.Fatalf("outcomes = %d", len(outcomes))
	}
	for _, h := range outcomes {
		if o := waitOutcome(t, h); !o.Delivered || o.StepNumber != 0 {
			t.Fatalf("outcome = %+v", o)
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should run prepareStep again for the redo, notify onStepStart once, and start two model calls
func TestTSPortCore8_GenInterruptPrepareStepAgainStepStartOnce(t *testing.T) {
	steering := NewSteering()
	h := &portgenHangingModel{}
	model := h.model(func() { steering.Steer("Use Paris, Texas instead.", WithSteerInterrupt()) },
		func(*provider.GenerateOptions) *types.GenerateResult {
			return portgenText("It is sunny in Paris, Texas.", 10)
		})
	var prepares []PrepareStepOptions
	var stepStarts, callStarts, callEnds int
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering,
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			prepares = append(prepares, o)
			return PrepareStepOptions{}
		},
		OnStepStart:              func(context.Context, OnStepStartEvent) { stepStarts++ },
		OnLanguageModelCallStart: func(context.Context, LanguageModelCallStartEvent) { callStarts++ },
		OnLanguageModelCallEnd:   func(context.Context, LanguageModelCallEndEvent) { callEnds++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(prepares) != 2 {
		t.Fatalf("prepareStep calls = %d", len(prepares))
	}
	if prepares[1].StepNumber != 0 || !reflect.DeepEqual(prepares[1].ExperimentalSteeringMessages, []types.Message{tsp8UserText("Use Paris, Texas instead.")}) {
		t.Fatalf("redo prepareStep = step %d, steering %+v", prepares[1].StepNumber, prepares[1].ExperimentalSteeringMessages)
	}
	if stepStarts != 1 || callStarts != 2 || callEnds != 1 {
		t.Fatalf("stepStart = %d, callStart = %d, callEnd = %d", stepStarts, callStarts, callEnds)
	}
}
