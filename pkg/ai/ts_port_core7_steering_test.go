package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsp7LastUserText(msgs []types.Message) string {
	last := msgs[len(msgs)-1]
	if last.Role != types.RoleUser || len(last.Content) == 0 {
		return "<not a user text>"
	}
	if tc, ok := last.Content[0].(types.TextContent); ok {
		return tc.Text
	}
	return "<not a user text>"
}

// TS: packages/ai/src/generate-text/stream-text-steering.test.ts :: streamText experimental_steering > should deliver a message sent during tool execution at the next step
func TestTSPortCore7_StreamSteeringDuringToolExecution(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	var prompts [][]types.Message
	r := r71streamRun(t, StreamTextOptions{
		Model: r82streamSteerModel(&prompts, func(n int) []provider.StreamChunk {
			if n == 1 {
				return r82streamSteerToolCall()
			}
			return r82streamSteerText("It is sunny in Paris, Texas.")
		}),
		Prompt: "What is the weather in Paris?",
		Tools: []types.Tool{r82streamWeather(func() string {
			h = steering.Steer("I meant Paris, Texas.", WithSteerID("steer-1"))
			return "sunny"
		})},
		StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
	})
	if got := r.Text(); got != "It is sunny in Paris, Texas." {
		t.Fatalf("text = %q", got)
	}
	o := r82streamOutcome(t, h)
	if !o.Delivered || o.ID != "steer-1" || o.StepNumber != 1 || o.Message.Role != types.RoleUser || userText(o.Message) != "I meant Paris, Texas." {
		t.Fatalf("outcome = %+v", o)
	}
	p := prompts[1]
	tool, user := p[len(p)-2], p[len(p)-1]
	tj, _ := json.Marshal(tool)
	if tool.Role != types.RoleTool || !strings.Contains(string(tj), `"toolCallId":"call-1"`) || !strings.Contains(string(tj), `"toolName":"weather"`) || !strings.Contains(string(tj), `"value":"sunny"`) {
		t.Fatalf("second-to-last prompt message = %s", tj)
	}
	if user.Role != types.RoleUser || len(user.Content) != 1 || userText(user) != "I meant Paris, Texas." {
		t.Fatalf("last prompt message = %+v", user)
	}
	steps := r.Steps()
	if len(steps) != 2 || steps[0].ExperimentalSteeringMessages != nil {
		t.Fatalf("steps = %d, step 0 steering = %v", len(steps), steps[0].ExperimentalSteeringMessages)
	}
	if m := steps[1].ExperimentalSteeringMessages; len(m) != 1 || m[0].Role != types.RoleUser || userText(m[0]) != "I meant Paris, Texas." {
		t.Fatalf("step 1 steering = %+v", m)
	}
}

// TS: packages/ai/src/generate-text/stream-text-steering.test.ts :: streamText experimental_steering > should continue for another step when a message arrives during the final answer
func TestTSPortCore7_StreamSteeringDuringFinalAnswerContinues(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	var prompts [][]types.Message
	r := r71streamRun(t, StreamTextOptions{
		Model: r82streamSteerModel(&prompts, func(n int) []provider.StreamChunk {
			if n == 1 {
				h = steering.Steer("Also tell me about Tokyo.")
				return r82streamSteerText("It is sunny in Paris. ")
			}
			return r82streamSteerText("Tokyo is rainy.")
		}),
		Prompt: "What is the weather in Paris?", StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
	})
	if got := r.Text(); got != "Tokyo is rainy." {
		t.Fatalf("text = %q", got)
	}
	if len(prompts) != 2 {
		t.Fatalf("doStream calls = %d", len(prompts))
	}
	if got := tsp7LastUserText(prompts[1]); got != "Also tell me about Tokyo." {
		t.Fatalf("last user text = %q", got)
	}
	if o := r82streamOutcome(t, h); !o.Delivered || o.StepNumber != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/stream-text-steering.test.ts :: streamText experimental_steering > should not deliver messages when the default stop condition ends the stream
func TestTSPortCore7_StreamSteeringDefaultStopConditionEndsStream(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	var prompts [][]types.Message
	r71streamRun(t, StreamTextOptions{
		Model: r82streamSteerModel(&prompts, func(int) []provider.StreamChunk {
			h = steering.Steer("Also tell me about Tokyo.", WithSteerID("steer-1"))
			return r82streamSteerText("It is sunny in Paris.")
		}),
		Prompt: "What is the weather in Paris?", ExperimentalSteering: steering,
	})
	if len(prompts) != 1 {
		t.Fatalf("doStream calls = %d", len(prompts))
	}
	o := r82streamOutcome(t, h)
	if o.Delivered || o.ID != "steer-1" || o.Reason != SteeringStopCondition || o.Message.Role != types.RoleUser || userText(o.Message) != "Also tell me about Tokyo." {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/stream-text-steering.test.ts :: streamText experimental_steering > should throw when the steering object is reused after a stream finished
func TestTSPortCore7_StreamSteeringReusedAfterFinished(t *testing.T) {
	steering := NewSteering()
	var prompts [][]types.Message
	model := r82streamSteerModel(&prompts, func(int) []provider.StreamChunk { return r82streamSteerText("first answer") })
	r71streamRun(t, StreamTextOptions{Model: model, Prompt: "hello", ExperimentalSteering: steering})
	// Go idiom: the constructor is NewSteering, so the message names it
	// instead of experimental_createSteering().
	_, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hello", ExperimentalSteering: steering})
	if err == nil || !strings.Contains(err.Error(), "Create a new one with NewSteering() for each call.") {
		t.Fatalf("err = %v", err)
	}
}
