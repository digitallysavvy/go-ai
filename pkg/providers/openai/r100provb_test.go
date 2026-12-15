package openai

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r100provbBigEventReader streams one SSE event of about 65 MiB in 1 MiB
// chunks: head, 65 MiB of "A", tail (TS aa7cb79b9c / 80d778a6d5 tests).
type r100provbBigEventReader struct {
	chunks []string
}

func r100provbBigEvent(head, tail string) *r100provbBigEventReader {
	mib := strings.Repeat("A", 1024*1024)
	r := &r100provbBigEventReader{chunks: []string{head}}
	for i := 0; i < 65; i++ {
		r.chunks = append(r.chunks, mib)
	}
	r.chunks = append(r.chunks, tail)
	return r
}

func (r *r100provbBigEventReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if r.chunks[0] == "" {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

// TS openai-responses-language-model.test.ts doStream "should parse a
// response.completed event that is larger than the default maximum event size".
func TestR100provbResponsesAcceptsEventOver64MiB(t *testing.T) {
	r := r100provbBigEvent(
		`data: {"type":"response.completed","response":{"id":"resp_1","created_at":1741269019,"model":"gpt-5.4","service_tier":"default","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":0}},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`,
		"\"}]}}\n\n")
	s := newResponsesStream(io.NopCloser(r), false)
	var finish *provider.StreamChunk
	for {
		c, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
		if c.Type == provider.ChunkTypeError {
			t.Fatalf("error part: %v", c.Err)
		}
		if c.Type == provider.ChunkTypeFinish {
			finish = c
		}
	}
	if finish == nil || finish.Usage == nil || finish.Usage.InputTokens == nil || finish.Usage.OutputTokens == nil {
		t.Fatalf("finish = %+v", finish)
	}
	if got := *finish.Usage.InputTokens; got != 10 {
		t.Errorf("input tokens = %d", got)
	}
	if got := *finish.Usage.OutputTokens; got != 20 {
		t.Errorf("output tokens = %d", got)
	}
}

// TS 2c7a5a018c (openai-chat-language-model.ts): a model that rejects function
// tools with reasoning and has no "none" effort cannot take function tools in
// Chat Completions at all. A model with "none" still gets reasoning_effort
// "none".
func TestR100provbChatFunctionToolsWithoutNoneEffort(t *testing.T) {
	tools := []types.Tool{{Type: types.ToolTypeFunction, Name: "weather", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, id := range []string{"gpt-6-astra", "gpt-6.2-sol"} {
		m := NewLanguageModel(New(Config{APIKey: "k"}), id)
		_, _, err := m.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools}, false)
		var unsupported *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &unsupported) || unsupported.Functionality != "function tools with "+id+" in the Chat Completions API; use the Responses API instead" {
			t.Errorf("%s: err = %v", id, err)
		}
	}
	for _, id := range []string{"gpt-5.5", "gpt-6-sol"} {
		m := NewLanguageModel(New(Config{APIKey: "k"}), id)
		body, _, err := m.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools}, false)
		if err != nil || body["reasoning_effort"] != "none" {
			t.Errorf("%s: err = %v effort = %v", id, err, body["reasoning_effort"])
		}
	}
	// An explicit reasoning effort is sent as is, with no rejection.
	m := NewLanguageModel(New(Config{APIKey: "k"}), "gpt-6-astra")
	_, _, err := m.buildRequestBodyWithWarnings(&provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"}, Tools: tools,
		ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"reasoningEffort": "high"}},
	}, false)
	if err != nil {
		t.Errorf("explicit effort: %v", err)
	}
}

// TS openai-language-model-capabilities.test.ts "openaiDiscontinuedModelIds >
// %s stays listed in the catalog": a language ID has a matrix row, an image ID
// has an image catalog entry.
// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > openaiDiscontinuedModelIds > %s stays listed in the catalog
func TestR100provbDiscontinuedModelsStayListed(t *testing.T) {
	if len(DiscontinuedModelIDs) != 13 {
		t.Fatalf("DiscontinuedModelIDs = %v", DiscontinuedModelIDs)
	}
	for _, id := range DiscontinuedModelIDs {
		_, language := openAILanguageModelMatrix[id]
		_, image := openaiModelMaxImagesPerCall[id]
		if !language && !image {
			t.Errorf("%s is not listed in the language matrix or the image catalog", id)
		}
	}
}

// Ruling 13: unknown, dated, case-different and prototype-like model IDs
// resolve like the TS catalog (getOpenAILanguageModelCapabilities run in Node
// at 3435be9d27 on the IDs of r100_capabilities_ids_node.json.gz).
func TestR100provbCapabilitiesForOddIDsMatchNode(t *testing.T) {
	f, err := os.Open("testdata/tscases/r100_capabilities_ids_node.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]r85provbCapabilitiesTS
	if err := json.NewDecoder(zr).Decode(&want); err != nil {
		t.Fatal(err)
	}
	if len(want) < 50 {
		t.Fatalf("only %d recorded IDs", len(want))
	}
	for id, w := range want {
		if id == "gpt-5.4-pro" || id == "gpt-5-pro" {
			w.SupportsFlexProcessing = false
		}
		c := GetLanguageModelCapabilities(id)
		got := r85provbCapabilitiesTS{
			IsReasoningModel:                       c.IsReasoningModel,
			SystemMessageMode:                      c.SystemMessageMode,
			SupportsFlexProcessing:                 c.SupportsFlexProcessing,
			SupportsPriorityProcessing:             c.SupportsPriorityProcessing,
			SupportsConfigurationUpdate:            c.SupportsConfigurationUpdate,
			SupportsAsyncToolCalling:               c.SupportsAsyncToolCalling,
			SupportedReasoningEfforts:              c.SupportedReasoningEfforts,
			SupportsChatFunctionToolsWithReasoning: c.SupportsChatFunctionToolsWithReasoning,
			SupportsNonReasoningParameters:         c.SupportsNonReasoningParameters,
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%q:\n got  %+v\n want %+v", id, got, w)
		}
	}
}
