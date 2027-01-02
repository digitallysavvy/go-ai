package types

import (
	"reflect"
	"testing"
)

// TS: packages/ai/src/types/usage.test.ts :: addLanguageModelUsage > should preserve raw usage when aggregating a single step
func TestTSPortCodexSmallSingleStepRawUsage(t *testing.T) {
	input, output, total := int64(10), int64(5), int64(15)
	usage := Usage{
		InputTokens: &input, InputDetails: &InputTokenDetails{},
		OutputTokens: &output, OutputDetails: &OutputTokenDetails{ReasoningTokens: &output},
		TotalTokens: &total, Raw: map[string]interface{}{"totalTokens": 20},
	}
	if got := (Usage{}).Add(usage); !reflect.DeepEqual(got, usage) {
		t.Errorf("usage = %#v, want %#v", got, usage)
	}
}
