package ai_test

import (
	"context"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A StepEndCallback is one function that fits every step-end field: here it
// is set on GenerateText, and it could be set unchanged on an agent, a
// workflow agent or a harness.
func ExampleStepEndCallback() {
	logStep := ai.StepEndCallback(func(ctx context.Context, e ai.OnStepFinishEvent) {
		fmt.Printf("step %d finished: %s\n", e.StepNumber, e.FinishReason)
	})

	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:          textModel("done"),
		Prompt:         "hi",
		OnStepEndEvent: logStep,
	})
	if err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// step 0 finished: stop
}

// An EndCallback is the matching shape for the end of the whole call.
func ExampleEndCallback() {
	logEnd := ai.EndCallback(func(ctx context.Context, e ai.OnFinishEvent) {
		fmt.Printf("finished after %d step(s): %s\n", len(e.Steps), e.Text)
	})

	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:      textModel("done"),
		Prompt:     "hi",
		OnEndEvent: logEnd,
	})
	if err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// finished after 1 step(s): done
}

// StepResult turns the event back into the types.StepResult that the
// StepResult-shaped OnStepEnd receives.
func ExampleOnStepFinishEvent_StepResult() {
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:  textModel("done"),
		Prompt: "hi",
		OnStepEndEvent: func(ctx context.Context, e ai.OnStepFinishEvent) {
			step := e.StepResult()
			fmt.Println(step.StepNumber, step.Text, step.FinishReason)
		},
	})
	if err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// 0 done stop
}

// StepEndFromStepResult lets code written against types.StepResult use the
// portable step-end fields.
func ExampleStepEndFromStepResult() {
	printStep := func(ctx context.Context, step types.StepResult) {
		fmt.Printf("step %d: %q\n", step.StepNumber, step.Text)
	}

	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:          textModel("done"),
		Prompt:         "hi",
		OnStepEndEvent: ai.StepEndFromStepResult(printStep),
	})
	if err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// step 0: "done"
}
