//go:build tsportred

package ai

import "testing"

// Red stream-text.test.ts ports (tsportred).
//
// L2 (files): a generated file whose data is the string "Hello World" (not
// valid base64) is replayed in response.messages as "HelloWorlQ==" (decoded
// leniently, re-encoded); TS keeps the data string as given.

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.steps > should add the files from the model response to the step result
func TestTSPortCore9b_StreamTextStepFiles(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r87cstreamModelWithFiles(), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	var steps []interface{}
	for _, s := range r.Steps() {
		step := r87cstreamTSStep(t, s)
		// modelWithFiles sends no response-metadata: the TS timestamp is the
		// mocked currentDate (0); Go's is the clock (not injectable), so the
		// timestamp is not compared.
		delete(step["response"].(map[string]interface{}), "timestamp")
		steps = append(steps, step)
	}
	r87cstreamAssert(t, "steps", steps, `[{"callId":"test-telemetry-call-id","content":[{"file":{"base64Data":"Hello World","mediaType":"text/plain","type":"file"},"type":"file"},{"text":"Hello!","type":"text"},{"file":{"base64Data":"QkFVRw==","mediaType":"image/jpeg","type":"file"},"type":"file"}],"finishReason":"stop","model":{"modelId":"mock-model-id","provider":"mock-provider"},"performance":`+r87cstreamPerfKeys+`,"rawFinishReason":"stop","request":{},"response":{"id":"id-0","messages":[{"content":[{"data":"Hello World","mediaType":"text/plain","type":"file"},{"text":"Hello!","type":"text"},{"data":"QkFVRw==","mediaType":"image/jpeg","type":"file"}],"role":"assistant"}],"modelId":"mock-model-id"},"runtimeContext":{},"stepNumber":0,"toolsContext":{},"usage":`+r87cstreamUsageJSON+`,"warnings":[]}]`)
}
