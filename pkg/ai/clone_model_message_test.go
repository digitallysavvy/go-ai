package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS cloneModelMessages deep-clones the messages a step hands out as
// request.messages (include.requestMessages): changing the returned value never
// changes the caller's messages. These tests change every nested kind of the
// returned copy and check the original.

// cloneModelMessageFixture returns caller messages that hold every nested
// kind a message carries: the content slice, text/image/file/reasoning parts
// with provider options and bytes, a tool call with arguments, a tool result
// with a map result and an output value, and the message's own tool calls.
func cloneModelMessageFixture() []types.Message {
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{
			types.TextContent{Text: "hello", ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "text-option"}}},
			types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png", ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "image-option"}}},
			types.FileContent{
				Data: []byte{4, 5, 6}, MediaType: "application/octet-stream",
				FileData:        types.FileData{Type: types.FileDataTypeData, Data: []byte{7, 8, 9}},
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "file-option"}},
			},
		}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{
				ToolCallID: "call-1", ToolName: "t",
				Arguments:       map[string]interface{}{"nested": map[string]interface{}{"k": "arg"}, "list": []interface{}{"x"}},
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "call-option"}},
			},
		}, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "t", Arguments: map[string]interface{}{"k": "msg-arg"}}}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{
				ToolCallID: "call-1", ToolName: "t",
				Result:          map[string]interface{}{"r": map[string]interface{}{"k": "result"}},
				Output:          &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"k": "output"}},
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "result-option"}},
			},
		}},
	}
}

// cloneModelMessageScribble changes, in place, every value of one nested kind
// that can be reached from v (reflection over the exported fields, through
// interfaces, pointers, maps and slices), whatever shape the SDK normalised the
// messages to. Values are changed through references only (map entries, slice
// elements, bytes), as a caller holding the returned messages would.
type cloneModelMessageKind struct {
	name string
	// set changes one reachable reference value; it reports whether it did.
	set func(v reflect.Value) bool
}

var cloneModelMessageKinds = []cloneModelMessageKind{
	{"message and content slices", func(v reflect.Value) bool {
		if v.Kind() == reflect.Slice && v.Len() > 0 && (v.Type() == reflect.TypeOf([]types.Message(nil)) || v.Type() == reflect.TypeOf([]types.ContentPart(nil))) {
			v.Index(0).Set(reflect.Zero(v.Type().Elem()))
			return true
		}
		return false
	}},
	{"maps (provider options, arguments, results, output values)", func(v reflect.Value) bool {
		if v.Kind() == reflect.Map && !v.IsNil() && v.Type().Key().Kind() == reflect.String && v.Type().Elem().Kind() == reflect.Interface {
			v.SetMapIndex(reflect.ValueOf("scribbled").Convert(v.Type().Key()), reflect.ValueOf("x"))
			return true
		}
		return false
	}},
	{"byte slices (image, file and tagged file data)", func(v reflect.Value) bool {
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 && v.Len() > 0 {
			v.Index(0).SetUint(v.Index(0).Uint() ^ 0xff)
			return true
		}
		return false
	}},
	{"slices of values (argument lists)", func(v reflect.Value) bool {
		if v.Kind() == reflect.Slice && v.Type() == reflect.TypeOf([]interface{}(nil)) && v.Len() > 0 {
			v.Index(0).Set(reflect.ValueOf("scribbled"))
			return true
		}
		return false
	}},
}

func cloneModelMessageScribble(v reflect.Value, set func(reflect.Value) bool, seen map[uintptr]bool) int {
	n := 0
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			n += cloneModelMessageScribble(v.Elem(), set, seen)
		}
	case reflect.Pointer:
		if !v.IsNil() && !seen[v.Pointer()] {
			seen[v.Pointer()] = true
			n += cloneModelMessageScribble(v.Elem(), set, seen)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				n += cloneModelMessageScribble(v.Field(i), set, seen)
			}
		}
	case reflect.Map:
		if v.IsNil() || seen[v.Pointer()] {
			return n
		}
		seen[v.Pointer()] = true
		for _, k := range v.MapKeys() {
			n += cloneModelMessageScribble(v.MapIndex(k), set, seen)
		}
		if set(v) {
			n++
		}
	case reflect.Slice:
		if v.IsNil() || v.Len() == 0 {
			return n
		}
		key := v.Pointer() + uintptr(v.Len())
		if seen[key] {
			return n
		}
		seen[key] = true
		if v.Type().Elem().Kind() != reflect.Uint8 {
			for i := 0; i < v.Len(); i++ {
				n += cloneModelMessageScribble(v.Index(i), set, seen)
			}
		}
		if set(v) {
			n++
		}
	}
	return n
}

func cloneModelMessageJSON(t *testing.T, m []types.Message) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// requestMessagesOf runs one entry point that returns a step's request messages.
type cloneModelMessageEntry struct {
	name string
	run  func(t *testing.T, in []types.Message) []types.Message
}

func cloneModelMessageEntries() []cloneModelMessageEntry {
	return []cloneModelMessageEntry{
		{"GenerateText Include.RequestMessages", func(t *testing.T, in []types.Message) []types.Message {
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
			}}
			res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: in, AllowSystemMessages: true, Include: &IncludeOptions{RequestMessages: true}})
			if err != nil {
				t.Fatal(err)
			}
			return res.Steps[0].Request.Messages
		}},
		{"StreamText Include.RequestMessages", func(t *testing.T, in []types.Message) []types.Message {
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeText, Text: "ok"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			}}
			res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Messages: in, AllowSystemMessages: true, Include: &IncludeOptions{RequestMessages: true}})
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Text()
			return res.Steps()[0].Request.Messages
		}},
	}
}

func TestCloneModelMessageRequestMessagesAreIndependent(t *testing.T) {
	for _, entry := range cloneModelMessageEntries() {
		for _, kind := range cloneModelMessageKinds {
			t.Run(entry.name+"/"+kind.name, func(t *testing.T) {
				in := cloneModelMessageFixture()
				before := cloneModelMessageJSON(t, in)
				out := entry.run(t, in)
				if cloneModelMessageJSON(t, in) != before {
					t.Fatal("the call changed the caller's messages")
				}
				if n := cloneModelMessageScribble(reflect.ValueOf(out), kind.set, map[uintptr]bool{}); n == 0 {
					t.Fatalf("nothing of this kind reachable in the returned messages: %s", cloneModelMessageJSON(t, out))
				}
				if after := cloneModelMessageJSON(t, in); after != before {
					t.Errorf("changing the returned request messages changed the caller's messages:\n got %s\nwant %s", after, before)
				}
			})
		}
	}
}
