package alibaba

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tamPlain(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tamEqual(t *testing.T, got interface{}, wantJSON string) {
	t.Helper()
	var want interface{}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	if g := tamPlain(t, got); !reflect.DeepEqual(g, want) {
		gb, _ := json.Marshal(g)
		t.Fatalf("got  %s\nwant %s", gb, wantJSON)
	}
}

func tamOrdered(t *testing.T, raw string) interface{} {
	t.Helper()
	v, ok := jsonorder.Parse([]byte(raw))
	if !ok {
		t.Fatal("jsonorder.Parse failed")
	}
	return v
}

func tamToolResult(id string, out types.ToolResultOutput, opts map[string]interface{}) types.ToolResultContent {
	return types.ToolResultContent{ToolCallID: id, ToolName: "tool", Output: &out, ProviderOptions: opts}
}

func tamWeather(t *testing.T) types.ToolResultOutput {
	return types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: tamOrdered(t, `{"temperature":72,"condition":"sunny"}`)}
}

func tamEphemeral() map[string]interface{} {
	return map[string]interface{}{"alibaba": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}
}

func tamConvert(t *testing.T, validator *CacheControlValidator, msg types.Message) []map[string]interface{} {
	t.Helper()
	out, err := ConvertToAlibabaChatMessagesWithError([]types.Message{msg}, validator, false)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const tamWeatherText = `{\"temperature\":72,\"condition\":\"sunny\"}`

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should convert tool results
func TestTSPortAlibabaConvertToolResults(t *testing.T) {
	out := tamConvert(t, nil, types.Message{Role: types.RoleTool, Content: []types.ContentPart{tamToolResult("call-1", tamWeather(t), nil)}})
	tamEqual(t, out, `[{"role":"tool","tool_call_id":"call-1","content":"`+tamWeatherText+`"}]`)
}

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should inject cache control into single-part tool message
func TestTSPortAlibabaToolMessageCacheControl(t *testing.T) {
	out := tamConvert(t, NewPartCacheControlValidator(), types.Message{Role: types.RoleTool, ProviderOptions: tamEphemeral(), Content: []types.ContentPart{tamToolResult("call-1", tamWeather(t), nil)}})
	tamEqual(t, out, `[{"role":"tool","tool_call_id":"call-1","content":[{"type":"text","text":"`+tamWeatherText+`","cache_control":{"type":"ephemeral"}}]}]`)
}

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should use part-level cache control for single-part tool message
func TestTSPortAlibabaToolPartCacheControl(t *testing.T) {
	out := tamConvert(t, NewPartCacheControlValidator(), types.Message{Role: types.RoleTool, Content: []types.ContentPart{tamToolResult("call-1", tamWeather(t), tamEphemeral())}})
	tamEqual(t, out, `[{"role":"tool","tool_call_id":"call-1","content":[{"type":"text","text":"`+tamWeatherText+`","cache_control":{"type":"ephemeral"}}]}]`)
}

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should prefer part-level over message-level cache control for single-part tool message
func TestTSPortAlibabaToolPartOverMessageCacheControl(t *testing.T) {
	msgOpts := map[string]interface{}{"alibaba": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "should-not-use"}}}
	out := tamConvert(t, NewPartCacheControlValidator(), types.Message{Role: types.RoleTool, ProviderOptions: msgOpts, Content: []types.ContentPart{tamToolResult("call-1", tamWeather(t), tamEphemeral())}})
	tamEqual(t, out, `[{"role":"tool","tool_call_id":"call-1","content":[{"type":"text","text":"`+tamWeatherText+`","cache_control":{"type":"ephemeral"}}]}]`)
}

func tamTwoResults(t *testing.T, opts map[string]interface{}, secondOpts map[string]interface{}) types.Message {
	return types.Message{Role: types.RoleTool, ProviderOptions: opts, Content: []types.ContentPart{
		tamToolResult("call-1", tamWeather(t), nil),
		tamToolResult("call-2", types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "2:30 PM"}, secondOpts),
	}}
}

const tamTwoResultsWant = `[{"role":"tool","tool_call_id":"call-1","content":"{\"temperature\":72,\"condition\":\"sunny\"}"},{"role":"tool","tool_call_id":"call-2","content":[{"type":"text","text":"2:30 PM","cache_control":{"type":"ephemeral"}}]}]`

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should apply message-level cache control to last part of multi-part tool message
func TestTSPortAlibabaMultiToolMessageCacheControl(t *testing.T) {
	tamEqual(t, tamConvert(t, NewPartCacheControlValidator(), tamTwoResults(t, tamEphemeral(), nil)), tamTwoResultsWant)
}

// TS: packages/alibaba/src/convert-to-alibaba-chat-messages.test.ts :: convertToAlibabaChatMessages > should use part-level cache control for multi-part tool message
func TestTSPortAlibabaMultiToolPartCacheControl(t *testing.T) {
	tamEqual(t, tamConvert(t, NewPartCacheControlValidator(), tamTwoResults(t, nil, tamEphemeral())), tamTwoResultsWant)
}

// TS: packages/alibaba/src/get-cache-control.test.ts :: CacheControlValidator > should extract cacheControl from providerMetadata
func TestTSPortAlibabaCacheControlExtract(t *testing.T) {
	v := NewPartCacheControlValidator()
	tamEqual(t, v.GetCacheControlFromOptions(tamEphemeral()), `{"type":"ephemeral"}`)
}

// TS: packages/alibaba/src/get-cache-control.test.ts :: CacheControlValidator > should warn when exceeding 4 cache breakpoints
func TestTSPortAlibabaCacheControlBreakpointWarning(t *testing.T) {
	v := NewPartCacheControlValidator()
	for i := 0; i < 4; i++ {
		v.GetCacheControlFromOptions(tamEphemeral())
	}
	tamEqual(t, v.GetCacheControlFromOptions(tamEphemeral()), `{"type":"ephemeral"}`)
	w := v.Warnings()
	if len(w) != 1 || w[0].Type != "other" || w[0].Message != "Max breakpoint limit exceeded. Only the last 4 cache markers will take effect." {
		t.Fatalf("warnings = %+v", w)
	}
}

// TS: packages/alibaba/src/get-cache-control.test.ts :: CacheControlValidator > should return undefined when no cache control is present
func TestTSPortAlibabaCacheControlAbsent(t *testing.T) {
	v := NewPartCacheControlValidator()
	if got := v.GetCacheControlFromOptions(map[string]interface{}{"alibaba": map[string]interface{}{}}); got != nil {
		t.Fatalf("got %v", got)
	}
}

// TS: packages/alibaba/src/supports-json-schema-output.test.ts :: supportsJsonSchemaOutput > returns true for %s
func TestTSPortAlibabaSupportsJSONSchemaTrue(t *testing.T) {
	for _, id := range []string{"qwen3.7-plus", "qwen3.7-plus-2026-09-01", "qwen3.7-flash", "qwen3.7-max", "qwen3.8-max", "qwen3.8-flash", "qwen3.8-flash-latest"} {
		if !supportsJsonSchemaOutput(id) {
			t.Errorf("%s: want true", id)
		}
	}
}

// TS: packages/alibaba/src/supports-json-schema-output.test.ts :: supportsJsonSchemaOutput > returns false for %s
func TestTSPortAlibabaSupportsJSONSchemaFalse(t *testing.T) {
	for _, id := range []string{"qwen-plus", "qwen3-max", "qwen3.6-plus", "qwen3.8-plus", "qwen3.8-maximal", "deepseek-v4-pro", "deepseek-v4.1-flash", "kimi-k3", "glm-5.1"} {
		if supportsJsonSchemaOutput(id) {
			t.Errorf("%s: want false", id)
		}
	}
}

// TS: packages/alibaba/src/supports-preserved-thinking.test.ts :: supportsPreservedThinking > should support models from Alibaba preserved-thinking documentation
func TestTSPortAlibabaPreservedThinkingSupported(t *testing.T) {
	for _, id := range []string{"qwen3.7-max", "qwen3.8-max", "qwen3.7-max-2026-06-08"} {
		if !supportsPreservedThinking(id) {
			t.Errorf("%s: want true", id)
		}
	}
}

// TS: packages/alibaba/src/supports-preserved-thinking.test.ts :: supportsPreservedThinking > should not support other models
func TestTSPortAlibabaPreservedThinkingUnsupported(t *testing.T) {
	for _, id := range []string{"qwen3-max", "qwen-plus", "qwq-plus"} {
		if supportsPreservedThinking(id) {
			t.Errorf("%s: want false", id)
		}
	}
}

// tamServer counts requests and records the last body.
type tamServer struct {
	srv   *httptest.Server
	calls atomic.Int32
	body  chan []byte
	path  chan string
}

func newTamServer(t *testing.T, response string) *tamServer {
	t.Helper()
	s := &tamServer{body: make(chan []byte, 4), path: make(chan string, 4)}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		s.body <- b
		s.path <- r.RequestURI
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// TS: packages/alibaba/src/alibaba-embedding-model.test.ts :: doEmbed > should reject sparse-only output
func TestTSPortAlibabaEmbeddingRejectsSparseOnly(t *testing.T) {
	s := newTamServer(t, `{}`)
	m, _ := New(Config{APIKey: "k", EmbeddingBaseURL: s.srv.URL}).EmbeddingModel("text-embedding-v4")
	_, err := m.DoEmbedMany(context.Background(), []string{"sunny day at the beach", "rainy day in the city"}, &provider.EmbedModelOptions{
		ProviderOptions: map[string]interface{}{"alibaba": map[string]interface{}{"outputType": "sparse"}},
	})
	if !providererrors.IsUnsupportedFunctionalityError(err) || s.calls.Load() != 0 {
		t.Fatalf("err = %v, calls = %d", err, s.calls.Load())
	}
}

// TS: packages/alibaba/src/alibaba-embedding-model.test.ts :: doEmbed > should reject too many values
func TestTSPortAlibabaEmbeddingRejectsTooManyValues(t *testing.T) {
	s := newTamServer(t, `{}`)
	m, _ := New(Config{APIKey: "k", EmbeddingBaseURL: s.srv.URL}).EmbeddingModel("text-embedding-v4")
	values := make([]string, 11)
	for i := range values {
		values[i] = "value-" + string(rune('0'+i%10))
	}
	_, err := m.DoEmbedMany(context.Background(), values, nil)
	var many *providererrors.TooManyEmbeddingValuesForCallError
	if !errors.As(err, &many) || s.calls.Load() != 0 {
		t.Fatalf("err = %v, calls = %d", err, s.calls.Load())
	}
}

// TS: packages/alibaba/src/alibaba-chat-language-model.test.ts :: doGenerate > response format > uses JSON Object mode and injects the schema for other models
func TestTSPortAlibabaJSONObjectModeInjectsSchema(t *testing.T) {
	s := newTamServer(t, `{"id":"c","object":"chat.completion","created":1,"model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`)
	m, _ := New(Config{APIKey: "k", BaseURL: s.srv.URL}).LanguageModel("deepseek-v4.1-flash")
	schemaText := `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:         tapHello(),
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: json.RawMessage(schemaText)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(<-s.body, &body); err != nil {
		t.Fatal(err)
	}
	msgs, _ := body["messages"].([]interface{})
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", body["messages"])
	}
	wantSystem := "JSON schema:\n" + schemaText + "\nYou MUST answer with a JSON object that matches the JSON schema above."
	first, _ := msgs[0].(map[string]interface{})
	if first["role"] != "system" || first["content"] != wantSystem {
		t.Fatalf("first message = %v", first)
	}
	tamEqual(t, msgs[1], `{"role":"user","content":[{"type":"text","text":"Hello"}]}`)
	if rf, _ := body["response_format"].(map[string]interface{}); !reflect.DeepEqual(rf, map[string]interface{}{"type": "json_object"}) || body["model"] != "deepseek-v4.1-flash" {
		t.Fatalf("body = %v", body)
	}
	wantDetails := "Alibaba does not support JSON Schema output for model deepseek-v4.1-flash. JSON Object mode is used instead. The schema was injected into the system message and will only be validated locally."
	if len(res.Warnings) != 1 || res.Warnings[0].Type != "compatibility" || res.Warnings[0].Feature != "responseFormat JSON schema" || res.Warnings[0].Details != wantDetails {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > constructor > should expose correct provider and model information
func TestTSPortAlibabaVideoConstructorInfo(t *testing.T) {
	m := NewVideoModel(New(Config{APIKey: "k"}), "wan2.6-t2v")
	if m.Provider() != "alibaba.video" || m.ModelID() != "wan2.6-t2v" || m.SpecificationVersion() != "v4" || m.MaxVideosPerCall() == nil || *m.MaxVideosPerCall() != 1 {
		t.Fatalf("provider=%s model=%s spec=%s max=%v", m.Provider(), m.ModelID(), m.SpecificationVersion(), m.MaxVideosPerCall())
	}
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > constructor > should accept custom model IDs
func TestTSPortAlibabaVideoCustomModelID(t *testing.T) {
	if m := NewVideoModel(New(Config{APIKey: "k"}), "wan2.6-i2v-flash"); m.ModelID() != "wan2.6-i2v-flash" {
		t.Fatalf("model id = %s", m.ModelID())
	}
}

func tamBuild(modelID string, resolution string, image bool) *alibabaRequest {
	opts := &provider.VideoModelV3CallOptions{Prompt: "p", PromptSet: true, Resolution: resolution}
	if image {
		opts.Image = &provider.VideoModelV3File{Type: "url", URL: "https://example.com/image.jpg"}
	}
	return NewVideoModel(New(Config{APIKey: "k"}), modelID).buildRequest(opts)
}

func tamResolutionWarning(req *alibabaRequest) []types.Warning {
	var out []types.Warning
	for _, w := range req.Warnings {
		if w.Feature == "resolution" {
			out = append(out, w)
		}
	}
	return out
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > doStart > resolution tier letter case > should still warn on and drop the unsupported %s resolution %s
func TestTSPortAlibabaVideoUnsupportedTierDropped(t *testing.T) {
	for _, c := range [][2]string{{"wan2.7-t2v", "480p"}, {"wan2.7-t2v", "4k"}, {"wan2.7-t2v", "832x480"}, {"wan3.0-video", "4k"}} {
		req := tamBuild(c[0], c[1], false)
		w := tamResolutionWarning(req)
		if _, has := req.Parameters["resolution"]; has || len(w) != 1 || w[0].Type != "unsupported" || !strings.Contains(w[0].Details, `The resolution "`+c[1]+`" was ignored.`) {
			t.Errorf("%v: parameters = %v, warnings = %+v", c, req.Parameters, w)
		}
	}
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > doStart > resolution tier letter case > should send the unsupported I2V resolution %s as given
func TestTSPortAlibabaVideoUnsupportedI2VResolutionAsGiven(t *testing.T) {
	for _, r := range []string{"480p", "4k"} {
		if req := tamBuild("wan2.6-i2v", r, false); req.Parameters["resolution"] != r {
			t.Errorf("%s: parameters = %v", r, req.Parameters)
		}
	}
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > doStart > resolution tier letter case > should still warn on and drop the non-tier %s resolution %s
func TestTSPortAlibabaVideoNonTierResolutionDropped(t *testing.T) {
	// The numeric 720 row has no Go counterpart: Resolution is a string.
	// "constructor", "toString" and "__proto__" are ordinary strings in Go.
	cases := []struct{ model, resolution, supported string }{
		{"wan2.7-t2v", "constructor", "wan2.7 models only support the 720P, 1080P"},
		{"wan2.7-t2v", "toString", "wan2.7 models only support the 720P, 1080P"},
		{"wan2.7-t2v", "__proto__", "wan2.7 models only support the 720P, 1080P"},
		{"wan3.0-video", "constructor", "wan3 models only support the 480P, 720P, 1080P"},
		{"wan3.0-video", "__proto__", "wan3 models only support the 480P, 720P, 1080P"},
	}
	for _, c := range cases {
		req := tamBuild(c.model, c.resolution, false)
		want := []types.Warning{{Type: "unsupported", Feature: "resolution", Details: c.supported + ` resolution tiers. The resolution "` + c.resolution + `" was ignored.`}}
		got := tamResolutionWarning(req)
		for i := range got {
			got[i].Message = ""
		}
		if len(req.Parameters) != 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%v: parameters = %v, warnings = %+v", c, req.Parameters, got)
		}
	}
}

// TS: packages/alibaba/src/alibaba-video-model.test.ts :: AlibabaVideoModel > doStatus > should preserve the $taskId task ID as a URL path segment
func TestTSPortAlibabaVideoStatusDotSegments(t *testing.T) {
	for taskID, encoded := range map[string]string{".": "%252E", "..": "%252E%252E"} {
		s := newTamServer(t, `{"output":{"task_id":"t","task_status":"PENDING"}}`)
		m := NewVideoModel(New(Config{APIKey: "k", VideoBaseURL: s.srv.URL}), "wan2.6-t2v")
		op, _ := json.Marshal(map[string]string{"taskId": taskID})
		if _, err := m.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op}); err != nil {
			t.Fatal(err)
		}
		if got := <-s.path; got != "/api/v1/tasks/"+encoded {
			t.Errorf("task id %q: request target = %q, want /api/v1/tasks/%s", taskID, got, encoded)
		}
	}
}
