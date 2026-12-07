package ai

// Round 116, class "dropped" at the pkg/ai entry points: a caller value that
// cannot be encoded must reach the model unchanged (the provider then fails
// the call before any request) or fail the call itself. It must never be
// replaced by an empty or truncated form on the way. The table runs
// GenerateText and StreamText over every position the SDK copies a caller
// value through and every unencodable kind.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116sweepdroppedFails struct{ A string }

func (r116sweepdroppedFails) MarshalJSON() ([]byte, error) { return nil, errors.New("refuses") }

type r116sweepdroppedPanics struct{ A string }

func (r116sweepdroppedPanics) MarshalJSON() ([]byte, error) { panic("boom") }

func r116sweepdroppedKinds() map[string]func() interface{} {
	return map[string]func() interface{}{
		"fails":  func() interface{} { return r116sweepdroppedFails{A: "x"} },
		"panics": func() interface{} { return r116sweepdroppedPanics{A: "x"} },
		"cycle":  func() interface{} { m := map[string]interface{}{"k": "v"}; m["self"] = m; return m },
		"func":   func() interface{} { return func() {} },
		"chan":   func() interface{} { return make(chan int) },
	}
}

type r116sweepdroppedPos struct {
	name  string
	apply func(v interface{}, o *GenerateTextOptions)
	// get returns the value as the model received it.
	get func(o *provider.GenerateOptions) interface{}
}

func r116sweepdroppedPositions() []r116sweepdroppedPos {
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
	call := func(args map[string]interface{}) types.Message {
		return types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: args}}}
	}
	msgs := func(o *provider.GenerateOptions) []types.Message { return o.Prompt.Messages }
	tool := types.Tool{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}
	return []r116sweepdroppedPos{
		{"provider-options-member", func(v interface{}, o *GenerateTextOptions) {
			o.ProviderOptions = map[string]interface{}{"p": map[string]interface{}{"a": v}}
		}, func(g *provider.GenerateOptions) interface{} {
			m, _ := g.ProviderOptions["p"].(map[string]interface{})
			return m["a"]
		}},
		{"tool-parameters", func(v interface{}, o *GenerateTextOptions) {
			o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: v}}
		}, func(g *provider.GenerateOptions) interface{} {
			if len(g.Tools) == 0 {
				return nil
			}
			return g.Tools[0].Parameters
		}},
		{"tool-parameters-member", func(v interface{}, o *GenerateTextOptions) {
			o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v}}}}
		}, func(g *provider.GenerateOptions) interface{} {
			if len(g.Tools) == 0 {
				return nil
			}
			m, _ := g.Tools[0].Parameters.(map[string]interface{})
			p, _ := m["properties"].(map[string]interface{})
			return p["a"]
		}},
		{"toolcall-arguments", func(v interface{}, o *GenerateTextOptions) {
			o.Tools = []types.Tool{tool}
			o.Messages = []types.Message{user, call(map[string]interface{}{"a": v})}
		}, func(g *provider.GenerateOptions) interface{} {
			for _, m := range msgs(g) {
				for _, p := range m.Content {
					switch c := p.(type) {
					case types.ToolCallContent:
						return c.Arguments["a"]
					case *types.ToolCallContent:
						return c.Arguments["a"]
					}
				}
			}
			return nil
		}},
		{"toolresult-output-json", func(v interface{}, o *GenerateTextOptions) {
			o.Tools = []types.Tool{tool}
			o.Messages = []types.Message{user, call(map[string]interface{}{}), {Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t",
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"a": v}}}}}}
		}, func(g *provider.GenerateOptions) interface{} {
			for _, m := range msgs(g) {
				for _, p := range m.Content {
					if c, ok := p.(types.ToolResultContent); ok && c.Output != nil {
						mm, _ := c.Output.Value.(map[string]interface{})
						return mm["a"]
					}
				}
			}
			return nil
		}},
		{"message-provider-options", func(v interface{}, o *GenerateTextOptions) {
			m := user
			m.ProviderOptions = map[string]interface{}{"p": map[string]interface{}{"a": v}}
			o.Messages = []types.Message{m}
		}, func(g *provider.GenerateOptions) interface{} {
			for _, m := range msgs(g) {
				if pm, ok := m.ProviderOptions["p"].(map[string]interface{}); ok {
					return pm["a"]
				}
			}
			return nil
		}},
		{"text-part-provider-options", func(v interface{}, o *GenerateTextOptions) {
			o.Messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi", ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"a": v}}}}}}
		}, func(g *provider.GenerateOptions) interface{} {
			for _, m := range msgs(g) {
				for _, p := range m.Content {
					if c, ok := p.(types.TextContent); ok {
						if pm, ok := c.ProviderOptions["p"].(map[string]interface{}); ok {
							return pm["a"]
						}
					}
				}
			}
			return nil
		}},
	}
}

func TestR116sweepdroppedAIEntryPointsNeverReplaceACallerValue(t *testing.T) {
	for _, pos := range r116sweepdroppedPositions() {
		for kname, kv := range r116sweepdroppedKinds() {
			for _, stream := range []bool{false, true} {
				name := fmt.Sprintf("%s/%s/stream=%v", pos.name, kname, stream)
				t.Run(name, func(t *testing.T) {
					model := &testutil.MockLanguageModel{ToolSupport: true}
					want := kv()
					opts := GenerateTextOptions{Model: model, Prompt: "hi"}
					pos.apply(want, &opts)
					if opts.Messages != nil {
						opts.Prompt = ""
					}
					var err error
					if stream {
						var res *StreamTextResult
						res, err = StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: opts.Prompt, Messages: opts.Messages, Tools: opts.Tools, ProviderOptions: opts.ProviderOptions})
						if err == nil {
							_, err = res.ReadAll()
						}
					} else {
						_, err = GenerateText(context.Background(), opts)
					}
					calls := append(model.GenerateCalls, model.StreamCalls...)
					if err != nil && len(calls) == 0 {
						return // failed before the model: fine
					}
					if len(calls) == 0 {
						t.Fatalf("no model call and no error")
					}
					got := pos.get(calls[0])
					switch want.(type) {
					case func(), chan int:
						return // omitted by the standing ruling
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("the model received %#v for the caller value %#v (err=%v): the value was replaced on the way", got, want, err)
					}
				})
			}
		}
	}
}
