package deepinfra

import "testing"

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > createDeepInfra > should return a chat model when called as a function
func TestTSPortCodexTailDeepInfraFactory(t *testing.T) {
	model, err := New(Config{}).LanguageModel("foo-model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := model.(*LanguageModel); !ok {
		t.Fatalf("model = %T, want DeepInfra chat model", model)
	}
}
