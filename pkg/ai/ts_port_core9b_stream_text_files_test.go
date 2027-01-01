package ai

import "testing"

// stream-text.test.ts port, red (tsportred) until ruling 7.
//
// L2 (files): a generated file whose data is the string "Hello World" (not
// valid base64) was replayed in response.messages as "HelloWorlQ==" (decoded
// leniently, re-encoded); TS keeps the data string as given, and so does Go
// now. Go's FilePart JSON holds the TS `data` string in fileData
// ({"type":"data","data":...}); the projection below maps exactly that shape
// to TS `data` and fails on any other.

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
		tsp9bFilePartsAsTS(t, step["response"].(map[string]interface{})["messages"])
		steps = append(steps, step)
	}
	r87cstreamAssert(t, "steps", steps, `[{"callId":"test-telemetry-call-id","content":[{"file":{"base64Data":"Hello World","mediaType":"text/plain","type":"file"},"type":"file"},{"text":"Hello!","type":"text"},{"file":{"base64Data":"QkFVRw==","mediaType":"image/jpeg","type":"file"},"type":"file"}],"finishReason":"stop","model":{"modelId":"mock-model-id","provider":"mock-provider"},"performance":`+r87cstreamPerfKeys+`,"rawFinishReason":"stop","request":{},"response":{"id":"id-0","messages":[{"content":[{"data":"Hello World","mediaType":"text/plain","type":"file"},{"text":"Hello!","type":"text"},{"data":"QkFVRw==","mediaType":"image/jpeg","type":"file"}],"role":"assistant"}],"modelId":"mock-model-id"},"runtimeContext":{},"stepNumber":0,"toolsContext":{},"usage":`+r87cstreamUsageJSON+`,"warnings":[]}]`)
}

// tsp9bFilePartsAsTS rewrites each file part of the projected messages from
// Go's {"fileData":{"type":"data","data":X}} to TS {"data":X}. A file part
// with the legacy raw-bytes "data" key or another fileData shape fails.
func tsp9bFilePartsAsTS(t *testing.T, messages interface{}) {
	t.Helper()
	list, _ := messages.([]interface{})
	for _, m := range list {
		mm, _ := m.(map[string]interface{})
		parts, _ := mm["content"].([]interface{})
		for _, p := range parts {
			pm, _ := p.(map[string]interface{})
			if pm["type"] != "file" {
				continue
			}
			fd, ok := pm["fileData"].(map[string]interface{})
			_, hasData := pm["data"]
			if !ok || hasData || len(fd) != 2 || fd["type"] != "data" {
				t.Fatalf("file part %v: want only fileData {type: data, data}", pm)
			}
			pm["data"] = fd["data"]
			delete(pm, "fileData")
		}
	}
}
