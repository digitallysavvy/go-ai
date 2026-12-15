package ai

import (
	"reflect"
	"testing"
)

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.stopWhen > 2 steps: initial, tool-result > value promises > onFinishResult should expose deprecated AI SDK 6 final-step properties
func TestTSPortCore1_StopWhenOnFinishFinalStepProperties(t *testing.T) {
	_, end, _ := r82streamTwoStepRun(t)
	final := end.FinalStep
	if !reflect.DeepEqual(end.Reasoning, final.Reasoning) {
		t.Errorf("reasoning = %#v, finalStep.reasoning = %#v", end.Reasoning, final.Reasoning)
	}
	if end.ReasoningText != final.ReasoningText {
		t.Errorf("reasoningText = %q, finalStep = %q", end.ReasoningText, final.ReasoningText)
	}
	if !reflect.DeepEqual(r87cstreambNorm(t, end.Request), r87cstreambNorm(t, final.Request)) {
		t.Errorf("request = %#v, finalStep.request = %#v", end.Request, final.Request)
	}
	if !reflect.DeepEqual(r87cstreambNorm(t, end.Response), r87cstreambNorm(t, final.Response)) {
		t.Errorf("response = %#v, finalStep.response = %#v", end.Response, final.Response)
	}
	if !reflect.DeepEqual(end.ProviderMetadata, final.ProviderMetadata) {
		t.Errorf("providerMetadata = %v, finalStep = %v", end.ProviderMetadata, final.ProviderMetadata)
	}
}
