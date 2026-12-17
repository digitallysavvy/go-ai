package workflow

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/workflow-agent-content-retention.test.ts and
// workflow-agent-response-format.test.ts.

// TS: packages/workflow/src/workflow-agent-content-retention.test.ts :: WorkflowAgent.stream content retention > retains model files and sources in results, callbacks, and message history
func TestTSPortWf2RetainsFilesAndSourcesInResultsCallbacksAndHistory(t *testing.T) {
	var mu sync.Mutex
	var stepEnds []ai.OnStepFinishEvent
	var ends []ai.OnFinishEvent
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeSource, SourceContent: wf2Source()},
		wf2FileChunk("file-content"),
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "answer"},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		wf2Finish(types.FinishReasonStop),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "question"}}}},
		OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			stepEnds = append(stepEnds, e)
			mu.Unlock()
		},
		OnEnd: func(_ context.Context, e ai.OnFinishEvent) {
			mu.Lock()
			ends = append(ends, e)
			mu.Unlock()
		},
	})
	step := st.Steps()[0]
	var kinds []string
	for _, c := range step.Content {
		kinds = append(kinds, c.ContentType())
	}
	if !reflect.DeepEqual(kinds, []string{"source", "file", "text"}) {
		t.Fatalf("step content = %v, want source, file, text", kinds)
	}
	if len(step.Files) != 1 || base64.StdEncoding.EncodeToString(step.Files[0].Data) != "ZmlsZS1jb250ZW50" || step.Files[0].MediaType != "text/plain" {
		t.Fatalf("step files = %+v, want one text/plain file with base64 ZmlsZS1jb250ZW50", step.Files)
	}
	if len(step.Sources) != 1 || !reflect.DeepEqual(step.Sources[0], *wf2Source()) {
		t.Fatalf("step sources = %+v, want %+v", step.Sources, *wf2Source())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stepEnds) != 1 || !reflect.DeepEqual(stepEnds[0].Content, step.Content) || !reflect.DeepEqual(stepEnds[0].Sources, step.Sources) {
		t.Fatalf("OnStepEnd events = %d, content equal to the step: %v", len(stepEnds), len(stepEnds) == 1 && reflect.DeepEqual(stepEnds[0].Content, step.Content))
	}
	if len(ends) != 1 || len(ends[0].Steps) != 1 || !reflect.DeepEqual(ends[0].Steps[0].Content, step.Content) {
		t.Fatalf("OnEnd events = %+v, want one with the step", ends)
	}
	var assistant *types.Message
	msgs := st.Messages()
	for i := range msgs {
		if msgs[i].Role == types.RoleAssistant {
			assistant = &msgs[i]
			break
		}
	}
	if assistant == nil {
		t.Fatalf("messages = %+v, want an assistant message", msgs)
	}
	r75carryAssertContent(t, "assistant", *assistant, `[
		{"type":"file","data":"ZmlsZS1jb250ZW50","mediaType":"text/plain"},
		{"type":"text","text":"answer"}
	]`)
	if !reflect.DeepEqual(ends[0].Messages, msgs) {
		t.Fatalf("OnEnd messages differ from the run's messages")
	}
}

// TS: packages/workflow/src/workflow-agent-content-retention.test.ts :: WorkflowAgent.stream content retention > retains custom parts in step results and subsequent model requests
func TestTSPortWf2RetainsCustomPartsInStepsAndNextRequest(t *testing.T) {
	meta := json.RawMessage(`{"openai":{"itemId":"cmp_1","encryptedContent":"encrypted"}}`)
	custom := types.CustomContent{Kind: "openai.compaction", ProviderMetadata: meta}
	var mu sync.Mutex
	var stepEnds []ai.OnStepFinishEvent
	m := &wf2Model{steps: [][]provider.StreamChunk{
		wf2ToolStep(provider.StreamChunk{Type: provider.ChunkTypeCustom, CustomContent: &custom}, wf2Call("call-1", "search", map[string]interface{}{})),
		wf2Answer("done"),
	}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2OKTool("search")}}, WorkflowStreamOptions{
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "question"}}}},
		OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			stepEnds = append(stepEnds, e)
			mu.Unlock()
		},
	})
	step := st.Steps()[0]
	if got, ok := step.Content[0].(types.CustomContent); !ok || got.Kind != "openai.compaction" || string(got.ProviderMetadata) != string(meta) {
		t.Fatalf("step content[0] = %#v, want the custom part", step.Content[0])
	}
	mu.Lock()
	if len(stepEnds) == 0 || !reflect.DeepEqual(stepEnds[0].Content, step.Content) {
		mu.Unlock()
		t.Fatalf("OnStepEnd content does not equal the step content")
	}
	mu.Unlock()
	wantPart := `{"type":"custom","kind":"openai.compaction","providerOptions":{"openai":{"itemId":"cmp_1","encryptedContent":"encrypted"}}}`
	next := wf2NthPrompt(t, m, 2)
	var firstAssistant *types.Message
	for i := range next {
		if next[i].Role == types.RoleAssistant {
			firstAssistant = &next[i]
			break
		}
	}
	if firstAssistant == nil {
		t.Fatalf("second request = %+v, want an assistant message", next)
	}
	assertFirstPart(t, "second request assistant", *firstAssistant, wantPart)
	for _, msg := range st.Messages() {
		if msg.Role == types.RoleAssistant {
			assertContainsPart(t, "run messages assistant", msg, wantPart)
			return
		}
	}
	t.Fatal("run messages have no assistant message")
}

func wf2PartsJSON(t *testing.T, msg types.Message) []json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(msg.Content)
	if err != nil {
		t.Fatal(err)
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		t.Fatal(err)
	}
	return parts
}

func assertFirstPart(t *testing.T, label string, msg types.Message, want string) {
	t.Helper()
	parts := wf2PartsJSON(t, msg)
	if len(parts) == 0 || !jsonEqualString(t, parts[0], want) {
		t.Fatalf("%s first part = %s, want %s", label, parts, want)
	}
}

func assertContainsPart(t *testing.T, label string, msg types.Message, want string) {
	t.Helper()
	for _, p := range wf2PartsJSON(t, msg) {
		if jsonEqualString(t, p, want) {
			return
		}
	}
	t.Fatalf("%s parts = %s, want one equal to %s", label, wf2PartsJSON(t, msg), want)
}

// TS: packages/workflow/src/workflow-agent-response-format.test.ts :: WorkflowAgent.stream structured output > forwards the response format and parses the structured result
func TestTSPortWf2StreamForwardsResponseFormatAndParsesOutput(t *testing.T) {
	var mu sync.Mutex
	var formats []*provider.ResponseFormat
	m := &wf2ObjModel{onCall: func(o *provider.GenerateOptions) {
		mu.Lock()
		formats = append(formats, o.ResponseFormat)
		mu.Unlock()
	}}
	sch := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"ok": map[string]interface{}{"type": "boolean"}},
		"required":   []interface{}{"ok"},
	})
	st := wf2MustRun(t, WorkflowAgent{Model: m, Output: ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: sch})}, WorkflowStreamOptions{
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Return the structured result."}}}},
	})
	out, ok := st.Output().(map[string]interface{})
	if !ok || out["ok"] != true || len(out) != 1 {
		t.Fatalf("output = %#v, want {ok: true}", st.Output())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(formats) != 1 || formats[0] == nil || formats[0].Type != "json" {
		t.Fatalf("response formats = %+v, want one json format", formats)
	}
	raw, err := json.Marshal(formats[0].Schema)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	props, _ := got["properties"].(map[string]interface{})
	ok2, _ := props["ok"].(map[string]interface{})
	if got["type"] != "object" || ok2["type"] != "boolean" || !reflect.DeepEqual(got["required"], []interface{}{"ok"}) {
		t.Fatalf("response format schema = %s, want an object schema with required boolean ok", raw)
	}
}

// wf2ObjModel answers with JSON when the call asks for a json response format.
type wf2ObjModel struct {
	wfMockModel
	onCall func(*provider.GenerateOptions)
}

func (m *wf2ObjModel) DoStream(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.onCall(o)
	text := "The operation completed successfully."
	if o.ResponseFormat != nil && o.ResponseFormat.Type == "json" {
		text = `{"ok":true}`
	}
	return testutil.NewMockTextStream(wf2Answer(text)), nil
}
