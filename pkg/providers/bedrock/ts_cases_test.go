package bedrock

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// encodeTSStream turns the TS test's JSON event lines ({"<event>": {...}})
// into AWS event-stream frames, as the TS test's mocked decoder does in
// reverse.
func encodeTSStream(lines []string) (string, []byte) {
	var events [][2]string
	for _, l := range lines {
		var ev map[string]json.RawMessage
		if json.Unmarshal([]byte(strings.TrimSpace(l)), &ev) != nil || len(ev) != 1 {
			events = append(events, [2]string{"invalid", l})
			continue
		}
		for k, v := range ev {
			events = append(events, [2]string{k, string(v)})
		}
	}
	return "application/vnd.amazon.eventstream", buildBedrockEventStreamBody(events)
}

// tsProviderTool maps a TS provider tool to Go, which names provider tools by
// their id.
func tsProviderTool(id, name string, args map[string]interface{}) (types.Tool, bool) {
	if len(args) != 0 {
		return types.Tool{}, false
	}
	tsfixture.ToolNameAlias[id], tsfixture.PromptToolNameAlias[name] = name, id
	return types.Tool{Name: id, ProviderID: id, Type: "provider"}, true
}

func TestTSCasesChat(t *testing.T) {
	tsfixture.ProviderToolHook = tsProviderTool
	tsfixture.ToolNameAlias, tsfixture.PromptToolNameAlias = map[string]string{}, map[string]string{}
	defer func() {
		tsfixture.ProviderToolHook, tsfixture.ToolNameAlias, tsfixture.PromptToolNameAlias = nil, nil, nil
	}()
	tsfixture.StreamBodyEncoder = encodeTSStream
	defer func() { tsfixture.StreamBodyEncoder = nil }()
	cases := tsfixture.LoadCases(t, "testdata/tscases/chat.json.gz")
	tsfixture.EvalPathSnapshots(t)
	tsfixture.Run(t, cases, func(base, id string) provider.LanguageModel {
		if id == "" {
			id = "anthropic.claude-3-haiku-20240307-v1:0"
		}
		m, err := New(Config{APIKey: "k", Region: "us-east-1", BaseURL: base}).LanguageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}, map[string]string{
		"should expose the raw response headers":         "the TS mock server answers with text/event-stream headers; Go reads the AWS event stream",
		"should include response headers in rawResponse": "the TS mock server answers with text/event-stream headers; Go reads the AWS event stream",
		"should handle Anthropic provider-defined tools": "the TS test mocks the Anthropic prepareTools result (tool_choice, betas, schema)",
		"should work with partial headers":               "the TS test injects signed headers through a custom fetch; Go signs with SigV4 or sends the API key",
		"should stream parallel tool calls":              "the TS test names toolChoice 'test-tool' with tools test-tool-1 and test-tool-2; round 117 ruling: a tool choice naming a tool that is not in the list is an error with zero requests (known difference)",
		"should use JSON instructions instead of forced tool use for claude-opus-5-5 with structuredOutputMode jsonTool": "tsfixture hands responseFormat.schema to Go as a map (sorted keys), so the instruction's schema text differs in key order only; TestR85provaBedrockJSONInstructionKeepsSchemaOrder covers it with an ordered schema",
	})
}

// TestTSCasesConvertMessages replays convert-to-amazon-bedrock-chat-messages.test.ts.
func TestTSCasesConvertMessages(t *testing.T) {
	cases := tsfixture.LoadCases(t, "testdata/tscases/convert_messages.json.gz")
	tsfixture.RunFn(t, cases, func(args []interface{}) (interface{}, map[string]interface{}, error) {
		msgs, why := tsfixture.BuildPromptMessages(args[0])
		if why != "" {
			return nil, nil, fmt.Errorf("%w: %s", tsfixture.ErrUnsupported, why)
		}
		isMistral := false
		if len(args) > 1 {
			isMistral, _ = args[1].(bool)
		}
		system, messages, err := convertToBedrockChatMessages(msgs, isMistral)
		if err != nil {
			return nil, nil, err
		}
		if system == nil {
			system = []map[string]interface{}{}
		}
		if messages == nil {
			messages = []map[string]interface{}{}
		}
		return map[string]interface{}{"system": system, "messages": messages}, nil, nil
	}, nil)
}
