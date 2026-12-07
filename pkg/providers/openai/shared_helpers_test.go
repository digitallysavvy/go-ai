package openai

import "testing"

func TestOpenAIOptionValueAbsent(t *testing.T) {
	var nilPtr *int
	if !optionValueAbsent(nilPtr) || optionValueAbsent("ok") {
		t.Fatal("unexpected optionValueAbsent result")
	}
}
